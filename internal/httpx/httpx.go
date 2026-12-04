// Package httpx gồm tiện ích HTTP dùng chung cho trang người dùng, trang quản
// trị và REST API: ghi JSON, lấy IP thật của client, hash phiên bản tệp tĩnh,
// trả tệp đính kèm an toàn.
package httpx

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// SetJSONHeaders đặt header cho response JSON (không cache).
func SetJSONHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
}

// WriteJSON ghi v dạng JSON với mã HTTP code.
func WriteJSON(w http.ResponseWriter, code int, v any) {
	SetJSONHeaders(w)
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

// Error ghi {"status":"error","error":code,...extra}.
func Error(w http.ResponseWriter, status int, code string, extra ...any) {
	m := map[string]any{"status": "error", "error": code}
	for i := 0; i+1 < len(extra); i += 2 {
		if k, ok := extra[i].(string); ok {
			m[k] = extra[i+1]
		}
	}
	WriteJSON(w, status, m)
}

// IPResolver lấy IP thật của client. App chỉ nhận request từ Caddy (cổng 8080
// không publish ra ngoài) nên tin header do Caddy đặt.
type IPResolver struct {
	Header string // "X-Forwarded-For" (mặc định), "X-Real-IP", "CF-Connecting-IP"…
}

// IP trả IP của client dạng chuỗi.
func (r IPResolver) IP(req *http.Request) string {
	h := r.Header
	if h == "" {
		h = "X-Forwarded-For"
	}
	if v := req.Header.Get(h); v != "" {
		if strings.EqualFold(h, "X-Forwarded-For") {
			// Caddy ghi đè X-Forwarded-For bằng IP nó thấy; lấy phần tử cuối cho chắc.
			parts := strings.Split(v, ",")
			v = parts[len(parts)-1]
		}
		if a, err := netip.ParseAddr(strings.TrimSpace(v)); err == nil {
			return a.Unmap().String()
		}
	}
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		return req.RemoteAddr
	}
	return host
}

// AssetVersion là hash nội dung các tệp tĩnh, gắn vào URL (?v=) để trình duyệt
// tải bản mới sau mỗi lần deploy dù tệp được cache lâu.
func AssetVersion(fsys fs.FS) string {
	h := sha256.New()
	fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := fs.ReadFile(fsys, path)
			h.Write([]byte(path))
			h.Write(b)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:10]
}

// CacheStatic cho trình duyệt cache tệp tĩnh 7 ngày (URL đã có ?v=hash).
func CacheStatic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=604800")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// ServeDownload trả nội dung dạng tệp tải về. Header CSP sandbox + nosniff
// đảm bảo dù tệp là HTML/SVG thì trình duyệt cũng không chạy script.
func ServeDownload(w http.ResponseWriter, filename, contentType string, data []byte) {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Write(data)
}
