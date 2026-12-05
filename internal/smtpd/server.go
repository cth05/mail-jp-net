// Package smtpd là SMTP server chỉ nhận mail cho các domain đã cấu hình
// (catch-all: mọi địa chỉ @flashmail.pro, @mail-jp.net… đều nhận được thư), không chuyển tiếp,
// không AUTH. Thư được parse và ghi xuống SQLite trước khi trả 250.
package smtpd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/emersion/go-smtp"
	"golang.org/x/net/netutil"

	"mailjp/internal/db"
	"mailjp/internal/hub"
	"mailjp/internal/mailaddr"
	"mailjp/internal/mailparse"
	"mailjp/internal/stats"
)

// Config cấu hình SMTP server.
type Config struct {
	Addr            string
	Hostname        string
	MaxMessageBytes int64
	MaxConn         int
	MaxRecipients   int
	MaxPerMailbox   int
	Timeout         time.Duration
}

// Server bọc go-smtp.
type Server struct {
	cfg      Config
	srv      *smtp.Server
	db       *db.DB
	hub      *hub.Hub
	domains  mailaddr.Domains
	counters *stats.Counters
	loc      *time.Location
	log      *slog.Logger

	full     atomic.Bool  // DB vượt MAX_DB_MB: trả 452 cho tới khi dọn bớt
	active   atomic.Int64 // phiên SMTP đang mở
	sessions atomic.Int64 // tổng số phiên từ lúc khởi động
	received atomic.Int64 // tổng số thư đã lưu từ lúc khởi động
}

// New tạo server (chưa nghe cổng).
func New(cfg Config, d *db.DB, h *hub.Hub, domains mailaddr.Domains, c *stats.Counters, loc *time.Location, log *slog.Logger) *Server {
	if cfg.Timeout == 0 {
		cfg.Timeout = 60 * time.Second
	}
	if cfg.MaxRecipients == 0 {
		cfg.MaxRecipients = 20
	}
	s := &Server{cfg: cfg, db: d, hub: h, domains: domains, counters: c, loc: loc, log: log}
	srv := smtp.NewServer(s)
	srv.Addr = cfg.Addr
	srv.Domain = cfg.Hostname
	srv.ReadTimeout = cfg.Timeout
	srv.WriteTimeout = cfg.Timeout
	srv.MaxMessageBytes = cfg.MaxMessageBytes
	srv.MaxRecipients = cfg.MaxRecipients
	srv.MaxLineLength = 16 << 10 // nới rộng: một số bên gửi có dòng dài hơn 1000 ký tự
	srv.EnableSMTPUTF8 = true
	srv.ErrorLog = slogAdapter{log}
	s.srv = srv
	return s
}

// SetFull bật/tắt trạng thái "kho đầy" (trả 452 tạm thời cho bên gửi).
func (s *Server) SetFull(full bool) {
	if s.full.Swap(full) != full {
		if full {
			s.log.Warn("dung lượng DB vượt MAX_DB_MB, tạm từ chối nhận thư (452)")
		} else {
			s.log.Info("dung lượng DB đã giảm, nhận thư trở lại")
		}
	}
}

// ActiveSessions trả số phiên SMTP đang mở.
func (s *Server) ActiveSessions() int64 { return s.active.Load() }

// TotalSessions trả tổng số phiên SMTP từ lúc khởi động.
func (s *Server) TotalSessions() int64 { return s.sessions.Load() }

