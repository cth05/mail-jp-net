// Package captcha xác minh token Google reCAPTCHA (v2 checkbox hoặc v3 điểm số)
// ở phía server qua API siteverify.
package captcha

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Lỗi trả về từ Verify.
var (
	ErrMissing     = errors.New("captcha: thiếu token")
	ErrFailed      = errors.New("captcha: xác minh thất bại")
	ErrUnavailable = errors.New("captcha: không gọi được Google")
	// ErrConfig: Google không nhận ra khoá bí mật (RECAPTCHA_SECRET_KEY sai hoặc
	// thiếu) — lỗi cấu hình của máy chủ, không phải lỗi của người dùng. Khoá bí mật
	// hợp lệ nhưng của một khoá khác thì Google báo invalid-input-response (ErrFailed).
	ErrConfig = errors.New("captcha: Google từ chối RECAPTCHA_SECRET_KEY")
)

// DefaultEndpoint là API siteverify của Google.
const DefaultEndpoint = "https://www.google.com/recaptcha/api/siteverify"

// Action là tên action dùng với reCAPTCHA v3.
const Action = "access"

// Verifier xác minh token. Secret rỗng = tắt captcha (Verify luôn thành công).
type Verifier struct {
	Secret   string
	Version  string  // "v2" hoặc "v3"
	MinScore float64 // chỉ dùng cho v3
	Endpoint string
	Client   *http.Client
}

// Enabled cho biết captcha có được bật không.
func (v *Verifier) Enabled() bool { return v != nil && v.Secret != "" }

type siteverifyResponse struct {
	Success    bool     `json:"success"`
	Score      float64  `json:"score"`
	Action     string   `json:"action"`
	Hostname   string   `json:"hostname"`
	ErrorCodes []string `json:"error-codes"`
}

// Verify kiểm tra token người dùng gửi lên.
func (v *Verifier) Verify(ctx context.Context, token, remoteIP string) error {
	if !v.Enabled() {
		return nil
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return ErrMissing
	}
	if len(token) > 4096 {
		return ErrFailed
	}
	endpoint := v.Endpoint
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	client := v.Client
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	form := url.Values{"secret": {v.Secret}, "response": {token}}
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: HTTP %d", ErrUnavailable, resp.StatusCode)
	}
	var r siteverifyResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&r); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if !r.Success {
		for _, c := range r.ErrorCodes {
			if c == "invalid-input-secret" || c == "missing-input-secret" {
				return fmt.Errorf("%w: %v", ErrConfig, r.ErrorCodes)
			}
		}
		return fmt.Errorf("%w: %v", ErrFailed, r.ErrorCodes)
	}
	if v.Version == "v3" {
		if r.Action != Action {
			return fmt.Errorf("%w: action %q", ErrFailed, r.Action)
		}
		if r.Score < v.MinScore {
			return fmt.Errorf("%w: điểm %.2f < %.2f", ErrFailed, r.Score, v.MinScore)
		}
	}
	return nil
}
