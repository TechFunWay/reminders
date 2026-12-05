package reminder

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"smallgo/server/lunar"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var repeatRules = map[string]bool{
	"none": true, "daily": true, "weekly": true, "monthly": true, "yearly": true, "yearly_lunar": true,
}

type SaveReminderInput struct {
	Title    string     `json:"title"`
	Notes    string     `json:"notes"`
	ListID   uint       `json:"list_id"`
	Priority int        `json:"priority"`
	DueAt    *time.Time `json:"due_at"`
	AllDay   bool       `json:"all_day"`
	// DailyNotifyTime 让「没有日期」的提醒也能每天定时通知，格式 "HH:MM"
	// （Asia/Shanghai）。为空表示不做每日通知。DueAt 非空时它会被清空：
	// 有具体日期时间的提醒由 DueAt 驱动，两套时间同时存在只会互相打架。
	DailyNotifyTime string `json:"daily_notify_time"`
	RepeatRule      string `json:"repeat_rule"`
	// Calendar selects "solar" (default) or "lunar" recurrence for the
	// monthly/yearly rules. The deprecated repeat_rule value "yearly_lunar"
	// is normalized to RepeatRule=yearly + Calendar=lunar on save.
	Calendar string   `json:"calendar"`
	Channels []string `json:"channels"`
	// RepeatInterval multiplies RepeatRule: 3 with "daily" means every three
	// days. 0 or 1 both mean the plain rule ("每天" / "每周" / ...).
	RepeatInterval int `json:"repeat_interval"`
	// RepeatCount caps the series at this many occurrences; 0 = unlimited.
	RepeatCount int `json:"repeat_count"`
	// RepeatNotifyCount caps the re-notify chain at this many extra notices
	// per occurrence; 0 = unlimited.
	RepeatNotifyCount int `json:"repeat_notify_count"`
	// RepeatNotifyMinutes re-notifies an uncompleted reminder on this interval
	// (in minutes) after each due time; 0 disables it.
	RepeatNotifyMinutes int `json:"repeat_notify_minutes"`
	// ChannelTargets optionally maps a multi-target channel (email) to the
	// ChannelBinding IDs this reminder delivers to. Absent or empty means all.
	ChannelTargets map[string][]uint `json:"channel_targets"`
	// LunarAnchor optionally pins the lunar month/day a lunar reminder
	// recurs on, encoded "M:D" (negative M = leap month). When empty, the
	// anchor is derived from DueAt on save.
	LunarAnchor string `json:"lunar_anchor"`
	Version     uint   `json:"version"`
}

func ensureDefaultList(tx *gorm.DB, userID uint) (List, error) {
	var list List
	err := tx.Where("user_id = ? AND is_default = ? AND deleted_at IS NULL", userID, true).First(&list).Error
	if err == nil {
		return list, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return list, err
	}
	list = List{UserID: userID, Name: "提醒", Color: "blue", Icon: "list", IsDefault: true}
	if err := tx.Create(&list).Error; err != nil {
		// Another request may have created it between lookup and insert.
		if findErr := tx.Where("user_id = ? AND is_default = ? AND deleted_at IS NULL", userID, true).First(&list).Error; findErr == nil {
			return list, nil
		}
		return list, err
	}
	return list, nil
}

