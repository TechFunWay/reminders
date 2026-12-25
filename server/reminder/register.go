package reminder

import (
	"time"

	"smallgo/server/apps"
	"smallgo/server/database"
	"smallgo/server/scheduler"
	"smallgo/server/sysconfig"

	"gorm.io/gorm"
)

var appDB *gorm.DB

func init() {
	database.Upgrades = append(database.Upgrades, database.Upgrade{
		Version: "0.1.2", Name: "rename_default_site_title",
		Upgrade: func(db *gorm.DB) error {
			// Preserve administrator customisations; only migrate the old default.
			return db.Model(&database.SystemConfig{}).
				Where("user_id = ? AND key = ? AND value = ?", 0, "site_title", "Reminder").
				Update("value", "提醒事项").Error
		},
	})

	database.Upgrades = append(database.Upgrades, database.Upgrade{
		Version: "0.3.0", Name: "allow_multiple_email_bindings",
		// The old unique index on (user_id, channel) capped every channel at
		// one binding; email now keeps one row per receiving address. The
		// replacement composite index is created by AutoMigrate, so only the
		// legacy unique index needs dropping here.
		Upgrade: func(db *gorm.DB) error {
			return db.Exec("DROP INDEX IF EXISTS idx_user_channel_binding").Error
		},
	})

	database.Upgrades = append(database.Upgrades, database.Upgrade{
		Version: "0.3.2", Name: "normalize_lunar_calendar_column",
		// The old "yearly_lunar" rule spelling becomes rule=yearly plus
		// calendar=lunar, matching the new picker model where the calendar
		// is a separate choice from the repeat interval.
		Upgrade: func(db *gorm.DB) error {
			return db.Exec(`UPDATE reminders SET calendar = 'lunar', repeat_rule = 'yearly' WHERE repeat_rule = 'yearly_lunar'`).Error
		},
	})

	database.Upgrades = append(database.Upgrades, database.Upgrade{
		Version: "0.6.2", Name: "reminder_advance_workday_templates",
		Upgrade: func(db *gorm.DB) error {
			// 历史时间可能混存 Z 与 +08:00；先归一化为 UTC，避免字符串比较误判。
			if err := db.Exec(`UPDATE reminders SET due_at = strftime('%Y-%m-%d %H:%M:%f+00:00', due_at) WHERE due_at IS NOT NULL`).Error; err != nil {
				return err
			}
			if err := db.Exec(`UPDATE reminders SET snoozed_until = strftime('%Y-%m-%d %H:%M:%f+00:00', snoozed_until) WHERE snoozed_until IS NOT NULL`).Error; err != nil {
				return err
			}
			if err := db.Exec(`UPDATE completions SET scheduled_for = strftime('%Y-%m-%d %H:%M:%f+00:00', scheduled_for) WHERE scheduled_for IS NOT NULL`).Error; err != nil {
				return err
			}
			// 任务时间也必须先归一化，否则同一时刻的 +08:00 与 UTC 字符串比较会误分类。
			if err := db.Exec(`UPDATE delivery_jobs SET scheduled_for = strftime('%Y-%m-%d %H:%M:%f+00:00', scheduled_for) WHERE scheduled_for IS NOT NULL`).Error; err != nil {
				return err
			}
			if err := db.Exec(`UPDATE delivery_jobs SET run_at = strftime('%Y-%m-%d %H:%M:%f+00:00', run_at) WHERE run_at IS NOT NULL`).Error; err != nil {
				return err
			}
			if err := db.Exec(`UPDATE delivery_jobs SET occurrence_at = strftime('%Y-%m-%d %H:%M:%f+00:00', occurrence_at) WHERE occurrence_at IS NOT NULL`).Error; err != nil {
				return err
			}
			// 默认清单保持每用户唯一；先合并历史重复值，再建部分唯一索引。
			if err := db.Exec(`UPDATE lists SET is_default = 0 WHERE is_default = 1 AND id NOT IN (SELECT MIN(id) FROM lists WHERE is_default = 1 GROUP BY user_id)`).Error; err != nil {
				return err
			}
			if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_lists_user_default ON lists(user_id) WHERE is_default = 1 AND deleted_at IS NULL`).Error; err != nil {
				return err
			}
			// 历史成功任务早已完成投递，直接标记 finalize，避免升级后每分钟重扫。
			if err := db.Exec(`UPDATE delivery_jobs SET finalized_at = COALESCE(updated_at, created_at, CURRENT_TIMESTAMP) WHERE status = 'succeeded' AND finalized_at IS NULL`).Error; err != nil {
				return err
			}
			// 校验历史链后再回填月/年锚点；无法确认时以当前 DueAt 为安全回退。
			if err := backfillRepeatAnchors(db); err != nil {
				return err
			}
			// AutoMigrate 已把新列默认值补好，这里只给历史任务补分类与归属。
			return db.Exec(`
				UPDATE delivery_jobs
				SET kind = CASE
					WHEN run_at != scheduled_for THEN 'snooze'
					WHEN scheduled_for > (SELECT due_at FROM reminders WHERE id = delivery_jobs.reminder_id) THEN 'repeat'
					WHEN (SELECT due_at IS NULL AND daily_notify_time != '' FROM reminders WHERE id = delivery_jobs.reminder_id) THEN 'daily'
					ELSE 'due'
				END,
				occurrence_at = COALESCE((SELECT due_at FROM reminders WHERE id = delivery_jobs.reminder_id), scheduled_for),
				reminder_version = COALESCE((SELECT version FROM reminders WHERE id = delivery_jobs.reminder_id), 1)
				WHERE kind = 'due'
			`).Error
		},
	})

	database.RegisterModels(
		&List{}, &Reminder{}, &ReminderChannel{}, &Completion{},
		&ChannelBinding{}, &ProviderConfig{}, &QQBindCode{}, &DeliveryJob{}, &DeliveryAttempt{}, &Notification{},
	)

	sysconfig.RegisterConfig(sysconfig.ConfigDef{
		Key: "reminder_default_channels", Scope: sysconfig.ScopeUser, Type: sysconfig.TypeString,
		Default: "inapp", Group: "notification", Label: "默认提醒渠道",
		Description: "新提醒默认使用的渠道，多个渠道以英文逗号分隔",
	})
	sysconfig.RegisterConfig(sysconfig.ConfigDef{
		Key: "reminder_all_day_time", Scope: sysconfig.ScopeUser, Type: sysconfig.TypeString,
		Default: "09:00", Group: "notification", Label: "全天提醒时间",
		Description: "只有日期的提醒在当天何时通知",
	})

	apps.Register(apps.App{
		Name:        "reminder",
		DisplayName: "提醒事项",
		Icon:        "check-circle",
		RoutePrefix: "/reminders",
		NavPosition: 10,
		SetupAuth:   setupAuthRoutes,
		SetupAdmin:  setupAdminRoutes,
		Migrate: func(db *gorm.DB) error {
			appDB = db
			return nil
		},
	})

	scheduler.Register(scheduler.Job{
		Name:       "reminder-delivery",
		Interval:   time.Minute,
		RunAtStart: true,
		Run: func() {
			if appDB != nil {
				dispatchDueJobs(appDB)
			}
		},
	})
	scheduler.Register(scheduler.Job{
		Name: "reminder-qq-gateway", Interval: 30 * time.Second,
		Run: func() {
			if appDB != nil {
				ensureQQGateway(appDB)
			}
		},
	})
}
