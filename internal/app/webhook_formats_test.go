package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestChatWebhookSignaturesAndPayloads(t *testing.T) {
	p := notificationPayload{DeliveryID: "42", Event: "opened", At: 1700000000000, Resource: "Production API", Severity: "critical", Title: "原始标题", Description: "Original diagnostic"}
	for _, format := range []string{"generic", "dingtalk", "feishu", "wecom"} {
		t.Run(format, func(t *testing.T) {
			req, err := webhookRequest(context.Background(), channelConfig{URL: "https://example.com/hook?key=existing&access_token=token", Secret: "SEC-test", Format: format}, p, time.UnixMilli(1700000000123))
			if err != nil {
				t.Fatal(err)
			}
			raw, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatal(err)
			}
			var body map[string]any
			if err = json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			if req.URL.Query().Get("key") != "existing" || req.URL.Query().Get("access_token") != "token" {
				t.Fatal("URL credentials lost")
			}
			switch format {
			case "generic":
				var decoded notificationPayload
				json.Unmarshal(raw, &decoded)
				if decoded != p || !strings.HasPrefix(req.Header.Get("X-MonitorGo-Signature"), "sha256=") {
					t.Fatal("generic contract changed")
				}
			case "dingtalk":
				if body["msgtype"] != "markdown" || req.URL.Query().Get("timestamp") != "1700000000123" || req.URL.Query().Get("sign") != "NpzoKTncQ7MSxbFibBrce+1ub+vlCBaXVYQzsx1KJ5Y=" {
					t.Fatalf("DingTalk signature/body: %s %s", req.URL, raw)
				}
			case "feishu":
				if body["msg_type"] != "text" || body["timestamp"] != "1700000000" || body["sign"] != "wVkXGs7tnGGdFP0ROb5TA58qvnldaoxe43r/OZmowJ8=" {
					t.Fatalf("Feishu signature/body: %s", raw)
				}
			case "wecom":
				if body["msgtype"] != "markdown" || body["sign"] != nil || req.URL.Query().Get("sign") != "" {
					t.Fatal("unexpected WeCom signing")
				}
			}
			if format != "generic" {
				if req.Header.Get("X-MonitorGo-Signature") != "" {
					t.Fatal("generic signature leaked into platform format")
				}
				for _, text := range []string{p.Title, p.Description, p.Resource, p.Severity, "42", "2023-11-14T22:13:20Z", "Alert"} {
					if !strings.Contains(string(raw), text) {
						t.Errorf("message missing %q", text)
					}
				}
			}
		})
	}
	p.Title = strings.Repeat("标题", 1000)
	p.Description = strings.Repeat("诊断", 10000)
	p.Resource = strings.Repeat("服务", 1000)
	message := chatMessage(p)
	if len(message) > 4096 || !utf8.ValidString(message) || !strings.Contains(message, "Delivery: 42") || !strings.Contains(message, "…") {
		t.Fatal("long message invalid")
	}
}

func TestSSLDailyReportWebhookFormats(t *testing.T) {
	payload := notificationPayload{
		DeliveryID: "43", Event: sslDailyReportEvent, At: 1794276000000, Title: "SSL 证书日报",
		Description: strings.Repeat("服务 example.test:443 · 正常\n", 499) + "last.example.test:443 · 已过期",
		ChatSummary: "SSL 证书日报\n" + strings.Repeat("example.test:443 · 即将到期\n", 75) + "摘要结束",
	}
	for _, format := range []string{"generic", "dingtalk", "feishu", "wecom"} {
		t.Run(format, func(t *testing.T) {
			received := make(chan []byte, 1)
			receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil || r.Header.Get("X-MonitorGo-Delivery-ID") != payload.DeliveryID {
					t.Error("webhook payload or delivery identifier missing", err)
				}
				received <- body
				io.WriteString(w, `{"errcode":0,"code":0}`)
			}))
			defer receiver.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if detail, err := sendWebhook(ctx, channelConfig{Format: format, URL: receiver.URL}, payload); err != nil {
				t.Fatalf("Webhook %s: %v", detail, err)
			}
			raw := <-received
			if format == "generic" {
				var body notificationPayload
				expected := payload
				expected.ChatSummary = ""
				if err := json.Unmarshal(raw, &body); err != nil || body != expected || strings.Contains(string(raw), "chatSummary") {
					t.Fatal("generic webhook lost detail or leaked chat summary", err)
				}
				return
			}
			var body struct {
				Markdown struct {
					Text    string `json:"text"`
					Content string `json:"content"`
				} `json:"markdown"`
				Content struct {
					Text string `json:"text"`
				} `json:"content"`
			}
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			text := map[string]string{"dingtalk": body.Markdown.Text, "feishu": body.Content.Text, "wecom": body.Markdown.Content}[format]
			if text != payload.ChatSummary+"\nDelivery: 43" || len(text) > 4096 || len(raw) > 20000 {
				t.Fatal("group bot report lost summary content or exceeded size budget")
			}
		})
	}
	payload.ChatSummary = strings.Repeat("摘要", 1000)
	truncated := chatMessage(payload)
	if len(truncated) > 4096 || !utf8.ValidString(truncated) || !strings.HasSuffix(truncated, "…\nDelivery: 43") {
		t.Fatal("oversize group bot report is not safely truncated")
	}
}

