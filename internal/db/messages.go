package db

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// ErrNotFound: không có mail (hoặc mail không thuộc hộp thư yêu cầu).
var ErrNotFound = errors.New("db: không tìm thấy")

// Address là một địa chỉ email kèm tên hiển thị.
type Address struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// Attachment mô tả một tệp đính kèm. Nội dung không lưu riêng mà lấy lại từ
// mail gốc (message_raw) theo Index khi cần tải.
type Attachment struct {
	Index       int    `json:"index"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	Inline      bool   `json:"inline"`
	ContentID   string `json:"contentId,omitempty"`
}

// Summary là thông tin hiển thị trong danh sách thư.
type Summary struct {
	ID              int64   `json:"id"`
	Mailbox         string  `json:"mailbox"`
	From            Address `json:"from"`
	Subject         string  `json:"subject"`
	Snippet         string  `json:"snippet"`
	Size            int64   `json:"size"`
	AttachmentCount int     `json:"attachmentCount"`
	Seen            bool    `json:"seen"`
	ReceivedAt      int64   `json:"receivedAt"`
}

// Message là thư đầy đủ.
type Message struct {
	Summary
	To          string       `json:"to"`
	Text        string       `json:"text"`
	HTML        string       `json:"html"`
	Attachments []Attachment `json:"attachments"`
	RemoteIP    string       `json:"remoteIp,omitempty"`
}

// NewMessage là dữ liệu một thư vừa nhận qua SMTP.
type NewMessage struct {
	FromName, FromAddr string
	To, Subject        string
	Snippet            string
	Text, HTML         string
	Attachments        []Attachment
	Size               int64
	RemoteIP           string
	ReceivedAt         time.Time
	Raw                []byte // mail gốc RFC 5322 (chưa nén)
}

const summaryCols = `id, mailbox, from_name, from_addr, subject, snippet, size, attach_count, seen, received_at`

func scanSummary(sc interface{ Scan(...any) error }, s *Summary) error {
	return sc.Scan(&s.ID, &s.Mailbox, &s.From.Name, &s.From.Address, &s.Subject, &s.Snippet,
		&s.Size, &s.AttachmentCount, &s.Seen, &s.ReceivedAt)
}

func gz(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	w, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if _, err := w.Write(b); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// InsertMessages ghi một thư cho từng hộp thư nhận (một transaction), cộng
// thống kê ngày/giờ và cắt bớt thư cũ nếu hộp thư vượt maxPer. Trả ID theo thứ
// tự mailboxes.
func (d *DB) InsertMessages(ctx context.Context, m NewMessage, mailboxes []string, day, hour string, maxPer int) ([]int64, error) {
	raw, err := gz(m.Raw)
	if err != nil {
		return nil, err
	}
	atts := m.Attachments
	if atts == nil {
		atts = []Attachment{}
	}
	attJSON, _ := json.Marshal(atts)
	count := 0
	for _, a := range atts {
		if !a.Inline {
			count++
		}
	}

	tx, err := d.w.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	ids := make([]int64, 0, len(mailboxes))
	for _, mb := range mailboxes {
		res, err := tx.ExecContext(ctx, `INSERT INTO messages
			(mailbox, from_name, from_addr, to_addr, subject, snippet, body_text, body_html, attachments, attach_count, size, remote_ip, received_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			mb, m.FromName, m.FromAddr, m.To, m.Subject, m.Snippet, m.Text, m.HTML, string(attJSON), count,
			m.Size, m.RemoteIP, m.ReceivedAt.Unix())
		if err != nil {
			return nil, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO message_raw (message_id, data) VALUES (?, ?)`, id, raw); err != nil {
			return nil, err
		}
		if maxPer > 0 {
			// Giữ maxPer thư mới nhất của hộp thư.
			if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE mailbox = ? AND id <= (
				SELECT id FROM messages WHERE mailbox = ? ORDER BY id DESC LIMIT 1 OFFSET ?)`, mb, mb, maxPer); err != nil {
				return nil, err
			}
		}
		ids = append(ids, id)
	}
	n := int64(len(mailboxes))
	perDomain := map[string]int64{}
	for _, mb := range mailboxes {
		perDomain[MailboxDomain(mb)]++
	}
	for dom, k := range perDomain {
		if _, err := tx.ExecContext(ctx, `INSERT INTO stats_domain_daily (day, domain, received, bytes) VALUES (?, ?, ?, ?)
			ON CONFLICT(day, domain) DO UPDATE SET received = received + excluded.received, bytes = bytes + excluded.bytes`,
			day, dom, k, m.Size*k); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO stats_daily (day, received, bytes) VALUES (?, ?, ?)
		ON CONFLICT(day) DO UPDATE SET received = received + excluded.received, bytes = bytes + excluded.bytes`,
		day, n, m.Size*n); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO stats_hourly (hour, received) VALUES (?, ?)
		ON CONFLICT(hour) DO UPDATE SET received = received + excluded.received`, hour, n); err != nil {
		return nil, err
	}
	return ids, tx.Commit()
}