func validateReminderInput(in *SaveReminderInput) error {
	in.Title = strings.TrimSpace(in.Title)
	in.Notes = strings.TrimSpace(in.Notes)
	if in.Title == "" {
		return errors.New("请输入提醒标题")
	}
	if len([]rune(in.Title)) > 200 {
		return errors.New("提醒标题不能超过 200 个字符")
	}
	if len([]rune(in.Notes)) > 5000 {
		return errors.New("备注不能超过 5000 个字符")
	}
	if in.Priority < 0 || in.Priority > 3 {
		return errors.New("优先级无效")
	}
	if in.RepeatRule == "" {
		in.RepeatRule = "none"
	}
	if !repeatRules[in.RepeatRule] {
		return errors.New("重复规则无效")
	}
	// "yearly_lunar" is the deprecated pre-v0.3.2 spelling of the lunar
	// yearly rule; normalize it so old clients keep working.
	if in.RepeatRule == "yearly_lunar" {
		in.RepeatRule = "yearly"
		in.Calendar = "lunar"
	}
	switch in.Calendar {
	case "", "solar":
		in.Calendar = "solar"
		in.LunarAnchor = ""
	case "lunar":
		if in.RepeatRule != "monthly" && in.RepeatRule != "yearly" {
			return errors.New("农历循环仅支持每月或每年")
		}
		if in.DueAt == nil {
			return errors.New("农历循环需要先选择提醒日期")
		}
		anchor, err := normalizeLunarAnchor(in.LunarAnchor, *in.DueAt)
		if err != nil {
			return err
		}
		in.LunarAnchor = anchor
	default:
		return errors.New("历法无效，仅支持公历或农历")
	}
	if in.RepeatNotifyMinutes < 0 || in.RepeatNotifyMinutes > 60*24*31 {
		return errors.New("过期提醒频率无效，最长 31 天")
	}
	if in.RepeatInterval < 0 || in.RepeatInterval > 365 {
		return errors.New("循环间隔应在 1–365 之间")
	}
	if in.RepeatInterval == 0 {
		in.RepeatInterval = 1
	}
	if in.RepeatCount < 0 || in.RepeatCount > 1000 {
		return errors.New("循环次数应在 1–1000 次之间，0 表示不限")
	}
	if in.RepeatNotifyCount < 0 || in.RepeatNotifyCount > 1000 {
		return errors.New("过期提醒次数应在 1–1000 次之间，0 表示不限")
	}
	// 每日通知时刻：只对「没有具体日期」的提醒生效。有日期时按 DueAt 投递，
	// 这里直接清空，避免用户既设了日期又设了每日时刻、实际只按其中一个走
	// 却看不出来是哪个在生效。
	in.DailyNotifyTime = strings.TrimSpace(in.DailyNotifyTime)
	if in.DueAt != nil {
		in.DailyNotifyTime = ""
	} else if in.DailyNotifyTime != "" {
		normalized, err := normalizeDailyNotifyTime(in.DailyNotifyTime)
		if err != nil {
			return err
		}
		in.DailyNotifyTime = normalized
	}
	// 没有循环规则时，间隔与次数上限都没有意义；清零保证存储口径一致，
	// 也避免用户先把「每天×3」再改成「不重复」后残留一个假的系列上限。
	if in.RepeatRule == "none" {
		in.RepeatInterval = 1
		in.RepeatCount = 0
	}
	if len(in.Channels) == 0 {
		in.Channels = []string{ChannelInApp}
	}
	seen := map[string]bool{}
	clean := make([]string, 0, len(in.Channels))
	for _, ch := range in.Channels {
		ch = strings.ToLower(strings.TrimSpace(ch))
		if !supportedChannels[ch] {
			return fmt.Errorf("不支持的提醒渠道：%s", ch)
		}
		if !seen[ch] {
			seen[ch] = true
			clean = append(clean, ch)
		}
	}
	sort.Strings(clean)
	in.Channels = clean
	// Per-reminder mailbox selection only applies when the email channel is
	// selected; every other key is ignored.
	if in.ChannelTargets != nil {
		cleaned := map[string][]uint{}
		for _, ch := range in.Channels {
			if ch != ChannelEmail {
				continue
			}
			if ids := dedupeUint(in.ChannelTargets[ch]); len(ids) > 0 {
				cleaned[ch] = ids
			}
		}
		in.ChannelTargets = cleaned
	}
	return nil
}

func dedupeUint(values []uint) []uint {
	seen := map[uint]bool{}
	clean := make([]uint, 0, len(values))
	for _, value := range values {
		if value > 0 && !seen[value] {
			seen[value] = true
			clean = append(clean, value)
		}
	}
	sort.Slice(clean, func(i, j int) bool { return clean[i] < clean[j] })
	return clean
}

