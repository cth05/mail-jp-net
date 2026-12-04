// Package mailparse giải mã mail MIME (charset, base64, quoted-printable,
// RFC 2047) bằng enmime, lấy phần text/HTML/tệp đính kèm, và chuẩn bị HTML để
// hiển thị an toàn trong iframe sandbox.
package mailparse

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jhillyerd/enmime"

	"mailjp/internal/db"
)

// Giới hạn mặc định cho phần nội dung lưu trong DB.
const (
	MaxText    = 1 << 20 // 1 MB
	MaxHTML    = 3 << 20 // 3 MB
	SnippetLen = 180     // ký tự
)

// Parsed là phần mail cần lưu.
type Parsed struct {
	FromName, FromAddr string
	To                 string
	Subject            string
	Text, HTML         string
	Snippet            string
	Attachments        []db.Attachment
}

var parser = enmime.NewParser()

// parts trả danh sách phần không phải thân thư theo thứ tự cố định; chỉ số
// trong danh sách này là Attachment.Index.
func parts(env *enmime.Envelope) []*enmime.Part {
	out := make([]*enmime.Part, 0, len(env.Attachments)+len(env.Inlines)+len(env.OtherParts))
	out = append(out, env.Attachments...)
	out = append(out, env.Inlines...)
	out = append(out, env.OtherParts...)
	return out
}

func cleanCID(s string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(s), "<"), ">"))
}

// Parse giải mã mail. Parse lỗi thì vẫn trả nội dung thô để không mất thư.
func Parse(raw []byte, envelopeFrom string) Parsed {
	env, err := parser.ReadEnvelope(bytes.NewReader(raw))
	if err != nil || env == nil {
		text := truncateUTF8(normalizeText(string(raw)), MaxText)
		return Parsed{FromAddr: envelopeFrom, Text: text, Snippet: snippet(text)}
	}
	p := Parsed{
		Subject: oneLine(env.GetHeader("Subject")),
		To:      oneLine(env.GetHeader("To")),
	}
	if list, err := env.AddressList("From"); err == nil && len(list) > 0 {
		p.FromName, p.FromAddr = oneLine(list[0].Name), strings.ToLower(list[0].Address)
	} else if f := oneLine(env.GetHeader("From")); f != "" {
		p.FromName = f
	}
	if p.FromAddr == "" {
		p.FromAddr = strings.ToLower(envelopeFrom)
	}

	p.HTML = env.HTML
	if len(p.HTML) > MaxHTML {
		p.HTML = "" // quá lớn: chỉ giữ bản text
	}
	text := env.Text
	if strings.TrimSpace(text) == "" && env.HTML != "" {
		text = stripTags(env.HTML) // enmime đã thử chuyển HTML → text; phòng khi thất bại
	}
	p.Text = truncateUTF8(normalizeText(text), MaxText)
	p.Snippet = snippet(p.Text)

	lowerHTML := strings.ToLower(p.HTML)
	for i, part := range parts(env) {
		a := db.Attachment{
			Index:       i,
			Filename:    part.FileName,
			ContentType: part.ContentType,
			Size:        int64(len(part.Content)),
			ContentID:   cleanCID(part.ContentID),
		}
		if a.ContentType == "" {
			a.ContentType = "application/octet-stream"
		}
		// Ảnh nhúng (được HTML tham chiếu bằng cid:) không hiện trong danh sách tệp.
		a.Inline = a.ContentID != "" && strings.Contains(lowerHTML, "cid:"+a.ContentID)
		if a.Filename == "" {
			a.Filename = fmt.Sprintf("part-%d%s", i+1, extFor(a.ContentType))
		}
		p.Attachments = append(p.Attachments, a)
	}
	return p
}

func extFor(ct string) string {
	if exts, _ := mime.ExtensionsByType(ct); len(exts) > 0 {
		return exts[0]
	}
	return ".bin"
}

// ErrNoPart: không có phần đính kèm với chỉ số yêu cầu.
var ErrNoPart = errors.New("mailparse: không có tệp đính kèm này")

