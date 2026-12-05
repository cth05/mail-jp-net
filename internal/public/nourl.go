package public

import (
	"bytes"
	"mime"
	"net/http"
	"net/mail"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"mailjp/internal/db"
	"mailjp/internal/mailparse"
	"mailjp/internal/nourl"
)

// Trang người dùng và API của nó không bao giờ trả URL nằm trong nội dung thư: tiêu đề,
// tên người gửi, đoạn trích, thân thư (chữ và HTML), tên tệp và tệp đính kèm dạng chữ đều
// được lọc trước khi gửi đi. URL bị xoá hẳn, không để lại dấu hay thông báo. Trang Admin và
// REST API Admin đọc thẳng từ cơ sở dữ liệu nên vẫn thấy thư nguyên vẹn.

func stripSummary(s *db.Summary) {
	s.Subject = nourl.Line(s.Subject)
	s.Snippet = nourl.Snippet(s.Snippet)
	s.From.Name = nourl.Line(s.From.Name)
}

func stripSummaries(list []db.Summary) {
	for i := range list {
		stripSummary(&list[i])
	}
}

func stripMessage(m *db.Message) {
	stripSummary(&m.Summary)
	m.To = nourl.Line(m.To)
	m.Text = nourl.Text(m.Text)
	if m.HTML != "" {
		m.HTML = nourl.HTML(m.HTML)
	}
	for i := range m.Attachments {
		a := &m.Attachments[i]
		a.Filename = publicFilename(a.Filename)
		a.ContentID = ""
	}
}

var reExt = regexp.MustCompile(`^\.[A-Za-z0-9]{1,8}$`)

// publicFilename xoá URL khỏi tên tệp, giữ phần mở rộng để tệp vẫn mở được.
func publicFilename(name string) string {
	clean := nourl.Line(name)
	if clean == name {
		return name
	}
	ext := path.Ext(name)
	if !reExt.MatchString(ext) {
		ext = ""
	}
	var cands []string
	if clean != "" && ext != "" && !strings.HasSuffix(strings.ToLower(clean), strings.ToLower(ext)) {
		cands = append(cands, clean+ext)
	}
	cands = append(cands, clean, "attachment"+ext)
	for _, c := range cands {
		if c != "" && nourl.Line(c) == c {
			return c
		}
	}
	return "attachment"
}

// Kiểu nội dung dạng chữ ngoài text/*.
var textTypes = map[string]bool{
	"application/json": true, "application/javascript": true, "application/x-javascript": true,
	"application/ecmascript": true, "application/rtf": true, "application/x-sh": true,
	"application/yaml": true, "application/x-yaml": true, "application/csv": true,
	"application/x-url": true, "application/internet-shortcut": true, "application/x-mswinurl": true,
	"application/sql": true, "application/x-sql": true, "application/toml": true,
	"application/x-httpd-php": true, "application/x-python": true, "application/x-perl": true,
}

var xmlTypes = map[string]bool{
	"application/xml": true, "text/xml": true, "image/svg+xml": true, "application/xhtml+xml": true,
}

var textExts = map[string]bool{
	".txt": true, ".text": true, ".csv": true, ".tsv": true, ".json": true, ".md": true, ".log": true,
	".ini": true, ".cfg": true, ".conf": true, ".yaml": true, ".yml": true, ".toml": true, ".rtf": true,
	".ics": true, ".vcs": true, ".vcf": true, ".url": true, ".webloc": true, ".desktop": true, ".js": true,
	".css": true, ".sh": true, ".bat": true, ".ps1": true, ".py": true, ".php": true, ".sql": true,
	".srt": true, ".vtt": true, ".tex": true, ".eml": true, ".mht": true, ".mhtml": true,
}

var xmlExts = map[string]bool{
	".xml": true, ".svg": true, ".xhtml": true, ".xsd": true, ".xsl": true, ".xslt": true,
	".rss": true, ".atom": true, ".kml": true, ".gpx": true, ".plist": true,
}