func createReminder(db *gorm.DB, userID uint, in SaveReminderInput) (ReminderDTO, error) {
	if err := validateReminderInput(&in); err != nil {
		return ReminderDTO{}, err
	}
	var created Reminder
	err := db.Transaction(func(tx *gorm.DB) error {
		if in.ListID == 0 {
			list, err := ensureDefaultList(tx, userID)
			if err != nil {
				return err
			}
			in.ListID = list.ID
		}
		if err := assertListOwner(tx, userID, in.ListID); err != nil {
			return err
		}
		created = Reminder{
			UserID: userID, ListID: in.ListID, Title: in.Title, Notes: in.Notes,
			Priority: in.Priority, DueAt: in.DueAt, AllDay: in.AllDay,
			DailyNotifyTime: in.DailyNotifyTime,
			RepeatRule:      in.RepeatRule, Calendar: in.Calendar, LunarAnchor: in.LunarAnchor,
			RepeatInterval: in.RepeatInterval, RepeatCount: in.RepeatCount,
			RepeatNotifyMinutes: in.RepeatNotifyMinutes, RepeatNotifyCount: in.RepeatNotifyCount,
			Version: 1,
		}
		if err := tx.Create(&created).Error; err != nil {
			return err
		}
		if err := replaceChannels(tx, created, in); err != nil {
			return err
		}
		return rebuildJobs(tx, created, in.Channels)
	})
	if err != nil {
		return ReminderDTO{}, err
	}
	return getReminder(db, userID, created.ID)
}

func updateReminder(db *gorm.DB, userID, reminderID uint, in SaveReminderInput) (ReminderDTO, error) {
	if err := validateReminderInput(&in); err != nil {
		return ReminderDTO{}, err
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		var existing Reminder
		q := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND user_id = ? AND deleted_at IS NULL", reminderID, userID)
		if err := q.First(&existing).Error; err != nil {
			return err
		}
		if in.Version > 0 && existing.Version != in.Version {
			return errVersionConflict
		}
		if in.ListID == 0 {
			in.ListID = existing.ListID
		}
		if err := assertListOwner(tx, userID, in.ListID); err != nil {
			return err
		}
		existing.Title = in.Title
		existing.Notes = in.Notes
		existing.ListID = in.ListID
		existing.Priority = in.Priority
		existing.DueAt = in.DueAt
		existing.AllDay = in.AllDay
		existing.DailyNotifyTime = in.DailyNotifyTime
		existing.RepeatRule = in.RepeatRule
		existing.Calendar = in.Calendar
		existing.LunarAnchor = in.LunarAnchor
		existing.RepeatNotifyMinutes = in.RepeatNotifyMinutes
		existing.RepeatNotifyCount = in.RepeatNotifyCount
		// 循环规则或间隔被改动等于换了一条系列：已完成的次数清零重新计数，
		// 否则「每 3 天 × 5 次」改成「每天 × 2 次」会立刻被判成已用完。
		if existing.RepeatRule != in.RepeatRule || existing.RepeatInterval != in.RepeatInterval {
			existing.RepeatDone = 0
		}
		existing.RepeatInterval = in.RepeatInterval
		existing.RepeatCount = in.RepeatCount
		existing.SnoozedUntil = nil
		existing.Version++
		if err := tx.Save(&existing).Error; err != nil {
			return err
		}
		if err := replaceChannels(tx, existing, in); err != nil {
			return err
		}
		return rebuildJobs(tx, existing, in.Channels)
	})
	if err != nil {
		return ReminderDTO{}, err
	}
	return getReminder(db, userID, reminderID)
}

var errVersionConflict = errors.New("提醒已在其他位置更新，请刷新后重试")