// Part lấy nội dung tệp đính kèm thứ index từ mail gốc.
func Part(raw []byte, index int) (filename, contentType string, data []byte, err error) {
	env, err := parser.ReadEnvelope(bytes.NewReader(raw))
	if err != nil {
		return "", "", nil, err
	}
	ps := parts(env)
	if index < 0 || index >= len(ps) {
		return "", "", nil, ErrNoPart
	}
	p := ps[index]
	ct := p.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	name := p.FileName
	if name == "" {
		name = fmt.Sprintf("part-%d%s", index+1, extFor(ct))
	}
	return name, ct, p.Content, nil
}

var (
	reCID     = regexp.MustCompile(`(?i)cid:([^"'\s>)]+)`)
	reAnchor  = regexp.MustCompile(`(?i)<a(\s)`)
	reTags    = regexp.MustCompile(`(?s)<(script|style)[^>]*>.*?</(script|style)>|<[^>]+>`)
	reBlanks  = regexp.MustCompile(`\n{3,}`)
	reSpaces  = regexp.MustCompile(`\s+`)
	maxInline = 2 << 20 // mỗi ảnh nhúng tối đa 2 MB
	maxTotal  = 8 << 20 // tổng ảnh nhúng tối đa 8 MB
)

// htmlPrefix đặt trước HTML của thư: mở liên kết ở tab mới, không gửi
// Referer, ảnh không tràn khung. iframe hiển thị thư luôn có sandbox không
// allow-scripts nên script trong thư không bao giờ chạy.
const htmlPrefix = `<!doctype html><meta charset="utf-8"><base target="_blank"><meta name="referrer" content="no-referrer">` +
	`<style>html{background:#fff}body{margin:0;padding:18px 20px;font:14px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"Helvetica Neue",Arial,"Noto Sans JP",sans-serif;color:#1f2937;overflow-wrap:anywhere}img{max-width:100%;height:auto}pre{white-space:pre-wrap}</style>`

// PrepareHTML thay ảnh nhúng cid: bằng data URI (lấy từ mail gốc raw, có thể
// nil), thêm rel="noopener noreferrer" cho liên kết và phần đầu mặc định.
func PrepareHTML(html string, raw []byte) string {
	if strings.TrimSpace(html) == "" {
		return ""
	}
	if raw != nil && strings.Contains(strings.ToLower(html), "cid:") {
		if env, err := parser.ReadEnvelope(bytes.NewReader(raw)); err == nil {
			uris := map[string]string{}
			total := 0
			for _, p := range parts(env) {
				cid := cleanCID(p.ContentID)
				if cid == "" || len(p.Content) > maxInline || total+len(p.Content) > maxTotal {
					continue
				}
				ct := p.ContentType
				if !strings.HasPrefix(ct, "image/") {
					continue
				}
				total += len(p.Content)
				uris[cid] = "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(p.Content)
			}
			html = reCID.ReplaceAllStringFunc(html, func(m string) string {
				if u, ok := uris[cleanCID(m[4:])]; ok {
					return u
				}
				return m
			})
		}
	}
	html = reAnchor.ReplaceAllString(html, `<a rel="noopener noreferrer"$1`)
	return htmlPrefix + html
}

func stripTags(s string) string { return reTags.ReplaceAllString(s, " ") }

func oneLine(s string) string { return strings.TrimSpace(reSpaces.ReplaceAllString(s, " ")) }

// normalizeText đổi CRLF thành LF, bỏ khoảng trắng cuối dòng và dòng trống thừa.
func normalizeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, " ", " ")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRightFunc(l, unicode.IsSpace)
	}
	s = strings.Join(lines, "\n")
	s = reBlanks.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

func snippet(text string) string {
	s := oneLine(text)
	if utf8.RuneCountInString(s) <= SnippetLen {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:SnippetLen])) + "…"
}

// truncateUTF8 cắt chuỗi tối đa n byte mà không làm vỡ ký tự UTF-8.
func truncateUTF8(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return strings.ToValidUTF8(s, "")
	}
	s = s[:n]
	for i := 0; i < utf8.UTFMax-1 && len(s) > 0; i++ {
		if r, size := utf8.DecodeLastRuneInString(s); r != utf8.RuneError || size != 1 {
			break
		}
		s = s[:len(s)-1]
	}
	return strings.ToValidUTF8(s, "")
}