// Serve nghe trên listener cho trước (giới hạn số kết nối đồng thời).
func (s *Server) Serve(l net.Listener) error {
	if s.cfg.MaxConn > 0 {
		l = netutil.LimitListener(l, s.cfg.MaxConn)
	}
	err := s.srv.Serve(l)
	if errors.Is(err, smtp.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown ngừng nhận kết nối mới và chờ các phiên đang chạy (tới khi ctx hết hạn).
func (s *Server) Shutdown(ctx context.Context) error { return s.srv.Shutdown(ctx) }

// NewSession thỏa smtp.Backend.
func (s *Server) NewSession(c *smtp.Conn) (smtp.Session, error) {
	ip := ""
	if a, ok := c.Conn().RemoteAddr().(*net.TCPAddr); ok {
		ip = a.IP.String()
	}
	s.active.Add(1)
	s.sessions.Add(1)
	return &session{srv: s, ip: ip}, nil
}

type session struct {
	srv  *Server
	ip   string
	from string
	rcpt []string
}

var (
	errNotServed = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "mailbox domain not served here"}
	errBadRcpt   = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 3}, Message: "bad recipient address"}
	errNoRcpt    = &smtp.SMTPError{Code: 554, EnhancedCode: smtp.EnhancedCode{5, 5, 1}, Message: "no valid recipients"}
	errFull      = &smtp.SMTPError{Code: 452, EnhancedCode: smtp.EnhancedCode{4, 3, 1}, Message: "temporarily out of storage, try again later"}
	errTemp      = &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 3, 0}, Message: "temporary local error, try again later"}
)

func (s *session) Mail(from string, _ *smtp.MailOptions) error {
	s.from = from
	return nil
}

func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	addr, _, host, ok := mailaddr.Parse(to)
	if !ok {
		s.srv.counters.Rejected()
		return errBadRcpt
	}
	if !s.srv.domains.Allowed(host) {
		s.srv.counters.Rejected()
		s.srv.log.Info("smtp rcpt rejected", "ip", s.ip, "domain", host)
		return errNotServed
	}
	if s.srv.full.Load() {
		return errFull
	}
	if !slices.Contains(s.rcpt, addr) {
		s.rcpt = append(s.rcpt, addr)
	}
	return nil
}

func (s *session) Data(r io.Reader) error {
	start := time.Now()
	if len(s.rcpt) == 0 {
		_, _ = io.Copy(io.Discard, r)
		return errNoRcpt
	}
	// go-smtp tự trả 552 khi vượt MaxMessageBytes; LimitReader là chốt an toàn thứ hai.
	raw, err := io.ReadAll(io.LimitReader(r, s.srv.cfg.MaxMessageBytes+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > s.srv.cfg.MaxMessageBytes {
		return smtp.ErrDataTooLarge
	}

	p := mailparse.Parse(raw, s.from)
	now := time.Now().In(s.srv.loc)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err = s.srv.db.InsertMessages(ctx, db.NewMessage{
		FromName: p.FromName, FromAddr: p.FromAddr, To: p.To, Subject: p.Subject, Snippet: p.Snippet,
		Text: p.Text, HTML: p.HTML, Attachments: p.Attachments, Size: int64(len(raw)),
		RemoteIP: s.ip, ReceivedAt: now, Raw: raw,
	}, s.rcpt, now.Format(stats.DayFormat), now.Format(stats.HourFormat), s.srv.cfg.MaxPerMailbox)
	if err != nil {
		s.srv.log.Error("lưu thư lỗi", "err", err, "ip", s.ip)
		return errTemp
	}
	for _, mb := range s.rcpt {
		s.srv.hub.Notify(mb)
	}
	s.srv.received.Add(int64(len(s.rcpt)))
	s.srv.log.Info("mail received",
		"rcpts", s.rcpt, "from", p.FromAddr, "size", len(raw),
		"ms", time.Since(start).Milliseconds(), "ip", s.ip)
	return nil
}

func (s *session) Reset() {
	s.from = ""
	s.rcpt = nil
}

func (s *session) Logout() error {
	s.srv.active.Add(-1)
	return nil
}

type slogAdapter struct{ l *slog.Logger }

func (a slogAdapter) Printf(format string, v ...interface{}) {
	a.l.Debug("smtp", "msg", fmt.Sprintf(format, v...))
}

func (a slogAdapter) Println(v ...interface{}) {
	a.l.Debug("smtp", "msg", strings.TrimSpace(fmt.Sprintln(v...)))
}