func assertListOwner(tx *gorm.DB, userID, listID uint) error {
	var count int64
	if err := tx.Model(&List{}).Where("id = ? AND user_id = ? AND deleted_at IS NULL", listID, userID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func replaceChannels(tx *gorm.DB, reminder Reminder, in SaveReminderInput) error {
	if err := tx.Where("reminder_id = ? AND user_id = ?", reminder.ID, reminder.UserID).Delete(&ReminderChannel{}).Error; err != nil {
		return err
	}
	rows := make([]ReminderChannel, 0, len(in.Channels))
	for _, ch := range in.Channels {
		row := ReminderChannel{ReminderID: reminder.ID, UserID: reminder.UserID, Channel: ch, Enabled: true}
		if ch == ChannelEmail && len(in.ChannelTargets[ch]) > 0 {
			ids, err := ownedEmailBindingIDs(tx, reminder.UserID, in.ChannelTargets[ch])
			if err != nil {
				return err
			}
			if len(ids) > 0 {
				raw, err := json.Marshal(ids)
				if err != nil {
					return err
				}
				row.Targets = string(raw)
			}
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil
	}
	return tx.Create(&rows).Error
}

// ownedEmailBindingIDs keeps only the IDs that belong to the user's own email
// bindings, so a crafted request cannot reference another account's targets.
func ownedEmailBindingIDs(tx *gorm.DB, userID uint, wanted []uint) ([]uint, error) {
	var ids []uint
	if err := tx.Model(&ChannelBinding{}).
		Where("user_id = ? AND channel = ? AND id IN ?", userID, ChannelEmail, wanted).
		Order("id ASC").Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

func rebuildJobs(tx *gorm.DB, reminder Reminder, channels []string) error {
	if err := tx.Model(&DeliveryJob{}).
		Where("reminder_id = ? AND user_id = ? AND status IN ?", reminder.ID, reminder.UserID, []string{"pending", "retry"}).
		Update("status", "cancelled").Error; err != nil {
		return err
	}
	if reminder.DueAt == nil || reminder.CompletedAt != nil {
		// 没有具体日期但有「每日通知时刻」的提醒照样要排任务：每天那个时刻
		// 发一次，直到完成或清空该时刻（完成时 CompletedAt 非空，这里不再排）。
		if reminder.CompletedAt != nil || reminder.DueAt != nil || reminder.DailyNotifyTime == "" {
			return nil
		}
		return rebuildDailyJobs(tx, reminder, channels)
	}
	// Keep all delivery timestamps in UTC. This matters for SQLite because the
	// scheduler's timestamp predicate compares the stored values as text.
	scheduledFor := reminder.DueAt.UTC()
	runAt := scheduledFor
	if reminder.SnoozedUntil != nil {
		runAt = reminder.SnoozedUntil.UTC()
	}
	for _, ch := range channels {
		raw := fmt.Sprintf("%d|%s|%s|%d", reminder.ID, reminder.DueAt.UTC().Format(time.RFC3339Nano), ch, reminder.Version)
		sum := sha256.Sum256([]byte(raw))
		job := DeliveryJob{
			UserID: reminder.UserID, ReminderID: reminder.ID, Channel: ch,
			ScheduledFor: scheduledFor, RunAt: runAt, Status: "pending",
			IdempotencyKey: hex.EncodeToString(sum[:]),
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "reminder_id"}, {Name: "channel"}, {Name: "scheduled_for"}},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"run_at": runAt, "status": "pending", "attempt_count": 0,
				"next_attempt_at": nil, "locked_at": nil, "worker_id": "",
				"idempotency_key": job.IdempotencyKey, "last_error_code": "",
				"last_error_message": "", "external_message_id": "",
			}),
		}).Create(&job).Error; err != nil {
			return err
		}
	}
	return nil
}

// normalizeDailyNotifyTime 校验并规整「每日通知时刻」。接受 "9:00"、"09:00"、
// "09:00:00" 三种常见写法，统一存成 "HH:MM"；不合法时返回中文提示，由接口
// 原样透出（前端弹 toast，而不是笼统的「保存失败」）。
func normalizeDailyNotifyTime(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	parts := strings.Split(raw, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return "", errors.New("每日通知时间格式应为 HH:MM，例如 09:00")
	}
	hour, errHour := strconv.Atoi(strings.TrimSpace(parts[0]))
	minute, errMinute := strconv.Atoi(strings.TrimSpace(parts[1]))
	if errHour != nil || errMinute != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return "", errors.New("每日通知时间应为 00:00 到 23:59 之间的时刻")
	}
	return fmt.Sprintf("%02d:%02d", hour, minute), nil
}

// dailyNotifySlot 返回「今天（或明天）的 HH:MM」对应的绝对时间点。loc 固定为
// Asia/Shanghai，与本应用其它时间语义一致；跨夏令时等极端情况由调用方按
// 日历逐日推进处理，不在这里做时区推算。
func dailyNotifySlot(day time.Time, hhmm string, loc *time.Location) (time.Time, bool) {
	parts := strings.Split(hhmm, ":")
	if len(parts) != 2 {
		return time.Time{}, false
	}
	hour, errHour := strconv.Atoi(parts[0])
	minute, errMinute := strconv.Atoi(parts[1])
	if errHour != nil || errMinute != nil {
		return time.Time{}, false
	}
	local := day.In(loc)
	return time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, loc), true
}

