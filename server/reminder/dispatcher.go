package reminder

import (
	"context"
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
	// 外部发送可能已被服务端接收；崩溃后不自动重发，只标记结果不确定。
	_ = db.Model(&DeliveryJob{}).
		Where("status = ? AND locked_at < ? AND send_started_at IS NOT NULL AND channel != ?", "processing", staleBefore, ChannelInApp).
		Updates(map[string]interface{}{"status": "failed", "last_error_code": "PROVIDER_SEND_UNCERTAIN", "last_error_message": "发送过程中进程中断，结果不确定，未自动重试", "locked_at": nil, "worker_id": ""}).Error
	_ = db.Model(&DeliveryJob{}).
		Where("status = ? AND locked_at < ?", "processing", staleBefore).
		Updates(map[string]interface{}{"status": "retry", "next_attempt_at": now, "worker_id": "", "locked_at": nil}).Error

	var jobs []DeliveryJob
	if err := db.Where(
		"(status = ? AND run_at <= ?) OR (status = ? AND next_attempt_at <= ?) OR (status = ? AND finalized_at IS NULL)",
		"pending", now, "retry", now, "succeeded",
	).Order("run_at ASC, id ASC").Limit(100).Find(&jobs).Error; err != nil {
		logger.Error("reminder: scan delivery jobs: %v", err)
		return
	}
	// 有界并发避免慢邮件/机器人阻塞全部提醒；SQLite 写事务仍串行，外部 I/O 并行。
	const workers = 4
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for _, job := range jobs {
		if job.Status == "succeeded" && job.FinalizedAt == nil {
			finalizeJob(db, job)
			continue
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(j DeliveryJob) {
			defer wg.Done()
			defer func() { <-sem }()
			processJob(db, j)
		}(job)
	}
	wg.Wait()
}

func processJob(db *gorm.DB, candidate DeliveryJob) {
	now := time.Now().UTC()
	workerID := fmt.Sprintf("local-%d", now.UnixNano())
	result := db.Model(&DeliveryJob{}).
		Where("id = ? AND ((status = ? AND run_at <= ?) OR (status = ? AND next_attempt_at <= ?))", candidate.ID, "pending", now, "retry", now).
		Updates(map[string]interface{}{"status": "processing", "locked_at": &now, "worker_id": workerID})
	if result.Error != nil || result.RowsAffected != 1 {
		return
	}

	var job DeliveryJob
	if err := db.First(&job, candidate.ID).Error; err != nil {
		return
	}
	// 认领与扫描之间任务可能被改成未来时间；加载后再复核一次，避免旧候选
	// 把“周末顺延到周一”的任务周六提前发出去。
	if (job.Status == "pending" && job.RunAt.After(now)) || (job.Status == "retry" && (job.NextAttemptAt == nil || job.NextAttemptAt.After(now))) {
		_ = db.Model(&DeliveryJob{}).Where("id = ?", job.ID).Updates(map[string]interface{}{
			"status": "pending", "locked_at": nil, "worker_id": "",
		}).Error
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
	if job.ReminderVersion != 0 && job.ReminderVersion != item.Version {
		finishCancelled(db, job.ID, "REMINDER_CHANGED")
		return
	}

	if !validJobForReminder(item, job, now) {
		code := "REMINDER_CHANGED"
		if job.Kind == "advance" && item.DueAt != nil && now.After(*item.DueAt) {
			code = "ADVANCE_EXPIRED"
		}
		finishCancelled(db, job.ID, code)
		return
	}

	var link ReminderChannel
	if err := db.Where("reminder_id = ? AND user_id = ? AND channel = ? AND enabled = ?", item.ID, item.UserID, job.Channel, true).First(&link).Error; err != nil {
		finishCancelled(db, job.ID, "CHANNEL_DISABLED")
		return
	}
	var list List
	if err := db.Where("id = ? AND user_id = ? AND deleted_at IS NULL", item.ListID, item.UserID).First(&list).Error; err == nil {
		item.ListName = list.Name
	}
	item.JobID = job.ID
	item.JobKind = job.Kind
	item.JobSequence = job.Sequence
	item.JobRunAt = job.RunAt

	if job.Channel != ChannelInApp {
		sendStarted := time.Now().UTC()
		claim := db.Model(&DeliveryJob{}).Where("id = ? AND status = ? AND worker_id = ?", job.ID, "processing", workerID).Update("send_started_at", &sendStarted)
		if claim.Error != nil || claim.RowsAffected != 1 {
			return
		}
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
		// 先独立提交投递成功：后续排程失败只能重试排程，不能把已成功发送重新变回
		// retry，否则邮件/机器人等无服务端幂等键的渠道会重复投递。
		if txErr := db.Transaction(func(tx *gorm.DB) error {
			if e := tx.Create(&attempt).Error; e != nil {
				return e
			}
			return tx.Model(&DeliveryJob{}).Where("id = ?", job.ID).Updates(map[string]interface{}{
				"status": "succeeded", "attempt_count": attemptNo,
				"external_message_id": sendResult.ExternalID, "locked_at": nil, "worker_id": "",
				"last_error_code": "", "last_error_message": "",
			}).Error
		}); txErr != nil {
			logger.Error("reminder: persist successful delivery %d: %v", job.ID, txErr)
			return
		}
		finalizeJob(db, job)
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
			"status": "retry", "attempt_count": attemptNo, "next_attempt_at": &next, "send_started_at": nil,
			"locked_at": nil, "worker_id": "", "last_error_code": classified.Code,
			"last_error_message": truncateRunes(classified.Message, 280),
		}).Error
	})
}