func TestSSLDailyReportChatTargetEscapesFormatting(t *testing.T) {
	for _, target := range []string{"service.example.test:443", "[2001:db8::10]:443"} {
		if actual := sslReportChatTarget(target); actual != target {
			t.Fatalf("target %q became %q", target, actual)
		}
	}
	target := "[Click](https://example.test)\n<at user_id=\"all\">\u2028@all\u202e"
	actual := sslReportChatTarget(target)
	if actual != "[Click]（https:／／example.test） ＜at user＿id=\"all\"＞ ＠all " {
		t.Fatalf("chat target still contains formatting or a mention: %q", actual)
	}
}

func TestChatWebhookHTTPResponses(t *testing.T) {
	for _, tc := range []struct {
		format, body string
		ok           bool
	}{
		{"dingtalk", `{"errcode":0}`, true}, {"dingtalk", `{"errcode":310000,"errmsg":"redacted"}`, false},
		{"feishu", `{"code":0}`, true}, {"feishu", `{"code":19021}`, false},
		{"wecom", `{"errcode":0}`, true}, {"wecom", `{"errcode":93000}`, false},
		{"wecom", `{}`, false}, {"wecom", `{"errcode":null}`, false}, {"feishu", `{"code":"0"}`, false},
		{"dingtalk", `not JSON`, false}, {"generic", `not JSON`, true},
	} {
		t.Run(tc.format+tc.body, func(t *testing.T) {
			receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				io.WriteString(w, tc.body)
			}))
			defer receiver.Close()
			detail, err := sendWebhook(context.Background(), channelConfig{Format: tc.format, URL: receiver.URL}, notificationPayload{Event: "test"})
			if (err == nil) != tc.ok {
				t.Fatalf("result %q %v", detail, err)
			}
			if strings.Contains(detail, "redacted") {
				t.Fatal("platform response was reflected")
			}
		})
	}
}

func TestChatWebhookBusinessErrorsRetry(t *testing.T) {
	s, _, c := fixture(t)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"errcode":310000}`) }))
	defer receiver.Close()
	channel := decodeValue[map[string]string](t, c.call("POST", "/notification-channels", channelInput{Name: "DingTalk test", Kind: "webhook", Enabled: true, Config: channelConfig{Format: "dingtalk", URL: receiver.URL}}, 200))
	delivery := decodeValue[map[string]string](t, c.call("POST", "/notification-channels/"+channel["id"]+"/tests", map[string]int{"version": 1}, 200))
	var id int64
	if err := s.Store.DB.QueryRow("SELECT id FROM notification_deliveries WHERE id=?", delivery["deliveryId"]).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for i, delay := range []int64{15000, 60000, 300000, 0} {
		start := now()
		runDelivery(t, s, id)
		var state string
		var attempts int
		var next int64
		if err := s.Store.DB.QueryRow("SELECT state,attempts,next_attempt FROM notification_deliveries WHERE id=?", id).Scan(&state, &attempts, &next); err != nil {
			t.Fatal(err)
		}
		want := "queued"
		if i == 3 {
			want = "failed"
		}
		if state != want || attempts != i+1 || next < start+delay {
			t.Fatalf("attempt %d: %s %d %d", i, state, attempts, next)
		}
	}
}
