package reminder

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"smallgo/server/logger"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var dispatchMu sync.Mutex

func dispatchDueJobs(db *gorm.DB) {
	if !dispatchMu.TryLock() {
		return
	}
	defer dispatchMu.Unlock()

	// Delivery jobs are persisted as UTC instants. SQLite compares timestamp
	// values as text in this query, so mixing local and UTC offsets can make a
	// future reminder appear due immediately.
	now := time.Now().UTC()
	staleBefore := now.Add(-5 * time.Minute)
	_ = db.Model(&DeliveryJob{}).
		Where("status = ? AND locked_at < ?", "processing", staleBefore).
		Updates(map[string]interface{}{"status": "retry", "next_attempt_at": now, "worker_id": "", "locked_at": nil}).Error

	var jobs []DeliveryJob
	if err := db.Where(
		"(status = ? AND run_at <= ?) OR (status = ? AND next_attempt_at <= ?)",
		"pending", now, "retry", now,
	).Order("run_at ASC, id ASC").Limit(100).Find(&jobs).Error; err != nil {
		logger.Error("reminder: scan delivery jobs: %v", err)
		return
	}
	for _, job := range jobs {
		processJob(db, job)
	}
}

func processJob(db *gorm.DB, candidate DeliveryJob) {
	now := time.Now().UTC()
	workerID := fmt.Sprintf("local-%d", now.UnixNano())
	result := db.Model(&DeliveryJob{}).
		Where("id = ? AND status IN ?", candidate.ID, []string{"pending", "retry"}).
		Updates(map[string]interface{}{"status": "processing", "locked_at": &now, "worker_id": workerID})
	if result.Error != nil || result.RowsAffected != 1 {
		return
	}

	var job DeliveryJob
	if err := db.First(&job, candidate.ID).Error; err != nil {
		return
	}
	var item Reminder
	if err := db.Where("id = ? AND user_id = ? AND deleted_at IS NULL", job.ReminderID, job.UserID).First(&item).Error; err != nil {
		finishCancelled(db, job.ID, "REMINDER_NOT_FOUND")
		return
	}
	if item.CompletedAt != nil {
		finishCancelled(db, job.ID, "REMINDER_CHANGED")
		return
	}
	// 「每日通知时刻」的提醒没有 DueAt，任务按天滚动，不能走下面的 DueAt 比对；
	// 它的有效性只取决于用户当前设置是否还保留着那个时刻。
	if item.DueAt == nil {
		if item.DailyNotifyTime == "" {
			finishCancelled(db, job.ID, "REMINDER_CHANGED")
			return
		}
		// 稍后提醒期间只允许「稍后时刻」那条任务：用户又改了时刻或再次稍后，
		// 旧任务与当前设置对不上，直接作废，避免同一个时刻连发两条。
		if item.SnoozedUntil != nil && !sameInstant(*item.SnoozedUntil, job.ScheduledFor) {
			finishCancelled(db, job.ID, "REMINDER_CHANGED")
			return
		}
	} else {
		// 过期重复提醒的链条任务按“到期时间 + k×间隔”落在 DueAt 之后，属于预期；
		// 其余 ScheduledFor 与 DueAt 不一致的任务都是过期 occurrence 的陈旧任务。
		if !sameInstant(*item.DueAt, job.ScheduledFor) &&
			!(item.RepeatNotifyMinutes > 0 && job.ScheduledFor.After(*item.DueAt)) {
			finishCancelled(db, job.ID, "REMINDER_CHANGED")
			return
		}
	}
	var link ReminderChannel
	if err := db.Where("reminder_id = ? AND user_id = ? AND channel = ? AND enabled = ?", item.ID, item.UserID, job.Channel, true).First(&link).Error; err != nil {
		finishCancelled(db, job.ID, "CHANNEL_DISABLED")
		return
	}

	started := time.Now().UTC()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	sendResult, err := sendChannel(ctx, db, job.Channel, job.UserID, item, job.IdempotencyKey, parseChannelTargets(link.Targets))
	cancel()
	finished := time.Now().UTC()
	attemptNo := job.AttemptCount + 1

	attempt := DeliveryAttempt{
		JobID: job.ID, AttemptNo: attemptNo, StartedAt: started, FinishedAt: finished,
		LatencyMS: finished.Sub(started).Milliseconds(),
	}
	if err == nil {
		attempt.Result = "success"
		attempt.ResponseSummary = "sent"
		_ = db.Transaction(func(tx *gorm.DB) error {
			if e := tx.Create(&attempt).Error; e != nil {
				return e
			}
			if e := tx.Model(&DeliveryJob{}).Where("id = ?", job.ID).Updates(map[string]interface{}{
				"status": "succeeded", "attempt_count": attemptNo,
				"external_message_id": sendResult.ExternalID, "locked_at": nil, "worker_id": "",
				"last_error_code": "", "last_error_message": "",
			}).Error; e != nil {
				return e
			}
			// The send succeeded and the user has not completed the reminder
			// yet, so queue the next notification for repeat-notify reminders.
			if err := scheduleRepeatNotify(tx, item, job); err != nil {
				return err
			}
			return rollDailyJob(tx, item, job)
		})
		if job.Channel != ChannelInApp {
			_ = db.Model(&ChannelBinding{}).Where("user_id = ? AND channel = ?", job.UserID, job.Channel).Updates(map[string]interface{}{"last_error_code": "", "last_error_at": nil}).Error
		}
		return
	}

	var classified *deliveryError
	if !errors.As(err, &classified) {
		classified = &deliveryError{Code: "DELIVERY_FAILED", Message: safeError(err)}
	}
	if job.Channel != ChannelInApp {
		_ = db.Model(&ChannelBinding{}).Where("user_id = ? AND channel = ?", job.UserID, job.Channel).Updates(map[string]interface{}{"last_error_code": classified.Code + "：" + truncateRunes(classified.Message, 100), "last_error_at": &finished}).Error
	}
	attempt.ProviderCode = classified.Code
	attempt.ResponseSummary = truncateRunes(classified.Message, 150)
	if classified.Permanent || attemptNo >= 3 {
		attempt.Result = "permanent"
		var failureNotification *Notification
		txErr := db.Transaction(func(tx *gorm.DB) error {
			if e := tx.Create(&attempt).Error; e != nil {
				return e
			}
			if e := tx.Model(&DeliveryJob{}).Where("id = ?", job.ID).Updates(map[string]interface{}{
				"status": "failed", "attempt_count": attemptNo, "locked_at": nil, "worker_id": "",
				"last_error_code": classified.Code, "last_error_message": truncateRunes(classified.Message, 280),
			}).Error; e != nil {
				return e
			}
			if job.Channel != ChannelInApp {
				n := Notification{
					UserID: job.UserID, ReminderID: &job.ReminderID, Type: "channel_failed",
					Title: "“" + truncateRunes(item.Title, 40) + "”发送失败",
					Body:  channelLabel(job.Channel) + "：" + truncateRunes(classified.Message, 120),
				}
				if e := tx.Create(&n).Error; e != nil {
					return e
				}
				failureNotification = &n
			}
			return nil
		})
		if txErr == nil && failureNotification != nil {
			publishNotification(*failureNotification)
		}
		return
	}

	attempt.Result = "transient"
	delays := []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}
	next := time.Now().UTC().Add(delays[attemptNo-1])
	_ = db.Transaction(func(tx *gorm.DB) error {
		if e := tx.Create(&attempt).Error; e != nil {
			return e
		}
		return tx.Model(&DeliveryJob{}).Where("id = ?", job.ID).Updates(map[string]interface{}{
			"status": "retry", "attempt_count": attemptNo, "next_attempt_at": &next,
			"locked_at": nil, "worker_id": "", "last_error_code": classified.Code,
			"last_error_message": truncateRunes(classified.Message, 280),
		}).Error
	})
}