func finalizeJob(db *gorm.DB, job DeliveryJob) {
	scheduleErr := db.Transaction(func(tx *gorm.DB) error {
		var scheduleErr error
		// 发送成功后再次锁定提醒复核：完成/删除/编辑与发送并发时，不再排后续任务。
		var current Reminder
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND user_id = ? AND deleted_at IS NULL", job.ReminderID, job.UserID).
			First(&current).Error; e != nil {
			if errors.Is(e, gorm.ErrRecordNotFound) {
				scheduleErr = nil
			} else {
				return e
			}
		} else if current.CompletedAt == nil && (job.ReminderVersion == 0 || current.Version == job.ReminderVersion) {
			switch {
			case job.Kind == "advance":
				scheduleErr = nil
			case job.Kind == "snooze":
				if current.SnoozedUntil != nil && sameInstant(*current.SnoozedUntil, job.ScheduledFor) {
					current.SnoozedUntil = nil
					if e := tx.Save(&current).Error; e != nil {
						return e
					}
					if current.DueAt != nil {
						if current.DueAt.After(time.Now()) {
							channels, e := enabledChannels(tx, current)
							if e != nil {
								return e
							}
							scheduleErr = rebuildJobsPreservingSnooze(tx, current, channels)
						} else {
							scheduleErr = scheduleRepeatNotify(tx, current, job)
						}
					} else {
						scheduleErr = rollDailyJob(tx, current, job)
					}
				}
			case current.DueAt == nil:
				scheduleErr = rollDailyJob(tx, current, job)
			default:
				scheduleErr = scheduleRepeatNotify(tx, current, job)
			}
		}
		if scheduleErr != nil {
			return scheduleErr
		}
		now := time.Now().UTC()
		return tx.Model(&DeliveryJob{}).Where("id = ? AND status = ? AND finalized_at IS NULL", job.ID, "succeeded").Update("finalized_at", &now).Error
	})
	if scheduleErr != nil {
		logger.Error("reminder: schedule after delivery %d: %v", job.ID, scheduleErr)
	}
}

func validJobForReminder(item Reminder, job DeliveryJob, now time.Time) bool {
	if job.OccurrenceAt != nil && item.DueAt != nil && !sameInstant(*job.OccurrenceAt, *item.DueAt) {
		return false
	}
	if item.DueAt == nil {
		if item.DailyNotifyTime == "" {
			return false
		}
		if job.Kind == "snooze" {
			if job.ReminderVersion != 0 && job.ReminderVersion != item.Version {
				return false
			}
			if item.SnoozedUntil != nil {
				return sameInstant(*item.SnoozedUntil, job.ScheduledFor)
			}
			return job.OccurrenceAt != nil && sameInstant(*job.OccurrenceAt, job.ScheduledFor)
		}
		// 过期/失败的稍后状态对每日任务视为空；若时间仍未来则只允许稍后任务。
		if item.SnoozedUntil != nil && item.SnoozedUntil.After(now) {
			return false
		}
		return job.Kind == "" || job.Kind == "daily"
	}
	switch job.Kind {
	case "advance":
		return validAdvanceJob(item, job, now)
	case "due", "":
		if sameInstant(*item.DueAt, job.ScheduledFor) {
			return true
		}
		// 兼容迁移前没有 kind 的逾期链条任务。
		return job.Kind == "" && item.RepeatNotifyMinutes > 0 && job.ScheduledFor.After(*item.DueAt)
	case "repeat":
		return item.RepeatNotifyMinutes > 0 && !job.ScheduledFor.Before(*item.DueAt)
	case "snooze":
		if job.ReminderVersion != 0 && job.ReminderVersion != item.Version {
			return false
		}
		if item.SnoozedUntil != nil {
			return sameInstant(*item.SnoozedUntil, job.ScheduledFor)
		}
		// 首个渠道成功后已清掉 SnoozedUntil；同版本、同 occurrence 的其余
		// 渠道任务仍须完成发送。编辑/再次稍后会提升版本并取消旧任务。
		if item.DueAt != nil {
			return job.OccurrenceAt != nil && sameInstant(*job.OccurrenceAt, *item.DueAt)
		}
		return job.OccurrenceAt != nil && sameInstant(*job.OccurrenceAt, job.ScheduledFor)
	default:
		return false
	}
}

