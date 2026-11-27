package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

const sslDailyReportEvent = "ssl_daily_report"

type sslDailyReportSettings struct {
	Enabled    bool     `json:"enabled"`
	Timezone   string   `json:"timezone"`
	ChannelIDs []string `json:"channelIds"`
	Version    int      `json:"version"`
}

type sslDailyReportConfig struct {
	sslDailyReportSettings
	NextRunAt int64 `json:"nextRunAt"`
}

func readSSLDailyReport(row interface{ Scan(...any) error }) (sslDailyReportConfig, error) {
	var cfg sslDailyReportConfig
	var channels string
	if err := row.Scan(&cfg.Enabled, &cfg.Timezone, &channels, &cfg.Version, &cfg.NextRunAt); err != nil {
		return cfg, err
	}
	err := json.Unmarshal([]byte(channels), &cfg.ChannelIDs)
	return cfg, err
}

const sslDailyReportQuery = `SELECT enabled,timezone,channel_ids,version,next_run_at FROM ssl_daily_report WHERE id=1`

// Used with notification_deliveries AS d to recheck permission to send after
// a report is claimed or before a failed report is retried.
const sslDailyReportChannelAllowed = `EXISTS (SELECT 1 FROM ssl_daily_report AS cfg, json_each(cfg.channel_ids) AS selected
	WHERE cfg.id=1 AND cfg.enabled=1 AND CAST(selected.value AS INTEGER)=d.channel_id)`

func (s *Server) getSSLDailyReport(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	return readSSLDailyReport(s.Store.reader().QueryRowContext(r.Context(), sslDailyReportQuery))
}

func (s *Server) saveSSLDailyReport(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	var in sslDailyReportSettings
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	in.Timezone = strings.TrimSpace(in.Timezone)
	if in.Timezone == "" || in.Timezone == "Local" || len(in.Timezone) > 128 {
		return nil, bad("请输入有效的 IANA 时区")
	}
	loc, err := time.LoadLocation(in.Timezone)
	if err != nil {
		return nil, bad("请输入有效的 IANA 时区")
	}
	if in.Enabled && len(in.ChannelIDs) == 0 {
		return nil, bad("请选择至少一个已启用的通知渠道")
	}
	if len(in.ChannelIDs) > 20 {
		return nil, bad("最多配置 20 个通知渠道")
	}
	seen := make(map[string]bool, len(in.ChannelIDs))
	for _, raw := range in.ChannelIDs {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 || idText(id) != raw || seen[raw] {
			return nil, bad("通知渠道编号无效或重复")
		}
		seen[raw] = true
	}
	if in.ChannelIDs == nil {
		in.ChannelIDs = []string{}
	}
	channels, err := json.Marshal(in.ChannelIDs)
	if err != nil {
		return nil, err
	}
	cfg := sslDailyReportConfig{sslDailyReportSettings: in}
	err = s.Store.write(r.Context(), func(tx *sql.Tx) error {
		old, err := readSSLDailyReport(tx.QueryRow(sslDailyReportQuery))
		if err != nil {
			return err
		}
		if old.Version != in.Version {
			return conflict()
		}
		if in.Enabled {
			var active int
			err = tx.QueryRow(`SELECT count(*) FROM notification_channels WHERE enabled=1 AND deleted_at IS NULL AND id IN (SELECT CAST(value AS INTEGER) FROM json_each(?))`, string(channels)).Scan(&active)
			if err != nil {
				return err
			}
			if active != len(in.ChannelIDs) {
				return bad("日报所选渠道已停用或归档")
			}
			cfg.NextRunAt = old.NextRunAt
			if !old.Enabled || old.Timezone != in.Timezone {
				cfg.NextRunAt = nextSSLDailyReport(time.Now().In(loc)).UnixMilli()
			}
		}
		cfg.Version++
		if _, err = tx.Exec(`UPDATE ssl_daily_report SET enabled=?,timezone=?,channel_ids=?,version=?,next_run_at=? WHERE id=1`, cfg.Enabled, cfg.Timezone, string(channels), cfg.Version, cfg.NextRunAt); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE notification_deliveries SET state='suppressed',finished_at=?,detail='已取消待发送的 SSL 证书日报'
			WHERE event=? AND state='queued' AND (NOT ? OR channel_id NOT IN (SELECT CAST(value AS INTEGER) FROM json_each(?)))`, now(), sslDailyReportEvent, cfg.Enabled, string(channels)); err != nil {
			return err
		}
		return auditRequest(tx, r, u.Name, "保存 SSL 证书日报设置", cfg.Timezone)
	})
	return cfg, err
}

func sslDailyReportToday(at time.Time) time.Time {
	return time.Date(at.Year(), at.Month(), at.Day(), 10, 0, 0, 0, at.Location())
}

func nextSSLDailyReport(at time.Time) time.Time {
	today := sslDailyReportToday(at)
	if at.After(today) {
		return today.AddDate(0, 0, 1)
	}
	return today
}

func (s *Server) sslDailyReportLoop(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		next, err := s.queueSSLDailyReport(ctx, time.Now())
		if err != nil && ctx.Err() == nil {
			slog.Error("SSL 证书日报入队失败", "error", err)
		}
		timer.Reset(dueDelay(sql.NullInt64{Int64: next, Valid: next > 0}, err))
	}
}

// A missed 10:00 run can catch up on the same local date. Advance the cursor
// and enqueue all selected deliveries in one transaction so a restart is safe.
func (s *Server) queueSSLDailyReport(ctx context.Context, at time.Time) (int64, error) {
	var next int64
	err := s.Store.reader().QueryRowContext(ctx, `SELECT next_run_at FROM ssl_daily_report WHERE id=1`).Scan(&next)
	if err != nil || next == 0 || at.UnixMilli() < next {
		return next, err
	}
	err = s.Store.write(ctx, func(tx *sql.Tx) error {
		cfg, err := readSSLDailyReport(tx.QueryRow(sslDailyReportQuery))
		if err != nil {
			return err
		}
		next = cfg.NextRunAt
		if !cfg.Enabled || at.UnixMilli() < next {
			return nil
		}
		loc, err := time.LoadLocation(cfg.Timezone)
		if err != nil {
			return err
		}
		local := at.In(loc)
		today := sslDailyReportToday(local)
		if local.Before(today) {
			next = today.UnixMilli()
		} else {
			if err = enqueueSSLDailyReport(ctx, tx, cfg.ChannelIDs, local); err != nil {
				return err
			}
			next = today.AddDate(0, 0, 1).UnixMilli()
		}
		_, err = tx.Exec(`UPDATE ssl_daily_report SET next_run_at=? WHERE id=1`, next)
		return err
	})
	return next, err
}

func enqueueSSLDailyReport(ctx context.Context, tx *sql.Tx, channels []string, at time.Time) error {
	ids, err := json.Marshal(channels)
	if err != nil {
		return err
	}
	report, err := buildSSLDailyReport(ctx, tx, at)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}
	eventKey := fmt.Sprintf("%s:%s", sslDailyReportEvent, at.Format(time.DateOnly))
	_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO notification_deliveries(channel_id,event,event_key,payload,next_attempt,created_at,channel_version)
		SELECT id,?,?,?,?,?,version FROM notification_channels WHERE enabled=1 AND deleted_at IS NULL AND id IN (SELECT CAST(value AS INTEGER) FROM json_each(?))`, sslDailyReportEvent, eventKey, string(raw), at.UnixMilli(), at.UnixMilli(), string(ids))
	return err
}
