package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

const sslReportPath = "/notification-ssl-report"

func reportChannel(t *testing.T, c *testClient, name string, enabled bool) string {
	t.Helper()
	return decodeValue[map[string]string](t, c.call("POST", "/notification-channels", channelInput{
		Name: name, Kind: "webhook", Enabled: enabled, Config: channelConfig{URL: "https://example.com/notify"},
	}, 200))["id"]
}

func TestSSLDailyReportSettingsHTTP(t *testing.T) {
	s, ts, admin := fixture(t)
	t.Logf("HTTP address: %s", ts.URL)
	selected := reportChannel(t, admin, "Selected", true)
	paused := reportChannel(t, admin, "Paused", false)
	defaults := decodeValue[sslDailyReportConfig](t, admin.call("GET", sslReportPath, nil, 200))
	if defaults.Enabled || defaults.Timezone != "Asia/Shanghai" || defaults.ChannelIDs == nil || len(defaults.ChannelIDs) != 0 || defaults.NextRunAt != 0 || defaults.Version != 1 {
		t.Fatalf("defaults: %+v", defaults)
	}
	settings := sslDailyReportSettings{Enabled: true, Timezone: "Asia/Shanghai", ChannelIDs: []string{selected}, Version: 1}
	client(t, ts.URL).call("GET", sslReportPath, nil, 401)
	admin.call("POST", "/users", userInput{Username: "reader", Name: "Reader", Password: "Read-password-123!", Roles: []string{"3"}}, 201)
	reader := client(t, ts.URL)
	reader.login("reader", "Read-password-123!")
	reader.call("GET", sslReportPath, nil, 403)
	reader.call("PATCH", sslReportPath, settings, 403)
	csrf := admin.csrf
	admin.csrf = ""
	admin.call("PATCH", sslReportPath, settings, 403)
	admin.csrf = csrf
	for _, invalid := range []sslDailyReportSettings{
		{Enabled: true, Timezone: "Local", ChannelIDs: []string{selected}, Version: 1},
		{Enabled: true, Timezone: "Moon/Mare", ChannelIDs: []string{selected}, Version: 1},
		{Enabled: true, Timezone: "UTC", Version: 1},
		{Enabled: true, Timezone: "UTC", ChannelIDs: []string{paused}, Version: 1},
		{Enabled: true, Timezone: "UTC", ChannelIDs: []string{selected, selected}, Version: 1},
	} {
		admin.call("PATCH", sslReportPath, invalid, 422)
	}
	updated := decodeValue[sslDailyReportConfig](t, admin.call("PATCH", sslReportPath, settings, 200))
	zone, err := time.LoadLocation(settings.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	next := time.UnixMilli(updated.NextRunAt).In(zone)
	if !updated.Enabled || len(updated.ChannelIDs) != 1 || updated.ChannelIDs[0] != selected || updated.Version != 2 || next.Hour() != 10 || next.Minute() != 0 {
		t.Fatalf("saved: %+v (next %v)", updated, next)
	}
	admin.call("PATCH", sslReportPath, settings, 409)
	var auditCount int
	if err := s.Store.DB.QueryRow(`SELECT count(*) FROM audit_logs WHERE action='保存 SSL 证书日报设置'`).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("audit count: %d, %v", auditCount, err)
	}
}