func finishCancelled(db *gorm.DB, jobID uint, code string) {
	_ = db.Model(&DeliveryJob{}).Where("id = ?", jobID).Updates(map[string]interface{}{
		"status": "cancelled", "locked_at": nil, "worker_id": "", "last_error_code": code,
	}).Error
}

// scheduleRepeatNotify queues the next notification for an uncompleted
// repeat-notify reminder: one interval after the occurrence that just fired,
// repeating until the user completes, edits or deletes the reminder — each of
// those rebuilds or cancels pending jobs and thereby ends the chain. The
// upsert keeps the chain idempotent and merges with a rebuilt job that lands
// on the same occurrence (for example a daily rule with a one-day interval).
func scheduleRepeatNotify(tx *gorm.DB, item Reminder, job DeliveryJob) error {
	if item.RepeatNotifyMinutes <= 0 || item.DueAt == nil {
		return nil
	}
	// 次数上限：一条 occurrence 催办够 N 次就停，不再往链条后面排。0 表示
	// 不限（只在完成 / 编辑 / 删除时停）。
	if item.RepeatNotifyCount > 0 {
		// 到点那次不算「催办」，只数之后追加的通知，所以「再提醒 1 次」
		// 就是到点 + 一次追加，用户看到的总通知数是 2。
		if extra := repeatNotifySent(tx, item) - 1; extra >= item.RepeatNotifyCount {
			return nil
		}
	}
	next := job.ScheduledFor.Add(time.Duration(item.RepeatNotifyMinutes) * time.Minute)
	// 逾期一段时间后才开启/重建链条时，被跳过的间隔不再逐个补发（避免一次性
	// 轰炸一串过期通知），直接从现在起排下一个完整间隔。
	if now := time.Now().UTC(); !next.After(now) {
		next = now.Add(time.Duration(item.RepeatNotifyMinutes) * time.Minute)
	}
	raw := fmt.Sprintf("%d|%s|%s|chain", item.ID, job.Channel, next.UTC().Format(time.RFC3339Nano))
	sum := sha256.Sum256([]byte(raw))
	nextJob := DeliveryJob{
		UserID: item.UserID, ReminderID: item.ID, Channel: job.Channel,
		ScheduledFor: next, RunAt: next, Status: "pending",
		IdempotencyKey: hex.EncodeToString(sum[:]),
	}
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "reminder_id"}, {Name: "channel"}, {Name: "scheduled_for"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"run_at": next, "status": "pending", "attempt_count": 0,
			"next_attempt_at": nil, "locked_at": nil, "worker_id": "",
			"idempotency_key": nextJob.IdempotencyKey, "last_error_code": "",
			"last_error_message": "", "external_message_id": "",
		}),
	}).Create(&nextJob).Error
}

