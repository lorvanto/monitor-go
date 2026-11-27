package app

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
	"unicode"
)

const sslDailyReportTitle = "SSL 证书到期检查报告"

type sslReportEntry struct {
	full string
	chat string
}

type sslReportSection struct {
	name    string
	entries []sslReportEntry
}

func sslReportText(value string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, value)), " ")
}

func buildSSLDailyReport(ctx context.Context, tx *sql.Tx, at time.Time) (notificationPayload, error) {
	rows, err := tx.QueryContext(ctx, `SELECT target,state,detail,ssl_days,certificate_expires_at,certificate_issuer
		FROM monitors WHERE type='SSL' AND enabled=1 AND deleted_at IS NULL
		ORDER BY certificate_expires_at,target,id`)
	if err != nil {
		return notificationPayload{}, err
	}
	defer rows.Close()

	failed := sslReportSection{name: "失败"}
	urgent := sslReportSection{name: "紧急"}
	near := sslReportSection{name: "临近"}
	pending := sslReportSection{name: "待检测"}
	healthy := sslReportSection{name: "正常"}
	total := 0
	for rows.Next() {
		var target, state, detail, issuer string
		var warnDays int
		var expires int64
		if err = rows.Scan(&target, &state, &detail, &warnDays, &expires, &issuer); err != nil {
			return notificationPayload{}, err
		}
		total++
		target = sslReportText(target)
		chatTarget := truncateUTF8(sslReportChatTarget(target), 320)
		entry := sslReportEntry{full: target, chat: chatTarget}
		var section *sslReportSection
		expiry := time.UnixMilli(expires).In(at.Location())
		switch {
		case expires > 0 && !expiry.After(at):
			section = &failed
			status := "证书已过期 · 到期 " + expiry.Format(time.DateOnly)
			entry.full += " | " + status
			entry.chat += " | " + status
		case state == "failed":
			section = &failed
			entry.full += " | 检测失败"
			entry.chat += " | 检测失败"
			if diagnostic := sslReportText(detail); diagnostic != "" {
				entry.full += " | " + diagnostic
				entry.chat += " | " + truncateUTF8(sslReportChatTarget(diagnostic), 160)
			}
		case expires <= 0 || (state != "healthy" && state != "warning"):
			section = &pending
			entry.full += " | 尚无证书信息"
		default:
			days := int((expiry.Sub(at)-1)/(24*time.Hour)) + 1
			section = &healthy
			if days <= min(7, warnDays) {
				section = &urgent
			} else if days <= warnDays {
				section = &near
			}
			expiration := fmt.Sprintf(" | 到期 %s | 剩余 %d 天", expiry.Format(time.DateOnly), days)
			entry.full += expiration
			entry.chat += expiration
		}
		if issuer = sslReportText(issuer); issuer != "" {
			entry.full += " | " + issuer
			entry.chat += " | " + truncateUTF8(sslReportChatTarget(issuer), 100)
		}
		section.entries = append(section.entries, entry)
	}
	if err = rows.Err(); err != nil {
		return notificationPayload{}, err
	}

	header := fmt.Sprintf("汇总时间：%s (%s)\n依据各目标最近一次检测结果。\n共 %d 项 · 失败 %d · 紧急 %d · 临近 %d · 待检测 %d · 正常 %d",
		at.Format("2006-01-02 15:04 MST"), at.Location(), total, len(failed.entries), len(urgent.entries), len(near.entries), len(pending.entries), len(healthy.entries))
	sections := []sslReportSection{failed, urgent, near, pending, healthy}
	var full, chat strings.Builder
	full.WriteString(header)
	chat.WriteString(sslDailyReportTitle + "\n" + header)
	const chatBudget = 3800
	const reservedFooter = 100
	shown := 0
	for _, section := range sections {
		if len(section.entries) == 0 {
			continue
		}
		heading := fmt.Sprintf("\n\n%s（%d 项）", section.name, len(section.entries))
		full.WriteString(heading)
		chatHeading := heading
		for i, entry := range section.entries {
			fmt.Fprintf(&full, "\n%d. %s", i+1, entry.full)
			if section.name == healthy.name && i >= 10 {
				continue
			}
			line := fmt.Sprintf("\n%d. %s", i+1, entry.chat)
			if chat.Len()+len(chatHeading)+len(line) <= chatBudget-reservedFooter {
				chat.WriteString(chatHeading)
				chat.WriteString(line)
				chatHeading = ""
				shown++
			}
		}
	}
	if shown < total {
		fmt.Fprintf(&chat, "\n\n其余 %d 项可在服务检测页查看。", total-shown)
	}
	return notificationPayload{Event: sslDailyReportEvent, At: at.UnixMilli(), Title: sslDailyReportTitle, Description: full.String(), ChatSummary: chat.String()}, nil
}
