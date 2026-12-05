package reminder

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNormalizeWeChatWebhook(t *testing.T) {
	got, err := normalizeTarget(ChannelWeChat, "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=test-key")
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=test-key"; got != want {
		t.Fatalf("webhook = %q, want %q", got, want)
	}
	for _, raw := range []string{
		"http://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=test-key",
		"https://example.com/cgi-bin/webhook/send?key=test-key",
		"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=test-key&key=second-key",
		"https://qyapi.weixin.qq.com/cgi-bin/webhook/send",
		"https://qyapi.weixin.qq.com/cgi-bin/webhook/other?key=test-key",
	} {
		if _, err := normalizeTarget(ChannelWeChat, raw); err == nil {
			t.Fatalf("expected %q to be rejected", raw)
		}
	}
	if got := maskTarget(ChannelWeChat, "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=secret"); got != "企业微信群机器人 Webhook（已加密）" {
		t.Fatalf("masked webhook = %q", got)
	}
}

func TestSendWeChatPostsPlainTextToRobot(t *testing.T) {
	var got map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s", r.Method)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer server.Close()

	item := Reminder{Title: "交水电费", Notes: "记得用家庭账户"}
	if _, err := sendWeChat(context.Background(), nil, server.URL, item); err != nil {
		t.Fatal(err)
	}
	if got["msgtype"] != "text" {
		t.Fatalf("msgtype = %v, want text", got["msgtype"])
	}
	text, _ := got["text"].(map[string]interface{})
	content, _ := text["content"].(string)
	for _, want := range []string{"交水电费", "记得用家庭账户", "提醒事项"} {
		if !strings.Contains(content, want) {
			t.Fatalf("content %q does not contain %q", content, want)
		}
	}
}

func TestSendWeChatSurfacesRobotErrorCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"errcode":93000,"errmsg":"invalid webhook url"}`))
	}))
	defer server.Close()

	_, err := sendWeChat(context.Background(), nil, server.URL, Reminder{Title: "测试"})
	if err == nil {
		t.Fatal("expected an error for a non-zero errcode")
	}
	classified, ok := err.(*deliveryError)
	if !ok {
		t.Fatalf("error type = %T, want *deliveryError", err)
	}
	if !classified.Permanent || classified.Code != "WECHAT_SEND_FAILED" {
		t.Fatalf("classified = %#v", classified)
	}
	if !strings.Contains(classified.Message, "93000") {
		t.Fatalf("message %q must carry the robot errcode", classified.Message)
	}
}

func TestNormalizeDailyNotifyTime(t *testing.T) {
	for raw, want := range map[string]string{"9:05": "09:05", "09:05": "09:05", " 23:59 ": "23:59", "09:05:00": "09:05"} {
		got, err := normalizeDailyNotifyTime(raw)
		if err != nil {
			t.Fatalf("normalizeDailyNotifyTime(%q): %v", raw, err)
		}
		if got != want {
			t.Fatalf("normalizeDailyNotifyTime(%q) = %q, want %q", raw, got, want)
		}
	}
	for _, raw := range []string{"24:00", "09:60", "0900", "-1:00", "abc"} {
		if _, err := normalizeDailyNotifyTime(raw); err == nil {
			t.Fatalf("expected %q to be rejected", raw)
		}
	}
}

func TestUndatedReminderWithDailyTimeSchedulesOneJob(t *testing.T) {
	cleanup := testDB(t)
	defer cleanup()

	created, err := createReminder(appDB, 77, SaveReminderInput{
		Title: "每天喝水", DailyNotifyTime: "09:30", Channels: []string{ChannelInApp},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.DailyNotifyTime != "09:30" {
		t.Fatalf("daily_notify_time = %q", created.DailyNotifyTime)
	}

	var jobs []DeliveryJob
	if err := appDB.Where("reminder_id = ? AND status = ?", created.ID, "pending").Find(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 {
		t.Fatalf("pending jobs = %d, want exactly 1", len(jobs))
	}
	loc, _ := time.LoadLocation("Asia/Shanghai")
	local := jobs[0].ScheduledFor.In(loc)
	if local.Hour() != 9 || local.Minute() != 30 {
		t.Fatalf("job scheduled at %s, want 09:30 local", local)
	}
	if !jobs[0].ScheduledFor.After(time.Now()) {
		t.Fatalf("job must be scheduled in the future, got %s", jobs[0].ScheduledFor)
	}
}

func TestDueReminderClearsDailyTime(t *testing.T) {
	cleanup := testDB(t)
	defer cleanup()

	due := time.Now().Add(time.Hour).Truncate(time.Second)
	created, err := createReminder(appDB, 78, SaveReminderInput{
		Title: "带日期", DueAt: &due, DailyNotifyTime: "09:30", Channels: []string{ChannelInApp},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.DailyNotifyTime != "" {
		t.Fatalf("daily time must be cleared for a dated reminder, got %q", created.DailyNotifyTime)
	}
}

func TestCompletingUndatedDailyReminderStopsTheChain(t *testing.T) {
	cleanup := testDB(t)
	defer cleanup()

	created, err := createReminder(appDB, 79, SaveReminderInput{
		Title: "每天拉伸", DailyNotifyTime: "20:00", Channels: []string{ChannelInApp},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := completeReminder(appDB, 79, created.ID); err != nil {
		t.Fatal(err)
	}
	var pending int64
	if err := appDB.Model(&DeliveryJob{}).
		Where("reminder_id = ? AND status IN ?", created.ID, []string{"pending", "retry"}).
		Count(&pending).Error; err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Fatalf("completing the reminder must cancel pending jobs, got %d", pending)
	}
}

func TestUndatedDailyReminderAppearsInTodayView(t *testing.T) {
	cleanup := testDB(t)
	defer cleanup()

	if _, err := createReminder(appDB, 80, SaveReminderInput{
		Title: "每天读书", DailyNotifyTime: "21:00", Channels: []string{ChannelInApp},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := listReminders(appDB, 80, "today", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Title != "每天读书" {
		t.Fatalf("today view rows = %#v", rows)
	}
}