// rollDailyJob queues tomorrow's notice for a reminder that only has a daily
// notification time (no concrete date). The chain stops on its own when the
// user completes the reminder, clears the time, or snoozes it — every one of
// those paths cancels pending jobs via rebuildJobs, and the next scan finds
// nothing to roll. The upsert keeps it idempotent if two scans overlap.
func rollDailyJob(tx *gorm.DB, item Reminder, job DeliveryJob) error {
	if item.DueAt != nil || item.DailyNotifyTime == "" || item.CompletedAt != nil {
		return nil
	}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.Local
	}
	// 从这次投递的那一天往后找「下一个还没到的 HH:MM」，避免因为服务器卡顿或
	// 休眠错过了当天时刻而一次性补发多条历史通知。
	next, ok := dailyNotifySlot(job.ScheduledFor.In(loc).AddDate(0, 0, 1), item.DailyNotifyTime, loc)
	if !ok {
		return nil
	}
	now := time.Now()
	for !next.After(now) {
		candidate, ok := dailyNotifySlot(next.In(loc).AddDate(0, 0, 1), item.DailyNotifyTime, loc)
		if !ok {
			return nil
		}
		next = candidate
	}
	scheduledFor := next.UTC()
	raw := fmt.Sprintf("%d|%s|%s|daily", item.ID, scheduledFor.Format(time.RFC3339Nano), job.Channel)
	sum := sha256.Sum256([]byte(raw))
	nextJob := DeliveryJob{
		UserID: item.UserID, ReminderID: item.ID, Channel: job.Channel,
		ScheduledFor: scheduledFor, RunAt: scheduledFor, Status: "pending",
		IdempotencyKey: hex.EncodeToString(sum[:]),
	}
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "reminder_id"}, {Name: "channel"}, {Name: "scheduled_for"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"run_at": scheduledFor, "status": "pending", "attempt_count": 0,
			"next_attempt_at": nil, "locked_at": nil, "worker_id": "",
			"idempotency_key": nextJob.IdempotencyKey, "last_error_code": "",
			"last_error_message": "", "external_message_id": "",
		}),
	}).Create(&nextJob).Error
}

// repeatNotifySent counts the notices already delivered for the current
// occurrence: the on-time job at DueAt plus every chain job after it. The
// window always starts at DueAt (not at the job that just fired, otherwise
// each chain job would only ever see itself), and ends at the next occurrence
// so a repeating reminder never counts the next series' notices.
func repeatNotifySent(tx *gorm.DB, item Reminder) int {
	if item.DueAt == nil {
		return 0
	}
	lower := item.DueAt.UTC()
	upper := occurrenceEnd(item)
	if upper.IsZero() {
		return 0
	}
	var count int64
	if err := tx.Model(&DeliveryJob{}).
		Where("reminder_id = ? AND user_id = ? AND status = ? AND scheduled_for >= ? AND scheduled_for < ?",
			item.ID, item.UserID, "succeeded", lower, upper).
		Count(&count).Error; err != nil {
		return 0
	}
	return int(count)
}

// occurrenceEnd returns the exclusive upper bound of one occurrence's chain:
// the next due time for repeating reminders, otherwise the point where the
// configured number of notices must have been used up.
func occurrenceEnd(item Reminder) time.Time {
	if item.RepeatNotifyCount <= 0 {
		return time.Time{}
	}
	span := time.Duration(item.RepeatNotifyCount+1) * time.Duration(item.RepeatNotifyMinutes) * time.Minute
	upper := item.DueAt.UTC().Add(span)
	if item.DueAt != nil && item.RepeatRule != "" && item.RepeatRule != "none" {
		if next, err := nextOccurrenceWithCalendar(*item.DueAt, item.RepeatRule, item.Calendar, item.LunarAnchor, item.RepeatInterval); err == nil && next.Before(upper) {
			return next.UTC()
		}
	}
	return upper
}

func sameInstant(a, b time.Time) bool {
	return a.UTC().Equal(b.UTC())
}

func channelLabel(channel string) string {
	switch channel {
	case ChannelEmail:
		return "电子邮件"
	case ChannelSMS:
		return "手机短信"
	case ChannelFeishu:
		return "飞书机器人"
	case ChannelQQ:
		return "QQ 机器人"
	case ChannelDingTalk:
		return "钉钉群机器人"
	case ChannelWeChat:
		return "微信通知"
	default:
		return "站内消息"
	}
}
