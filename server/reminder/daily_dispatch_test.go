package reminder

import (
	"testing"
	"time"
)

// 每日通知的整条链路：到点投递 -> 自动排下一天 -> 完成即停。
// 这里把任务时间挪到过去模拟「已经到点」，再跑一次调度扫描。
func TestDailyReminderJobFiresAndRollsForward(t *testing.T) {
	cleanup := testDB(t)
	defer cleanup()

	created, err := createReminder(appDB, 91, SaveReminderInput{
		Title: "每天吃药", DailyNotifyTime: "08:00", Channels: []string{ChannelInApp},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 把唯一那条任务改成「刚刚到点」，模拟时间流逝。
	// 幂等键是 (提醒, 时刻, 渠道) 的哈希，真实系统里永远跟着 scheduled_for 变；
	// 只挪时间不改键，明天那条新任务就会撞上这个旧键，测出来的是假失败。
	past := time.Now().UTC().Add(-time.Minute)
	if err := appDB.Model(&DeliveryJob{}).Where("reminder_id = ?", created.ID).
		Updates(map[string]interface{}{
			"scheduled_for": past, "run_at": past,
			"idempotency_key": "test-daily-past-key",
		}).Error; err != nil {
		t.Fatal(err)
	}

	dispatchDueJobs(appDB)

	var succeeded int64
	if err := appDB.Model(&DeliveryJob{}).Where("reminder_id = ? AND status = ?", created.ID, "succeeded").
		Count(&succeeded).Error; err != nil {
		t.Fatal(err)
	}
	if succeeded != 1 {
		t.Fatalf("succeeded jobs = %d, want 1", succeeded)
	}

	// 投递成功后必须自动排下一天，否则「每日通知」只响一次就断了。
	var next DeliveryJob
	if err := appDB.Where("reminder_id = ? AND status = ?", created.ID, "pending").First(&next).Error; err != nil {
		t.Fatalf("no follow-up job queued: %v", err)
	}
	if !next.ScheduledFor.After(time.Now()) {
		t.Fatalf("follow-up job must be in the future, got %s", next.ScheduledFor)
	}
	loc, _ := time.LoadLocation("Asia/Shanghai")
	local := next.ScheduledFor.In(loc)
	if local.Hour() != 8 || local.Minute() != 0 {
		t.Fatalf("follow-up scheduled at %s, want 08:00 local", local)
	}

	// 站内通知也要落到通知中心，用户打开应用就能看到。
	var notes int64
	if err := appDB.Model(&Notification{}).Where("user_id = ? AND type = ?", 91, "reminder_due").
		Count(&notes).Error; err != nil {
		t.Fatal(err)
	}
	if notes != 1 {
		t.Fatalf("in-app notifications = %d, want 1", notes)
	}
}

// 用户把每日时刻清掉后，已经排好的任务必须作废，不能继续按旧时刻发。
func TestClearingDailyTimeCancelsPendingJob(t *testing.T) {
	cleanup := testDB(t)
	defer cleanup()

	created, err := createReminder(appDB, 92, SaveReminderInput{
		Title: "每天拉伸", DailyNotifyTime: "21:00", Channels: []string{ChannelInApp},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := updateReminder(appDB, 92, created.ID, SaveReminderInput{
		Title: created.Title, ListID: created.ListID, DailyNotifyTime: "",
		RepeatRule: "none", Channels: []string{ChannelInApp}, Version: created.Version,
	}); err != nil {
		t.Fatal(err)
	}
	var pending int64
	if err := appDB.Model(&DeliveryJob{}).
		Where("reminder_id = ? AND status IN ?", created.ID, []string{"pending", "retry"}).
		Count(&pending).Error; err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Fatalf("pending jobs after clearing the daily time = %d, want 0", pending)
	}
}