// rebuildDailyJobs 给「没有日期、只有每日通知时刻」的提醒排下一次投递。
//
// 为什么只排一次而不是一次排很多天：用户随时可能改时刻、清空时刻或完成提醒，
// 一次只保留一个待投递任务，改动时只需取消这一个；每次投递成功后由调度器
// （见 dispatcher.go 的 rollDailyJob）接着排下一天，链条永远不会跑在用户的
// 当前设置前面。
func rebuildDailyJobs(tx *gorm.DB, reminder Reminder, channels []string) error {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.Local
	}
	now := time.Now()
	var slot time.Time
	ok := false
	// 「稍后提醒」优先：用户点了稍后，就该在那个时刻响，而不是等下一次每日时刻。
	// 稍后时间过后，rollDailyJob 会把链条接回每日节奏。
	if reminder.SnoozedUntil != nil && reminder.SnoozedUntil.After(now) {
		slot, ok = *reminder.SnoozedUntil, true
	} else {
		slot, ok = dailyNotifySlot(now, reminder.DailyNotifyTime, loc)
		if !ok {
			return nil
		}
		// 今天的时刻已经过去（或正好是现在）就顺延到明天：新建提醒不该立刻弹一条
		// 「今天的 09:00」通知，那会让用户以为设置错了。
		if !slot.After(now) {
			slot, ok = dailyNotifySlot(now.AddDate(0, 0, 1), reminder.DailyNotifyTime, loc)
			if !ok {
				return nil
			}
		}
	}
	scheduledFor := slot.UTC()
	for _, ch := range channels {
		raw := fmt.Sprintf("%d|%s|%s|daily", reminder.ID, scheduledFor.Format(time.RFC3339Nano), ch)
		sum := sha256.Sum256([]byte(raw))
		job := DeliveryJob{
			UserID: reminder.UserID, ReminderID: reminder.ID, Channel: ch,
			ScheduledFor: scheduledFor, RunAt: scheduledFor, Status: "pending",
			IdempotencyKey: hex.EncodeToString(sum[:]),
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "reminder_id"}, {Name: "channel"}, {Name: "scheduled_for"}},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"run_at": scheduledFor, "status": "pending", "attempt_count": 0,
				"next_attempt_at": nil, "locked_at": nil, "worker_id": "",
				"idempotency_key": job.IdempotencyKey, "last_error_code": "",
				"last_error_message": "", "external_message_id": "",
			}),
		}).Create(&job).Error; err != nil {
			return err
		}
	}
	return nil
}

func getReminder(db *gorm.DB, userID, reminderID uint) (ReminderDTO, error) {
	var item Reminder
	if err := db.Where("id = ? AND user_id = ? AND deleted_at IS NULL", reminderID, userID).First(&item).Error; err != nil {
		return ReminderDTO{}, err
	}
	var channels []ReminderChannel
	if err := db.Where("reminder_id = ? AND user_id = ? AND enabled = ?", item.ID, userID, true).Find(&channels).Error; err != nil {
		return ReminderDTO{}, err
	}
	var list List
	_ = db.Where("id = ? AND user_id = ?", item.ListID, userID).First(&list).Error
	dto := ReminderDTO{Reminder: item, ListName: list.Name}
	for _, ch := range channels {
		dto.Channels = append(dto.Channels, ch.Channel)
		if ch.Channel == ChannelEmail {
			if ids := parseChannelTargets(ch.Targets); len(ids) > 0 {
				dto.ChannelTargets = map[string][]uint{ChannelEmail: ids}
			}
		}
	}
	return dto, nil
}

func parseChannelTargets(raw string) []uint {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var ids []uint
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil
	}
	return ids
}

