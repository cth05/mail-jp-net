package public

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mailjp/internal/captcha"
	"mailjp/internal/httpx"
	"mailjp/internal/stats"
)

// TestAccessCaptchaErrors: khoá bí mật bị Google từ chối là lỗi cấu hình (503,
// không tính là lượt bị chặn), còn token sai là lỗi của người dùng (400, bị chặn).
func TestAccessCaptchaErrors(t *testing.T) {
	cases := []struct {
		google  string
		status  int
		code    string
		blocked int64
	}{
		{`{"success":false,"error-codes":["invalid-input-secret"]}`, 503, "captcha_unavailable", 0},
		{`{"success":false,"error-codes":["missing-input-secret"]}`, 503, "captcha_unavailable", 0},
		{`{"success":false,"error-codes":["invalid-input-response"]}`, 400, "captcha_failed", 1},
		{`{"success":false,"error-codes":["timeout-or-duplicate"]}`, 400, "captcha_failed", 1},
	}
	for _, tc := range cases {
		google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, tc.google)
		}))
		counters := stats.NewCounters()
		h, err := New(Options{
			Domains: []string{"flashmail.pro", "mail-jp.net"}, Counters: counters, IP: httpx.IPResolver{},
			Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
			Captcha:  &captcha.Verifier{Secret: "s3cret", Version: "v2", Endpoint: google.URL},
			Tokens:   NewTokens("session-secret-for-tests-0123456789", time.Hour),
			SiteName: "mail-jp.net", RecaptchaSiteKey: "site", RecaptchaVersion: "v2",
			AccessPerMinute: 100, MailboxesPerHour: 100, APIPerMinute: 100,
		})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/access", strings.NewReader(`{"email":"an@mail-jp.net","captcha":"tok"}`))
		h.postAccess(rec, req)
		var body struct {
			Error string `json:"error"`
		}
		json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != tc.status || body.Error != tc.code || counters.Peek().Blocked != tc.blocked {
			t.Errorf("%s: %d %q blocked=%d, muốn %d %q blocked=%d",
				tc.google, rec.Code, body.Error, counters.Peek().Blocked, tc.status, tc.code, tc.blocked)
		}
		google.Close()
	}
}
