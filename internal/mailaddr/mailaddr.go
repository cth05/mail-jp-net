// Package mailaddr chuẩn hóa và kiểm tra địa chỉ email, dùng chung cho SMTP,
// trang người dùng và API để mọi phía hiểu một địa chỉ theo cùng một cách.
package mailaddr

import (
	"slices"
	"strings"
)

// Parse chuyển địa chỉ về chữ thường và tách phần local / domain.
// Quy tắc: tối đa 254 ký tự, đúng một '@', local 1–64 ký tự trong [a-z0-9._+-],
// không bắt đầu/kết thúc bằng '.', không có ".."; domain gồm các nhãn hợp lệ.
func Parse(addr string) (full, local, domain string, ok bool) {
	addr = strings.ToLower(strings.TrimSpace(addr))
	addr = strings.TrimSuffix(strings.TrimPrefix(addr, "<"), ">")
	if len(addr) == 0 || len(addr) > 254 || strings.Count(addr, "@") != 1 {
		return "", "", "", false
	}
	i := strings.IndexByte(addr, '@')
	local, domain = addr[:i], strings.TrimSuffix(addr[i+1:], ".")
	if !ValidLocal(local) || !ValidHost(domain) {
		return "", "", "", false
	}
	return local + "@" + domain, local, domain, true
}

// ValidLocal kiểm tra phần trước '@' (đã chữ thường).
func ValidLocal(s string) bool {
	if len(s) == 0 || len(s) > 64 || s[0] == '.' || s[len(s)-1] == '.' || strings.Contains(s, "..") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '.', c == '_', c == '+', c == '-':
		default:
			return false
		}
	}
	return true
}

// ValidHost kiểm tra tên miền (đã chữ thường), yêu cầu ít nhất hai nhãn.
func ValidHost(s string) bool {
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if !validLabel(l) {
			return false
		}
	}
	return true
}

func validLabel(l string) bool {
	if len(l) == 0 || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for i := 0; i < len(l); i++ {
		c := l[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// Domains là danh sách domain nhận mail (đã chữ thường).
type Domains []string

// Allowed cho biết host có thuộc danh sách hay không.
func (d Domains) Allowed(host string) bool { return slices.Contains(d, host) }

// ParseAllowed phân tích địa chỉ và yêu cầu domain nằm trong danh sách.
// Chấp nhận cả phần local trần ("abc") nếu chỉ có một domain.
func (d Domains) ParseAllowed(s string) (addr string, ok bool, domainOK bool) {
	s = strings.TrimSpace(s)
	if s != "" && !strings.Contains(s, "@") && len(d) > 0 {
		s += "@" + d[0]
	}
	full, _, host, ok := Parse(s)
	if !ok {
		return "", false, false
	}
	if !d.Allowed(host) {
		return full, true, false
	}
	return full, true, true
}