func listReminders(db *gorm.DB, userID uint, view, query string, listID uint) ([]ReminderDTO, error) {
	var rows []Reminder
	q := db.Where("user_id = ? AND deleted_at IS NULL", userID)
	now := time.Now()
	loc, _ := time.LoadLocation("Asia/Shanghai")
	localNow := now.In(loc)
	startToday := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
	endToday := startToday.AddDate(0, 0, 1)
	switch view {
	case "today":
		// 「每日通知」的提醒没有 due_at，但它每天都会在固定时刻提醒，属于
		// 今天该做的事，必须出现在「今天」里，否则用户设了却看不到。
		q = q.Where("completed_at IS NULL AND ((due_at IS NOT NULL AND due_at < ?) OR daily_notify_time <> '')", endToday)
	case "planned":
		q = q.Where("completed_at IS NULL AND (due_at IS NOT NULL OR daily_notify_time <> '')")
	case "timeline":
		// 时间线视图按到期日把过去（含已完成）与未来的安排排在同一条轴上，
		// 只要求有 due_at，不区分完成状态。
		q = q.Where("due_at IS NOT NULL")
	case "completed":
		q = q.Where("completed_at IS NOT NULL")
	default:
		q = q.Where("completed_at IS NULL")
	}
	if listID > 0 {
		q = q.Where("list_id = ?", listID)
	}
	if query = strings.TrimSpace(query); query != "" {
		like := "%" + query + "%"
		q = q.Where("(title LIKE ? OR notes LIKE ?)", like, like)
	}
	if err := q.Order("CASE WHEN due_at IS NULL THEN 1 ELSE 0 END, due_at ASC, priority DESC, position ASC, id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []ReminderDTO{}, nil
	}

	reminderIDs := make([]uint, 0, len(rows))
	listIDs := make([]uint, 0, len(rows))
	seenLists := make(map[uint]struct{})
	for _, row := range rows {
		reminderIDs = append(reminderIDs, row.ID)
		if _, ok := seenLists[row.ListID]; !ok {
			seenLists[row.ListID] = struct{}{}
			listIDs = append(listIDs, row.ListID)
		}
	}

	var channelRows []ReminderChannel
	if err := db.Where("user_id = ? AND reminder_id IN ? AND enabled = ?", userID, reminderIDs, true).
		Order("reminder_id ASC, id ASC").Find(&channelRows).Error; err != nil {
		return nil, err
	}
	channelsByReminder := make(map[uint][]string, len(rows))
	targetsByReminder := map[uint]map[string][]uint{}
	for _, channel := range channelRows {
		channelsByReminder[channel.ReminderID] = append(channelsByReminder[channel.ReminderID], channel.Channel)
		if channel.Channel == ChannelEmail {
			if ids := parseChannelTargets(channel.Targets); len(ids) > 0 {
				targetsByReminder[channel.ReminderID] = map[string][]uint{ChannelEmail: ids}
			}
		}
	}

	var lists []List
	if err := db.Where("user_id = ? AND id IN ?", userID, listIDs).Find(&lists).Error; err != nil {
		return nil, err
	}
	listNames := make(map[uint]string, len(lists))
	for _, list := range lists {
		listNames[list.ID] = list.Name
	}

	result := make([]ReminderDTO, 0, len(rows))
	for _, row := range rows {
		result = append(result, ReminderDTO{
			Reminder:       row,
			Channels:       channelsByReminder[row.ID],
			ChannelTargets: targetsByReminder[row.ID],
			ListName:       listNames[row.ListID],
		})
	}
	return result, nil
}

// retireDueNotifications 把一条提醒仍未读的到点通知标为已读，供完成、稍后提醒、
// 删除三种处理复用（与提醒的改动放在同一事务里）。这条「到点了」的提醒既然已被
// 处理，通知中心不该再挂着未读角标，其它设备上依赖已读状态的到点补弹（前端
// MainLayout 的 recoverMissedAlerts）也不能再把它弹出来。
func retireDueNotifications(tx *gorm.DB, userID, reminderID uint, at time.Time) error {
	return tx.Model(&Notification{}).
		Where("user_id = ? AND reminder_id = ? AND type = ? AND read_at IS NULL", userID, reminderID, "reminder_due").
		Update("read_at", &at).Error
}

func deleteReminder(db *gorm.DB, userID, reminderID uint) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var item Reminder
		if err := tx.Where("id = ? AND user_id = ? AND deleted_at IS NULL", reminderID, userID).First(&item).Error; err != nil {
			return err
		}
		if err := tx.Model(&DeliveryJob{}).Where("reminder_id = ? AND user_id = ? AND status IN ?", reminderID, userID, []string{"pending", "retry"}).Update("status", "cancelled").Error; err != nil {
			return err
		}
		now := time.Now()
		if err := retireDueNotifications(tx, userID, reminderID, now); err != nil {
			return err
		}
		return tx.Model(&item).Update("deleted_at", &now).Error
	})
}

