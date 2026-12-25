package reminder

import "time"

const (
	ChannelInApp    = "inapp"
	ChannelEmail    = "email"
	ChannelSMS      = "sms"
	ChannelFeishu   = "feishu"
	ChannelQQ       = "qq"
	ChannelDingTalk = "dingtalk"
	// ChannelWeChat delivers to a WeChat Work (企业微信) group robot webhook.
	// It is what most mainland users mean by "微信 webhook": a personal WeChat
	// account has no official inbound webhook, so a WeChat Work robot (which
	// pushes into the WeChat client through 企业微信/微信插件) is the only
	// official, reliable path. See sendWeChat for the payload contract.
	ChannelWeChat = "wechat"
	// ChannelBark delivers to the Bark push service (iOS). 用户在 Bark App 里
	// 复制自己的推送地址或设备密钥：只填密钥走官方 api.day.app，填完整地址
	// （官方或自部署 bark-server）则向对应服务器的 /push 发请求；地址校验见
	// normalizeBarkTarget / barkBaseAndKey。
	ChannelBark = "bark"
)

var supportedChannels = map[string]bool{
	ChannelInApp: true, ChannelEmail: true, ChannelSMS: true,
	ChannelFeishu: true, ChannelQQ: true, ChannelDingTalk: true, ChannelWeChat: true, ChannelBark: true,
}

type List struct {
	ID        uint       `gorm:"primarykey" json:"id"`
	UserID    uint       `gorm:"not null;index:idx_reminder_lists_user_position" json:"-"`
	Name      string     `gorm:"size:40;not null" json:"name"`
	Color     string     `gorm:"size:16;not null;default:blue" json:"color"`
	Icon      string     `gorm:"size:32;not null;default:list" json:"icon"`
	Position  int        `gorm:"not null;default:0;index:idx_reminder_lists_user_position" json:"position"`
	IsDefault bool       `gorm:"not null;default:false" json:"is_default"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	DeletedAt *time.Time `gorm:"index" json:"-"`
}

type Reminder struct {
	ID       uint       `gorm:"primarykey" json:"id"`
	UserID   uint       `gorm:"not null;index:idx_reminders_user_due;index:idx_reminders_user_completed" json:"-"`
	ListID   uint       `gorm:"not null;index" json:"list_id"`
	Title    string     `gorm:"size:200;not null" json:"title"`
	Notes    string     `gorm:"type:text" json:"notes"`
	Priority int        `gorm:"not null;default:0" json:"priority"`
	DueAt    *time.Time `gorm:"index:idx_reminders_user_due" json:"due_at"`
	AllDay   bool       `gorm:"not null;default:false" json:"all_day"`
	// DailyNotifyTime 是「没有日期的提醒」的每日通知时刻，格式 "HH:MM"
	// （Asia/Shanghai）。DueAt 为空且它非空时，投递任务按天滚动：每天到这个
	// 时刻发一次，直到用户完成或清空该时间。DueAt 非空的提醒一律按 DueAt
	// 驱动，保存时会把它清空，避免两套时间同时生效。
	DailyNotifyTime string `gorm:"size:5" json:"daily_notify_time,omitempty"`
	RepeatRule      string `gorm:"size:16;not null;default:none" json:"repeat_rule"`
	// Calendar selects which calendar the repeat rule follows: "solar"
	// (Gregorian, default) or "lunar" (Chinese lunar calendar). Only
	// monthly/yearly observe the lunar calendar; daily and weekly are
	// calendar-independent and always stay "solar".
	Calendar string `gorm:"size:8;not null;default:solar" json:"calendar"`
	// LunarAnchor stores the lunar month/day this reminder recurs on when
	// Calendar is "lunar" and the rule is monthly/yearly, encoded as "M:D"
	// where a negative month denotes the leap month. For monthly rules only
	// the day part is used. Empty for every other combination.
	LunarAnchor string `gorm:"size:8" json:"lunar_anchor,omitempty"`
	// RepeatNotifyMinutes re-notifies an uncompleted reminder on a fixed
	// interval after each due time; 0 disables the behaviour.
	RepeatNotifyMinutes int `gorm:"not null;default:0" json:"repeat_notify_minutes"`
	// RepeatInterval is the multiplier of RepeatRule: 1 means "every day /
	// week / month / year", 3 means "every 3 days" and so on. Stored 1 for
	// every non-repeating reminder; older rows migrated with the default 1.
	RepeatInterval int `gorm:"not null;default:1" json:"repeat_interval"`
	// RepeatCount caps how many occurrences the series has in total; 0 means
	// it repeats forever. RepeatDone counts the occurrences already completed
	// in the current series and is what "第 2/5 次" is rendered from.
	RepeatCount int `gorm:"not null;default:0" json:"repeat_count"`
	RepeatDone  int `gorm:"not null;default:0" json:"repeat_done"`
	// RepeatNotifyCount caps how many times one occurrence re-notifies before
	// the chain stops on its own; 0 means unlimited (stop only on completion,
	// edit or delete).
	RepeatNotifyCount int `gorm:"not null;default:0" json:"repeat_notify_count"`
	// AdvanceNotifyMinutes/Count 在到期前按固定周期提醒；0 表示关闭。
	// 例如 DueAt=18:00、间隔 60 分钟、次数 3，会在 15:00/16:00/17:00 各提醒一次，
	// 到期那次仍由普通 due 任务负责。已过去的提前槽位不补发。
	AdvanceNotifyMinutes int `gorm:"not null;default:0" json:"advance_notify_minutes"`
	AdvanceNotifyCount   int `gorm:"not null;default:0" json:"advance_notify_count"`
	// WorkdaysOnly 只跳过周六/周日（Asia/Shanghai），不含法定节假日与调休。
	// DueAt 保持逻辑时间不变，实际 run_at 顺延到下一工作日；提前任务落在周末
	// 时跳过，若全部跳过则在前一工作日补一条。
	WorkdaysOnly bool `gorm:"not null;default:false" json:"workdays_only"`
	// TemplateID 选择通知文案模板；空值/未知值按 default 处理。
	TemplateID string `gorm:"size:32;not null;default:default" json:"template_id"`
	// RepeatAnchorAt 保存公历月/年循环的原始墙钟锚点，避免 Jan31→Feb28→Mar28、
	// 闰日→平年→再平年逐次漂移。旧数据由迁移回填。
	RepeatAnchorAt *time.Time `json:"repeat_anchor_at,omitempty"`
	// ListName 仅用于文案渲染，不入库。
	ListName string `gorm:"-" json:"-"`
	// 以下字段仅在投递时由 DeliveryJob 注入，用于模板渲染，不入库。
	JobID        uint              `gorm:"-" json:"-"`
	JobKind      string            `gorm:"-" json:"-"`
	JobSequence  int               `gorm:"-" json:"-"`
	JobRunAt     time.Time         `gorm:"-" json:"-"`
	CompletedAt  *time.Time        `gorm:"index:idx_reminders_user_completed" json:"completed_at"`
	SnoozedUntil *time.Time        `json:"snoozed_until"`
	Position     int               `gorm:"not null;default:0" json:"position"`
	Version      uint              `gorm:"not null;default:1" json:"version"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
	DeletedAt    *time.Time        `gorm:"index" json:"-"`
	Channels     []ReminderChannel `gorm:"foreignKey:ReminderID" json:"-"`
}