// stripAttachment xoá URL khỏi tệp đính kèm dạng chữ (HTML, XML/SVG, CSV, JSON, .ics,
// .url, thư chuyển tiếp .eml…) trước khi trang người dùng tải về. Tệp nhị phân (PDF,
// ảnh, Office, ZIP…) không thể sửa mà không làm hỏng nên giữ nguyên.
func stripAttachment(name, ct string, data []byte) (string, string, []byte) {
	name = publicFilename(name)
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		mt = strings.ToLower(strings.TrimSpace(ct))
	}
	ext := strings.ToLower(path.Ext(name))

	if mt == "message/rfc822" || mt == "message/global" || ext == ".eml" && !strings.HasPrefix(mt, "text/") {
		return name, "message/rfc822", forwardedMail(data)
	}

	s, decoded := decodeUTF16(data)
	if !decoded {
		s = string(data)
	}
	isHTML := mt == "text/html" || ext == ".html" || ext == ".htm"
	isXML := xmlTypes[mt] || strings.HasSuffix(mt, "+xml") || xmlExts[ext]
	isText := strings.HasPrefix(mt, "text/") || textTypes[mt] || strings.HasSuffix(mt, "+json") || textExts[ext]
	if !isHTML && !isXML && !isText {
		// Không khai báo kiểu (application/octet-stream…) nhưng thực chất là chữ.
		if mt != "" && mt != "application/octet-stream" && mt != "binary/octet-stream" && mt != "application/unknown" {
			return name, ct, data
		}
		if !decoded && bytes.IndexByte(data, 0) >= 0 {
			return name, ct, data
		}
		sniff := http.DetectContentType([]byte(s))
		if !strings.HasPrefix(sniff, "text/") {
			return name, ct, data
		}
		isHTML = strings.HasPrefix(sniff, "text/html")
		isXML = strings.HasPrefix(sniff, "text/xml")
		isText = true
	}

	var out string
	switch {
	case isHTML:
		out = nourl.HTML(s)
	case isXML:
		out = nourl.XML(s)
	default:
		out = nourl.Raw(s)
	}
	if !decoded && out == s {
		return name, ct, data
	}
	if utf8.ValidString(out) && mt != "" {
		ct = mt + "; charset=utf-8"
	}
	return name, ct, []byte(out)
}

// decodeUTF16 đổi tệp chữ UTF-16 (có BOM) sang UTF-8 để lọc được URL.
func decodeUTF16(b []byte) (string, bool) {
	if len(b) < 2 || len(b)%2 != 0 {
		return "", false
	}
	var be bool
	switch {
	case b[0] == 0xFE && b[1] == 0xFF:
		be = true
	case b[0] == 0xFF && b[1] == 0xFE:
	default:
		return "", false
	}
	u := make([]uint16, 0, len(b)/2-1)
	for i := 2; i+1 < len(b); i += 2 {
		if be {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		} else {
			u = append(u, uint16(b[i+1])<<8|uint16(b[i]))
		}
	}
	return string(utf16.Decode(u)), true
}

// forwardedMail dựng lại thư chuyển tiếp (.eml đính kèm) thành một thư chữ thuần đã lọc
// URL: người gửi, người nhận, tiêu đề, ngày và thân thư. Tệp đính kèm bên trong bị bỏ.
func forwardedMail(raw []byte) []byte {
	p := mailparse.Parse(raw, "")
	var b strings.Builder
	header := func(k, v string) {
		if v != "" {
			b.WriteString(k + ": " + v + "\r\n")
		}
	}
	if p.FromAddr != "" {
		header("From", (&mail.Address{Name: nourl.Line(p.FromName), Address: p.FromAddr}).String())
	} else {
		header("From", mime.QEncoding.Encode("utf-8", nourl.Line(p.FromName)))
	}
	if list, err := mail.ParseAddressList(p.To); err == nil {
		to := make([]string, len(list))
		for i, a := range list {
			a.Name = nourl.Line(a.Name)
			to[i] = a.String()
		}
		header("To", strings.Join(to, ", "))
	} else {
		header("To", mime.QEncoding.Encode("utf-8", nourl.Line(p.To)))
	}
	header("Subject", mime.QEncoding.Encode("utf-8", nourl.Line(p.Subject)))
	if d, err := mail.ParseDate(headerValue(raw, "Date")); err == nil {
		header("Date", d.Format(time.RFC1123Z))
	}
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n")
	b.WriteString(strings.ReplaceAll(nourl.Text(p.Text), "\n", "\r\n"))
	b.WriteString("\r\n")
	return []byte(b.String())
}

// headerValue lấy giá trị một trường đầu thư (chỉ phần đầu, không gộp dòng tiếp nối).
func headerValue(raw []byte, key string) string {
	end := bytes.Index(raw, []byte("\r\n\r\n"))
	if end < 0 {
		end = bytes.Index(raw, []byte("\n\n"))
	}
	if end < 0 {
		end = len(raw)
	}
	prefix := strings.ToLower(key) + ":"
	for _, line := range strings.Split(string(raw[:end]), "\n") {
		if strings.HasPrefix(strings.ToLower(line), prefix) {
			return strings.TrimSpace(line[len(prefix):])
		}
	}
	return ""
}