func finishCancelled(db *gorm.DB, jobID uint, code string) {
	_ = db.Model(&DeliveryJob{}).Where("id = ?", jobID).Updates(map[string]interface{}{
		"status": "cancelled", "locked_at": nil, "worker_id": "", "last_error_code": code,
	}).Error
}

// scheduleRepeatNotify 只由到期/逾期/稍后任务调用；提前任务不会触发逾期催办。
func scheduleRepeatNotify(tx *gorm.DB, item Reminder, job DeliveryJob) error {
	if job.Kind == "advance" || job.Kind == "daily" || item.RepeatNotifyMinutes <= 0 || item.DueAt == nil {
		return nil
	}
	if item.RepeatNotifyCount > 0 {
		// 当前任务刚标记 succeeded，计数包含它；到期任务也算 1 次基础通知。
		sent, err := repeatNotifySent(tx, item, job.Channel)
		if err != nil {
			return err
		}
		if sent > item.RepeatNotifyCount {
			return nil
		}
	}
	next := job.ScheduledFor.Add(time.Duration(item.RepeatNotifyMinutes) * time.Minute)
	// 仅工作日模式跳过周末逻辑槽，而不是把整条链平移到周一；否则服务器
	// 停一个周末后会在周一晚间连续补发剩余次数。
	if item.WorkdaysOnly {
		for !isWorkday(next) {
			next = next.Add(time.Duration(item.RepeatNotifyMinutes) * time.Minute)
		}
	}
	if now := time.Now().UTC(); !next.After(now) {
		next = now.Add(time.Duration(item.RepeatNotifyMinutes) * time.Minute)
	}
	runAt := adjustWorkday(next, item.WorkdaysOnly)
	sequence := job.Sequence + 1
	if job.Kind == "due" || job.Kind == "snooze" {
		sequence = 1
	}
	occurrence := item.DueAt.UTC()
	return upsertDeliveryJob(tx, newDeliveryJob(item, job.Channel, next, runAt, "repeat", sequence, &occurrence))
}

// rollDailyJob 从本次逻辑 occurrence 的次日继续找下一个未来时刻，并按工作日过滤。
func rollDailyJob(tx *gorm.DB, item Reminder, job DeliveryJob) error {
	if item.DueAt != nil || item.DailyNotifyTime == "" || item.CompletedAt != nil {
		return nil
	}
	loc := shanghai()
	base := job.ScheduledFor
	if job.OccurrenceAt != nil {
		base = *job.OccurrenceAt
	}
	day := base.In(loc).AddDate(0, 0, 1)
	now := time.Now()
	for {
		next, ok := dailyNotifySlot(day, item.DailyNotifyTime, loc)
		if !ok {
			return nil
		}
		if item.WorkdaysOnly {
			next = nextWorkday(next)
		}
		if next.After(now) {
			occurrence := next.UTC()
			return upsertDeliveryJob(tx, newDeliveryJob(item, job.Channel, occurrence, next, "daily", 0, &occurrence))
		}
		day = next.In(loc).AddDate(0, 0, 1)
	}
}

// repeatNotifySent 按渠道统计当前 occurrence 的到期/逾期成功通知，避免多渠道
// 时把别的渠道的投递次数也算进当前渠道的上限。
func repeatNotifySent(tx *gorm.DB, item Reminder, channel string) (int, error) {
	if item.DueAt == nil {
		return 0, nil
	}
	lower := item.DueAt.UTC()
	upper := occurrenceEnd(item)
	if upper.IsZero() {
		return 0, nil
	}
	var count int64
	// 以 occurrence_at 归属计数，而不是 scheduled_for 时间窗；否则很晚的
	// 稍后提醒会落在窗口外，导致 RepeatNotifyCount 永远封不住。
	if err := tx.Model(&DeliveryJob{}).
		Where("reminder_id = ? AND user_id = ? AND channel = ? AND status = ? AND kind IN ? AND (occurrence_at = ? OR (occurrence_at IS NULL AND scheduled_for >= ? AND scheduled_for < ?))",
			item.ID, item.UserID, channel, "succeeded", []string{"due", "repeat", "snooze"}, lower, lower, upper).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return int(count), nil
}

func occurrenceEnd(item Reminder) time.Time {
	if item.DueAt == nil || item.RepeatNotifyCount <= 0 {
		return time.Time{}
	}
	span := time.Duration(item.RepeatNotifyCount+1) * time.Duration(item.RepeatNotifyMinutes) * time.Minute
	upper := item.DueAt.UTC().Add(span)
	if item.RepeatRule != "" && item.RepeatRule != "none" {
		if next, err := nextOccurrenceWithAnchor(*item.DueAt, item.RepeatRule, item.Calendar, item.LunarAnchor, item.RepeatInterval, item.RepeatAnchorAt); err == nil && next.Before(upper) {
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
	case ChannelBark:
		return "Bark 推送"
	default:
		return "站内消息"
	}
}