type ReminderChannel struct {
	ID         uint   `gorm:"primarykey" json:"id"`
	ReminderID uint   `gorm:"not null;uniqueIndex:idx_reminder_channel" json:"reminder_id"`
	UserID     uint   `gorm:"not null;index" json:"-"`
	Channel    string `gorm:"size:16;not null;uniqueIndex:idx_reminder_channel" json:"channel"`
	Enabled    bool   `gorm:"not null;default:true" json:"enabled"`
	// Targets stores a JSON array of ChannelBinding IDs this reminder delivers
	// to. Only meaningful for the email channel; empty means every active
	// binding of the user.
	Targets   string    `gorm:"type:text" json:"-"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Completion struct {
	ID            uint       `gorm:"primarykey" json:"id"`
	ReminderID    uint       `gorm:"not null;index" json:"reminder_id"`
	UserID        uint       `gorm:"not null;index" json:"-"`
	ScheduledFor  *time.Time `json:"scheduled_for"`
	CompletedAt   time.Time  `gorm:"index" json:"completed_at"`
	TitleSnapshot string     `gorm:"size:200;not null" json:"title"`
}

type ChannelBinding struct {
	ID            uint       `gorm:"primarykey" json:"id"`
	UserID        uint       `gorm:"not null;index:idx_channel_bindings_user_channel" json:"-"`
	Channel       string     `gorm:"size:16;not null;index:idx_channel_bindings_user_channel" json:"channel"`
	Target        string     `gorm:"type:text;not null" json:"-"`
	TargetMasked  string     `gorm:"size:120;not null" json:"target_masked"`
	Status        string     `gorm:"size:16;not null;default:active;index" json:"status"`
	VerifiedAt    *time.Time `json:"verified_at"`
	LastTestedAt  *time.Time `json:"last_tested_at"`
	LastErrorCode string     `gorm:"size:64" json:"last_error_code,omitempty"`
	LastErrorAt   *time.Time `json:"last_error_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// ProviderConfig stores administrator-managed provider credentials. The secret
// is encrypted with the installation key and never returned by APIs.
type ProviderConfig struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	Provider  string    `gorm:"size:32;not null;uniqueIndex" json:"provider"`
	Secret    string    `gorm:"type:text;not null" json:"-"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// QQBindCode links a signed-in Reminder user to a QQ C2C conversation without
// ever asking that person to find a platform OpenID.
type QQBindCode struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	UserID    uint      `gorm:"not null;index" json:"-"`
	Code      string    `gorm:"size:12;not null;uniqueIndex" json:"code"`
	ExpiresAt time.Time `gorm:"not null;index" json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

type DeliveryJob struct {
	ID           uint      `gorm:"primarykey" json:"id"`
	UserID       uint      `gorm:"not null;index" json:"-"`
	ReminderID   uint      `gorm:"not null;uniqueIndex:idx_delivery_occurrence" json:"reminder_id"`
	Channel      string    `gorm:"size:16;not null;uniqueIndex:idx_delivery_occurrence;index" json:"channel"`
	ScheduledFor time.Time `gorm:"not null;uniqueIndex:idx_delivery_occurrence;index" json:"scheduled_for"`
	RunAt        time.Time `gorm:"not null;index:idx_delivery_due,priority:2" json:"run_at"`
	Status       string    `gorm:"size:16;not null;default:pending;index:idx_delivery_due,priority:1;index:idx_delivery_status_locked,priority:1;index:idx_delivery_finalize,priority:1" json:"status"`
	// Kind 区分 advance/due/repeat/daily/snooze；旧任务由迁移回填为 due。
	Kind string `gorm:"size:16;not null;default:due" json:"kind"`
	// Sequence 是提前提醒或逾期催办的序号；到期/每日/稍后为 0。
	Sequence int `gorm:"not null;default:0" json:"sequence"`
	// ReminderVersion 用于作废编辑前残留的陈旧任务。
	ReminderVersion uint `gorm:"not null;default:1" json:"reminder_version"`
	// OccurrenceAt 是任务所属的逻辑时间（dated=DueAt，daily=当日 HH:MM）。
	OccurrenceAt *time.Time `json:"occurrence_at,omitempty"`
	// FinalizedAt 非空表示投递成功后的后续排程已完成；succeeded 但为空表示
	// 需要由调度器重试 finalize，绝不重新发送外部消息。
	FinalizedAt *time.Time `gorm:"index:idx_delivery_finalize,priority:2" json:"finalized_at,omitempty"`
	// SendStartedAt 在外部渠道发送前落库；崩溃后标记结果不确定而非盲目重发。
	SendStartedAt     *time.Time `json:"send_started_at,omitempty"`
	AttemptCount      int        `gorm:"not null;default:0" json:"attempt_count"`
	NextAttemptAt     *time.Time `gorm:"index" json:"next_attempt_at,omitempty"`
	LockedAt          *time.Time `gorm:"index:idx_delivery_status_locked,priority:2" json:"locked_at,omitempty"`
	WorkerID          string     `gorm:"size:64" json:"worker_id,omitempty"`
	IdempotencyKey    string     `gorm:"size:64;not null;uniqueIndex" json:"idempotency_key"`
	LastErrorCode     string     `gorm:"size:64" json:"last_error_code,omitempty"`
	LastErrorMessage  string     `gorm:"size:300" json:"last_error_message,omitempty"`
	ExternalMessageID string     `gorm:"size:200" json:"external_message_id,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

type DeliveryAttempt struct {
	ID              uint      `gorm:"primarykey" json:"id"`
	JobID           uint      `gorm:"not null;index" json:"job_id"`
	AttemptNo       int       `gorm:"not null" json:"attempt_no"`
	StartedAt       time.Time `json:"started_at"`
	FinishedAt      time.Time `json:"finished_at"`
	Result          string    `gorm:"size:16;not null" json:"result"`
	ProviderCode    string    `gorm:"size:100" json:"provider_code,omitempty"`
	LatencyMS       int64     `json:"latency_ms"`
	ResponseSummary string    `gorm:"size:300" json:"response_summary,omitempty"`
}

type Notification struct {
	ID            uint       `gorm:"primarykey" json:"id"`
	UserID        uint       `gorm:"not null;index:idx_notifications_user_read" json:"-"`
	ReminderID    *uint      `gorm:"index" json:"reminder_id,omitempty"`
	DeliveryJobID *uint      `gorm:"uniqueIndex" json:"delivery_job_id,omitempty"`
	Type          string     `gorm:"size:32;not null" json:"type"`
	Title         string     `gorm:"size:200;not null" json:"title"`
	Body          string     `gorm:"size:500" json:"body"`
	ReadAt        *time.Time `gorm:"index:idx_notifications_user_read" json:"read_at,omitempty"`
	CreatedAt     time.Time  `gorm:"index" json:"created_at"`
}

type ReminderDTO struct {
	Reminder
	Channels       []string          `json:"channels"`
	ChannelTargets map[string][]uint `json:"channel_targets,omitempty"`
	ListName       string            `json:"list_name"`
}

type ListDTO struct {
	List
	OpenCount int64 `json:"open_count"`
}

type ChannelStatus struct {
	Channel      string `json:"channel"`
	Label        string `json:"label"`
	Configured   bool   `json:"configured"`
	Bound        bool   `json:"bound"`
	Status       string `json:"status"`
	TargetMasked string `json:"target_masked,omitempty"`
	BotLink      string `json:"bot_link,omitempty"`
	Description  string `json:"description"`
	// Bindings lists every bound target for channels that allow more than
	// one (currently email). Each item exposes only the masked address.
	Bindings []ChannelBindingItem `json:"bindings,omitempty"`
}

type ChannelBindingItem struct {
	ID           uint   `json:"id"`
	TargetMasked string `json:"target_masked"`
	Status       string `json:"status"`
}