// ListMailbox trả tối đa limit thư mới nhất của hộp thư có id > since (mới → cũ).
func (d *DB) ListMailbox(ctx context.Context, mailbox string, since int64, limit int) ([]Summary, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT `+summaryCols+` FROM messages
		WHERE mailbox = ? AND id > ? ORDER BY id DESC LIMIT ?`, mailbox, since, limit)
	if err != nil {
		return nil, err
	}
	return collectSummaries(rows)
}

func collectSummaries(rows *sql.Rows) ([]Summary, error) {
	defer rows.Close()
	out := []Summary{}
	for rows.Next() {
		var s Summary
		if err := scanSummary(rows, &s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetMessage đọc thư đầy đủ. mailbox khác rỗng thì thư phải thuộc hộp thư đó.
func (d *DB) GetMessage(ctx context.Context, id int64, mailbox string) (*Message, error) {
	q := `SELECT ` + summaryCols + `, to_addr, body_text, body_html, attachments, remote_ip FROM messages WHERE id = ?`
	args := []any{id}
	if mailbox != "" {
		q += ` AND mailbox = ?`
		args = append(args, mailbox)
	}
	row := d.r.QueryRowContext(ctx, q, args...)
	var m Message
	var atts string
	err := row.Scan(&m.ID, &m.Mailbox, &m.From.Name, &m.From.Address, &m.Subject, &m.Snippet,
		&m.Size, &m.AttachmentCount, &m.Seen, &m.ReceivedAt, &m.To, &m.Text, &m.HTML, &atts, &m.RemoteIP)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(atts), &m.Attachments); err != nil || m.Attachments == nil {
		m.Attachments = []Attachment{}
	}
	return &m, nil
}

// Raw trả mail gốc (đã giải nén).
func (d *DB) Raw(ctx context.Context, id int64) ([]byte, error) {
	var data []byte
	err := d.r.QueryRowContext(ctx, `SELECT data FROM message_raw WHERE message_id = ?`, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zr)
}

// MarkSeen đánh dấu đã đọc.
func (d *DB) MarkSeen(ctx context.Context, id int64) error {
	_, err := d.w.ExecContext(ctx, `UPDATE messages SET seen = 1 WHERE id = ? AND seen = 0`, id)
	return err
}

// DeleteMessage xóa một thư. mailbox khác rỗng thì thư phải thuộc hộp thư đó.
func (d *DB) DeleteMessage(ctx context.Context, id int64, mailbox string) (bool, error) {
	q, args := `DELETE FROM messages WHERE id = ?`, []any{id}
	if mailbox != "" {
		q += ` AND mailbox = ?`
		args = append(args, mailbox)
	}
	res, err := d.w.ExecContext(ctx, q, args...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// DeleteMailbox xóa mọi thư của một hộp thư, trả số thư đã xóa.
func (d *DB) DeleteMailbox(ctx context.Context, mailbox string) (int64, error) {
	res, err := d.w.ExecContext(ctx, `DELETE FROM messages WHERE mailbox = ?`, mailbox)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteOlderThan xóa thư nhận trước thời điểm before, theo từng lô để không
// giữ khóa ghi quá lâu. Trả tổng số thư đã xóa.
func (d *DB) DeleteOlderThan(ctx context.Context, before time.Time) (int64, error) {
	var total int64
	for {
		res, err := d.w.ExecContext(ctx, `DELETE FROM messages WHERE id IN (
			SELECT id FROM messages WHERE received_at < ? LIMIT 1000)`, before.Unix())
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
		if n < 1000 {
			break
		}
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		case <-time.After(20 * time.Millisecond): // nhường chỗ cho SMTP ghi
		}
	}
	return total, nil
}

// Vacuum trả lại tối đa maxPages trang trống cho hệ điều hành.
func (d *DB) Vacuum(ctx context.Context, maxPages int) error {
	_, err := d.w.ExecContext(ctx, fmt.Sprintf(`PRAGMA incremental_vacuum(%d)`, maxPages))
	return err
}

// Filter là điều kiện tìm thư trong trang quản trị.
type Filter struct {
	Mailbox string // khớp chính xác
	Domain  string // domain nhận, ví dụ "mail-jp.net" (khớp chính xác phần sau @)
	Query   string // tìm trong địa chỉ nhận, người gửi, tiêu đề
	From    int64  // received_at >= From (unix giây, 0 = bỏ qua)
	To      int64  // received_at < To (0 = bỏ qua)
	Offset  int
	Limit   int
}

var likeReplacer = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func likeEscape(s string) string { return "%" + likeReplacer.Replace(s) + "%" }

// domainPattern là mẫu LIKE khớp mọi hộp thư thuộc domain (…@domain).
func domainPattern(domain string) string {
	return "%@" + likeReplacer.Replace(strings.ToLower(strings.TrimSpace(domain)))
}

// MailboxDomain trả phần domain của địa chỉ hộp thư (sau dấu @ cuối cùng).
func MailboxDomain(mailbox string) string {
	if i := strings.LastIndexByte(mailbox, '@'); i >= 0 {
		return mailbox[i+1:]
	}
	return ""
}

func (f Filter) where() (string, []any) {
	var conds []string
	var args []any
	if f.Mailbox != "" {
		conds = append(conds, "mailbox = ?")
		args = append(args, f.Mailbox)
	}
	if f.Domain != "" {
		conds = append(conds, `mailbox LIKE ? ESCAPE '\'`)
		args = append(args, domainPattern(f.Domain))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		l := likeEscape(strings.ToLower(q))
		conds = append(conds, `(mailbox LIKE ? ESCAPE '\' OR lower(from_addr) LIKE ? ESCAPE '\' OR lower(from_name) LIKE ? ESCAPE '\' OR lower(subject) LIKE ? ESCAPE '\')`)
		args = append(args, l, l, l, l)
	}
	if f.From > 0 {
		conds = append(conds, "received_at >= ?")
		args = append(args, f.From)
	}
	if f.To > 0 {
		conds = append(conds, "received_at < ?")
		args = append(args, f.To)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// SearchMessages trả một trang thư (mới → cũ) và tổng số thư khớp điều kiện.
func (d *DB) SearchMessages(ctx context.Context, f Filter) ([]Summary, int64, error) {
	where, args := f.where()
	var total int64
	if err := d.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	rows, err := d.r.QueryContext(ctx, `SELECT `+summaryCols+` FROM messages`+where+` ORDER BY id DESC LIMIT ? OFFSET ?`,
		append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	list, err := collectSummaries(rows)
	return list, total, err
}

// MailboxInfo là thông tin tổng hợp của một hộp thư.
type MailboxInfo struct {
	Address       string `json:"address"`
	Count         int64  `json:"count"`
	Unread        int64  `json:"unread"`
	Size          int64  `json:"size"`
	FirstReceived int64  `json:"firstReceived"`
	LastReceived  int64  `json:"lastReceived"`
}

// ListMailboxes trả một trang hộp thư đang có thư (hộp thư nhận gần nhất trước).
// q lọc theo chuỗi con của địa chỉ, domain lọc theo domain nhận; rỗng = bỏ qua.
func (d *DB) ListMailboxes(ctx context.Context, q, domain string, offset, limit int) ([]MailboxInfo, int64, error) {
	var conds []string
	var args []any
	if q = strings.TrimSpace(strings.ToLower(q)); q != "" {
		conds = append(conds, `mailbox LIKE ? ESCAPE '\'`)
		args = append(args, likeEscape(q))
	}
	if domain = strings.TrimSpace(domain); domain != "" {
		conds = append(conds, `mailbox LIKE ? ESCAPE '\'`)
		args = append(args, domainPattern(domain))
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	var total int64
	if err := d.r.QueryRowContext(ctx, `SELECT COUNT(DISTINCT mailbox) FROM messages`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.r.QueryContext(ctx, `SELECT mailbox, COUNT(*), SUM(seen = 0), SUM(size), MIN(received_at), MAX(received_at)
		FROM messages`+where+` GROUP BY mailbox ORDER BY MAX(id) DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []MailboxInfo{}
	for rows.Next() {
		var m MailboxInfo
		if err := rows.Scan(&m.Address, &m.Count, &m.Unread, &m.Size, &m.FirstReceived, &m.LastReceived); err != nil {
			return nil, 0, err
		}
		out = append(out, m)
	}
	return out, total, rows.Err()
}

// Overview là số liệu tổng quan của kho thư hiện tại.
type Overview struct {
	Messages  int64 `json:"messages"`
	Mailboxes int64 `json:"mailboxes"`
	Unread    int64 `json:"unread"`
	Bytes     int64 `json:"bytes"`
	Oldest    int64 `json:"oldest"`
}

// GetOverview đếm thư, hộp thư, thư chưa đọc đang lưu.
func (d *DB) GetOverview(ctx context.Context) (Overview, error) {
	var o Overview
	err := d.r.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(DISTINCT mailbox), COALESCE(SUM(seen = 0), 0),
		COALESCE(SUM(size), 0), COALESCE(MIN(received_at), 0) FROM messages`).
		Scan(&o.Messages, &o.Mailboxes, &o.Unread, &o.Bytes, &o.Oldest)
	return o, err
}

// Count là một cặp khóa / số lượng.
type Count struct {
	Key string `json:"key"`
	N   int64  `json:"n"`
}

func (d *DB) topBy(ctx context.Context, expr string, from, to int64, limit int) ([]Count, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT `+expr+` AS k, COUNT(*) AS n FROM messages
		WHERE received_at >= ? AND received_at < ? GROUP BY k ORDER BY n DESC, k LIMIT ?`, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Count{}
	for rows.Next() {
		var c Count
		if err := rows.Scan(&c.Key, &c.N); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// TopMailboxes trả các hộp thư nhận nhiều thư nhất trong khoảng [from, to).
func (d *DB) TopMailboxes(ctx context.Context, from, to int64, limit int) ([]Count, error) {
	return d.topBy(ctx, "mailbox", from, to, limit)
}

// TopSenders trả các domain gửi nhiều thư nhất trong khoảng [from, to).
func (d *DB) TopSenders(ctx context.Context, from, to int64, limit int) ([]Count, error) {
	return d.topBy(ctx, `CASE WHEN instr(from_addr, '@') > 0 THEN lower(substr(from_addr, instr(from_addr, '@') + 1)) ELSE '(không rõ)' END`, from, to, limit)
}

// CountRange đếm thư đang lưu nhận trong khoảng [from, to).
func (d *DB) CountRange(ctx context.Context, from, to int64) (int64, error) {
	var n int64
	err := d.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE received_at >= ? AND received_at < ?`, from, to).Scan(&n)
	return n, err
}

// ListMailboxFull giống ListMailbox nhưng trả thư đầy đủ (text, HTML, tệp đính kèm).
func (d *DB) ListMailboxFull(ctx context.Context, mailbox string, since int64, limit int) ([]Message, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT `+summaryCols+`, to_addr, body_text, body_html, attachments, remote_ip
		FROM messages WHERE mailbox = ? AND id > ? ORDER BY id DESC LIMIT ?`, mailbox, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		var atts string
		if err := rows.Scan(&m.ID, &m.Mailbox, &m.From.Name, &m.From.Address, &m.Subject, &m.Snippet,
			&m.Size, &m.AttachmentCount, &m.Seen, &m.ReceivedAt, &m.To, &m.Text, &m.HTML, &atts, &m.RemoteIP); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(atts), &m.Attachments); err != nil || m.Attachments == nil {
			m.Attachments = []Attachment{}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