func completeReminder(db *gorm.DB, userID, reminderID uint) (ReminderDTO, error) {
	err := db.Transaction(func(tx *gorm.DB) error {
		var item Reminder
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND user_id = ? AND deleted_at IS NULL", reminderID, userID).First(&item).Error; err != nil {
			return err
		}
		now := time.Now()
		// 次数上限到了（"共 5 次"已经完成 5 次）就当作一次性提醒结束，
		// 不再推进；RepeatDone 保留下来供界面显示「已完成 5/5 次」。
		seriesExhausted := item.RepeatCount > 0 && item.RepeatDone+1 >= item.RepeatCount
		if item.RepeatRule != "" && item.RepeatRule != "none" && item.DueAt != nil && !seriesExhausted {
			history := Completion{ReminderID: item.ID, UserID: userID, ScheduledFor: item.DueAt, CompletedAt: now, TitleSnapshot: item.Title}
			if err := tx.Create(&history).Error; err != nil {
				return err
			}
			next, err := nextOccurrenceWithCalendar(*item.DueAt, item.RepeatRule, item.Calendar, item.LunarAnchor, item.RepeatInterval)
			if err != nil {
				return err
			}
			item.DueAt = &next
			item.CompletedAt = nil
			item.SnoozedUntil = nil
			item.RepeatDone++
		} else {
			if item.RepeatRule != "" && item.RepeatRule != "none" && item.DueAt != nil {
				// 最后一期：同样记一条完成历史，否则「共 3 次」的第 3 次
				// 会在完成记录里凭空消失。
				history := Completion{ReminderID: item.ID, UserID: userID, ScheduledFor: item.DueAt, CompletedAt: now, TitleSnapshot: item.Title}
				if err := tx.Create(&history).Error; err != nil {
					return err
				}
				item.RepeatDone++
			}
			item.CompletedAt = &now
		}
		item.Version++
		if err := tx.Save(&item).Error; err != nil {
			return err
		}
		var channelRows []ReminderChannel
		if err := tx.Where("reminder_id = ? AND user_id = ? AND enabled = ?", item.ID, userID, true).Find(&channelRows).Error; err != nil {
			return err
		}
		channels := make([]string, 0, len(channelRows))
		for _, row := range channelRows {
			channels = append(channels, row.Channel)
		}
		if err := retireDueNotifications(tx, userID, reminderID, now); err != nil {
			return err
		}
		return rebuildJobs(tx, item, channels)
	})
	if err != nil {
		return ReminderDTO{}, err
	}
	return getReminder(db, userID, reminderID)
}

func restoreReminder(db *gorm.DB, userID, reminderID uint) (ReminderDTO, error) {
	err := db.Transaction(func(tx *gorm.DB) error {
		var item Reminder
		if err := tx.Where("id = ? AND user_id = ? AND deleted_at IS NULL", reminderID, userID).First(&item).Error; err != nil {
			return err
		}
		item.CompletedAt = nil
		item.Version++
		if err := tx.Save(&item).Error; err != nil {
			return err
		}
		var channelRows []ReminderChannel
		if err := tx.Where("reminder_id = ? AND user_id = ? AND enabled = ?", item.ID, userID, true).Find(&channelRows).Error; err != nil {
			return err
		}
		channels := make([]string, 0, len(channelRows))
		for _, row := range channelRows {
			channels = append(channels, row.Channel)
		}
		return rebuildJobs(tx, item, channels)
	})
	if err != nil {
		return ReminderDTO{}, err
	}
	return getReminder(db, userID, reminderID)
}

func snoozeReminder(db *gorm.DB, userID, reminderID uint, until time.Time) (ReminderDTO, error) {
	if !until.After(time.Now()) {
		return ReminderDTO{}, errors.New("稍后提醒时间必须晚于当前时间")
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		var item Reminder
		if err := tx.Where("id = ? AND user_id = ? AND completed_at IS NULL AND deleted_at IS NULL", reminderID, userID).First(&item).Error; err != nil {
			return err
		}
		item.SnoozedUntil = &until
		item.Version++
		if err := tx.Save(&item).Error; err != nil {
			return err
		}
		var channelRows []ReminderChannel
		if err := tx.Where("reminder_id = ? AND user_id = ? AND enabled = ?", item.ID, userID, true).Find(&channelRows).Error; err != nil {
			return err
		}
		channels := make([]string, 0, len(channelRows))
		for _, row := range channelRows {
			channels = append(channels, row.Channel)
		}
		if err := retireDueNotifications(tx, userID, reminderID, time.Now()); err != nil {
			return err
		}
		return rebuildJobs(tx, item, channels)
	})
	if err != nil {
		return ReminderDTO{}, err
	}
	return getReminder(db, userID, reminderID)
}

