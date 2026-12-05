package captcha

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func fakeGoogle(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("secret") != "s3cret" || r.PostFormValue("response") == "" {
			t.Errorf("form sai: %v", r.PostForm)
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestDisabled(t *testing.T) {
	if err := (&Verifier{}).Verify(context.Background(), "", ""); err != nil {
		t.Fatal(err)
	}
}

func TestV2(t *testing.T) {
	ok := &Verifier{Secret: "s3cret", Version: "v2", Endpoint: fakeGoogle(t, `{"success":true}`)}
	if err := ok.Verify(context.Background(), "tok", "1.2.3.4"); err != nil {
		t.Fatal(err)
	}
	if err := ok.Verify(context.Background(), "", ""); !errors.Is(err, ErrMissing) {
		t.Fatalf("thiếu token: %v", err)
	}
	bad := &Verifier{Secret: "s3cret", Version: "v2", Endpoint: fakeGoogle(t, `{"success":false,"error-codes":["invalid-input-response"]}`)}
	if err := bad.Verify(context.Background(), "tok", ""); !errors.Is(err, ErrFailed) {
		t.Fatalf("token sai: %v", err)
	}
	wrongSecret := &Verifier{Secret: "s3cret", Version: "v2", Endpoint: fakeGoogle(t, `{"success":false,"error-codes":["invalid-input-secret"]}`)}
	if err := wrongSecret.Verify(context.Background(), "tok", ""); !errors.Is(err, ErrConfig) {
		t.Fatalf("khoá bí mật sai phải là lỗi cấu hình: %v", err)
	}
	down := &Verifier{Secret: "s3cret", Endpoint: "http://127.0.0.1:1"}
	if err := down.Verify(context.Background(), "tok", ""); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Google lỗi: %v", err)
	}
}

func TestV3Score(t *testing.T) {
	low := &Verifier{Secret: "s3cret", Version: "v3", MinScore: 0.5, Endpoint: fakeGoogle(t, `{"success":true,"score":0.3,"action":"access"}`)}
	if err := low.Verify(context.Background(), "tok", ""); !errors.Is(err, ErrFailed) {
		t.Fatalf("điểm thấp phải bị từ chối: %v", err)
	}
	wrongAction := &Verifier{Secret: "s3cret", Version: "v3", MinScore: 0.5, Endpoint: fakeGoogle(t, `{"success":true,"score":0.9,"action":"login"}`)}
	if err := wrongAction.Verify(context.Background(), "tok", ""); !errors.Is(err, ErrFailed) {
		t.Fatalf("sai action phải bị từ chối: %v", err)
	}
	good := &Verifier{Secret: "s3cret", Version: "v3", MinScore: 0.5, Endpoint: fakeGoogle(t, `{"success":true,"score":0.9,"action":"access"}`)}
	if err := good.Verify(context.Background(), "tok", ""); err != nil {
		t.Fatal(err)
	}
}