func TestSSLDailyReportScheduleAndContents(t *testing.T) {
	s, _, admin := fixture(t)
	selected := reportChannel(t, admin, "Selected", true)
	paused := reportChannel(t, admin, "Paused", false)
	reportChannel(t, admin, "Unselected", true)
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	today := time.Date(2026, 11, 9, 10, 0, 0, 0, zone)
	channels, _ := json.Marshal([]string{selected, paused})
	mustSQL(t, s, `UPDATE ssl_daily_report SET enabled=1,channel_ids=?,next_run_at=?`, string(channels), today.AddDate(0, 0, -2).UnixMilli())
	before := today.Add(-time.Minute)
	ctx := context.Background()
	if next, err := s.queueSSLDailyReport(ctx, before); err != nil || next != today.UnixMilli() {
		t.Fatalf("skip older dates before local 10:00: next %d, %v", next, err)
	}
	if next, err := s.queueSSLDailyReport(ctx, before); err != nil || next != today.UnixMilli() {
		t.Fatalf("early tick: next %d, %v", next, err)
	}
	var count int
	if err := s.Store.DB.QueryRow(`SELECT count(*) FROM notification_deliveries`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("queued before 10:00: %d, %v", count, err)
	}
	for _, sample := range []struct {
		name, state, detail, issuer string
		warnDays                    int
		expires                     int64
	}{
		{"timeout.example.com", "failed", "Connect timed out", "", 5, 0},
		{"expired.example.com", "failed", "expired", "Example Issuer", 5, today.Add(-time.Hour).UnixMilli()},
		{"urgent.example.com", "warning", "", "Example Issuer", 5, today.Add(2 * 24 * time.Hour).UnixMilli()},
		{"near.example.com", "warning", "", "Example Issuer", 14, today.Add(10 * 24 * time.Hour).UnixMilli()},
		{"pending.example.com", "unknown", "", "", 5, 0},
	} {
		mustSQL(t, s, `INSERT INTO monitors(name,type,target,group_name,interval_seconds,timeout_seconds,state,detail,ssl_days,certificate_expires_at,certificate_issuer) VALUES(?,'SSL',?,'',86400,10,?,?,?,?,?)`, sample.name, sample.name+":443", sample.state, sample.detail, sample.warnDays, sample.expires, sample.issuer)
	}
	mustSQL(t, s, `WITH RECURSIVE hosts(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM hosts WHERE n<37)
		INSERT INTO monitors(name,type,target,group_name,interval_seconds,timeout_seconds,state,certificate_expires_at,certificate_issuer)
		SELECT printf('healthy-%02d',n),'SSL',printf('healthy-%02d.example.com:443',n),'',86400,10,'healthy',?,'Example CA' FROM hosts`, today.Add(22*24*time.Hour).UnixMilli())
	mustSQL(t, s, `INSERT INTO monitors(name,type,target,group_name,interval_seconds,timeout_seconds,enabled,deleted_at) VALUES
		('archived','SSL','archived.example.com:443','',86400,10,0,1),('paused','SSL','paused.example.com:443','',86400,10,0,NULL),
		('tcp','TCP','tcp.example.com:443','',86400,10,1,NULL)`)
	mustSQL(t, s, `CREATE TRIGGER reject_daily_report BEFORE INSERT ON notification_deliveries WHEN NEW.event='ssl_daily_report' BEGIN SELECT RAISE(ABORT,'test rollback'); END`)
	if _, err := s.queueSSLDailyReport(ctx, today); err == nil {
		t.Fatal("failed delivery insertion must abort the schedule advance")
	}
	var next int64
	if err := s.Store.DB.QueryRow(`SELECT next_run_at FROM ssl_daily_report`).Scan(&next); err != nil || next != today.UnixMilli() {
		t.Fatalf("failed transaction advanced schedule: %d, %v", next, err)
	}
	mustSQL(t, s, `DROP TRIGGER reject_daily_report`)
	// Competing ticks after same-date downtime can enqueue only one report.
	late := today.Add(time.Minute)
	var ticks sync.WaitGroup
	for range 4 {
		ticks.Go(func() {
			next, err := s.queueSSLDailyReport(ctx, late)
			if err != nil || next != today.AddDate(0, 0, 1).UnixMilli() {
				t.Errorf("next %d, %v", next, err)
			}
		})
	}
	ticks.Wait()
	var raw, channel, key string
	if err := s.Store.DB.QueryRow(`SELECT count(*),payload,CAST(channel_id AS TEXT),event_key FROM notification_deliveries`).Scan(&count, &raw, &channel, &key); err != nil || count != 1 || channel != selected || key != "ssl_daily_report:2026-11-09" {
		t.Fatalf("deliveries count=%d channel=%s key=%s, %v", count, channel, key, err)
	}
	var payload notificationPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"2026-11-09 10:01", "共 42 项 · 失败 2 · 紧急 1 · 临近 1 · 待检测 1 · 正常 37", "Connect timed out", "证书已过期", "Example Issuer", "healthy-37.example.com:443"} {
		if !strings.Contains(payload.Description, fragment) {
			t.Fatalf("full report missing %q", fragment)
		}
	}
	if !strings.Contains(payload.ChatSummary, "其余 27 项") || strings.Contains(payload.ChatSummary, "healthy-37") || !strings.Contains(payload.ChatSummary, "timeout.example.com") || !strings.Contains(payload.ChatSummary, "Connect timed out") || !strings.Contains(payload.ChatSummary, "Example CA") {
		t.Fatalf("chat report selection: %q", payload.ChatSummary)
	}
	for _, excluded := range []string{"archived.example.com", "paused.example.com", "tcp.example.com"} {
		if strings.Contains(payload.Description, excluded) {
			t.Fatalf("inactive or non-SSL target included: %s", excluded)
		}
	}
	// Disabling suppresses reports that have not been sent.
	admin.call("PATCH", sslReportPath, sslDailyReportSettings{Timezone: "Asia/Shanghai", Version: 1}, 200)
	var state string
	if err := s.Store.DB.QueryRow(`SELECT state FROM notification_deliveries`).Scan(&state); err != nil || state != "suppressed" {
		t.Fatalf("pending report after disabling: %q, %v", state, err)
	}
}

func TestSSLDailyReportRobotBudget(t *testing.T) {
	s, _, _ := fixture(t)
	at := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
	mustSQL(t, s, `WITH RECURSIVE hosts(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM hosts WHERE n<500)
		INSERT INTO monitors(name,type,target,group_name,interval_seconds,timeout_seconds,state)
		SELECT 'fixture','SSL',printf('故障-<at user_id="all">-host-%03d.example.com:443',n),'',86400,10,'failed' FROM hosts`)
	ctx := context.Background()
	err := s.Store.write(ctx, func(tx *sql.Tx) error {
		report, err := buildSSLDailyReport(ctx, tx, at)
		if err != nil {
			return err
		}
		if !strings.Contains(report.Description, "host-500.example.com:443") || !strings.Contains(report.ChatSummary, "失败 500") || !strings.Contains(report.ChatSummary, "其余") || strings.Contains(report.ChatSummary, "<at") || len(report.ChatSummary) > 3800 || !utf8.ValidString(report.ChatSummary) {
			return fmt.Errorf("bad full or chat report, chat size %d", len(report.ChatSummary))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