// nextOccurrenceWithCalendar dispatches to the lunar calendar when the
// reminder follows it, and to the plain Gregorian rules otherwise. Lunar
// recurrence never fails hard here: if the anchor is missing or unreadable
// the reminder simply keeps its current due date, which leaves the delivery
// jobs untouched.
func nextOccurrenceWithCalendar(t time.Time, rule, calendar, anchor string, interval int) (time.Time, error) {
	if interval < 1 {
		interval = 1
	}
	if calendar == "lunar" {
		parsed, ok := parseLunarAnchor(anchor)
		if !ok {
			return t, nil
		}
		loc, _ := time.LoadLocation("Asia/Shanghai")
		switch rule {
		case "monthly":
			return lunar.NextMonthlyOccurrence(parsed.Day, t, loc, interval)
		case "yearly":
			return lunar.NextOccurrence(parsed, t, loc, interval)
		}
	}
	return nextOccurrence(t, rule, interval), nil
}

// parseLunarAnchor decodes the stored "M:D" lunar anchor. A missing colon,
// out-of-range month, or non-positive day means the anchor was never stored
// or is corrupt; the caller falls back to keeping the current due date.
func parseLunarAnchor(anchor string) (lunar.Date, bool) {
	monthStr, dayStr, found := strings.Cut(anchor, ":")
	if !found {
		return lunar.Date{}, false
	}
	month, errMonth := strconv.Atoi(monthStr)
	day, errDay := strconv.Atoi(dayStr)
	if errMonth != nil || errDay != nil {
		return lunar.Date{}, false
	}
	absMonth := month
	if absMonth < 0 {
		absMonth = -absMonth
	}
	if absMonth < 1 || absMonth > 12 || day < 1 || day > 30 {
		return lunar.Date{}, false
	}
	return lunar.Date{Year: 0, Month: month, Day: day}, true
}

// normalizeLunarAnchor validates a client-provided lunar anchor or derives
// one from the reminder's due date when the client did not supply one.
func normalizeLunarAnchor(anchor string, due time.Time) (string, error) {
	anchor = strings.TrimSpace(anchor)
	if anchor == "" {
		loc, _ := time.LoadLocation("Asia/Shanghai")
		converted := lunar.FromTime(due.In(loc))
		return fmt.Sprintf("%d:%d", converted.Month, converted.Day), nil
	}
	parsed, ok := parseLunarAnchor(anchor)
	if !ok {
		return "", errors.New("农历锚点格式无效")
	}
	return fmt.Sprintf("%d:%d", parsed.Month, parsed.Day), nil
}

// nextOccurrence advances one occurrence by rule × interval. Monthly and
// yearly move straight to the target month and clamp the day once, so
// "每 2 个月" from Jan 31 lands on Mar 31 instead of drifting through Feb 28.
func nextOccurrence(t time.Time, rule string, interval int) time.Time {
	if interval < 1 {
		interval = 1
	}
	switch rule {
	case "daily":
		return t.AddDate(0, 0, interval)
	case "weekly":
		return t.AddDate(0, 0, 7*interval)
	case "monthly":
		return addMonthsClamped(t, interval)
	case "yearly":
		return addMonthsClamped(t, 12*interval)
	default:
		return t
	}
}

// addMonthsClamped moves t forward by months, keeping its wall-clock time and
// clamping the day to the target month's last day (Jan 31 → Feb 28).
func addMonthsClamped(t time.Time, months int) time.Time {
	day := t.Day()
	firstOfTarget := time.Date(t.Year(), t.Month()+time.Month(months), 1,
		t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
	lastDay := time.Date(firstOfTarget.Year(), firstOfTarget.Month()+1, 0,
		t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location()).Day()
	if day > lastDay {
		day = lastDay
	}
	return time.Date(firstOfTarget.Year(), firstOfTarget.Month(), day,
		t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}
