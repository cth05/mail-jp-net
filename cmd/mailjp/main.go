// Lệnh mailjp: một file chạy duy nhất gồm SMTP server nhận mail cho các domain
// trong MAIL_DOMAINS (flashmail.pro, mail-jp.net), trang người dùng, trang quản
// trị và REST API ẩn cho admin.
//
//	mailjp                  chạy server (mặc định)
//	mailjp hash-password    đọc mật khẩu từ stdin, in ra bcrypt hash
//	mailjp gen-secret       in ra một chuỗi ngẫu nhiên (dùng cho SESSION_SECRET / API_KEY)
//	mailjp reset-password   ghi ADMIN_PASSWORD_HASH từ môi trường đè lên DB rồi thoát
//	mailjp reset-apikey     ghi API_KEY từ môi trường đè lên DB rồi thoát
//	mailjp backup <file>    sao lưu SQLite nhất quán ra file
//	mailjp healthcheck      gọi /healthz, dùng cho healthcheck của Docker
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // image distroless không có tzdata

	"golang.org/x/crypto/bcrypt"

	"mailjp/internal/admin"
	"mailjp/internal/adminapi"
	"mailjp/internal/captcha"
	"mailjp/internal/config"
	"mailjp/internal/db"
	"mailjp/internal/httpx"
	"mailjp/internal/hub"
	"mailjp/internal/mailaddr"
	"mailjp/internal/public"
	"mailjp/internal/smtpd"
	"mailjp/internal/stats"
)

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "mailjp" { // cho phép `docker compose run app mailjp <lệnh>`
		args = args[1:]
	}
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "hash-password":
		err = hashPassword()
	case "gen-secret":
		fmt.Println(adminapi.GenerateKey())
	case "reset-password":
		err = resetPassword()
	case "reset-apikey":
		err = resetAPIKey()
	case "healthcheck":
		err = healthcheck()
	case "backup":
		err = backup(args[1:])
	default:
		err = fmt.Errorf("lệnh không hợp lệ %q (serve | hash-password | gen-secret | reset-password | reset-apikey | backup <file> | healthcheck)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "lỗi:", err)
		os.Exit(1)
	}
}

// app là toàn bộ server đã nối dây, chưa mở cổng nào.
type app struct {
	cfg      *config.Config
	db       *db.DB
	hub      *hub.Hub
	smtp     *smtpd.Server
	handler  http.Handler
	flusher  *stats.Flusher
	janitor  *janitor
	counters *stats.Counters
}

// newApp mở DB và tạo mọi thành phần từ cấu hình.
func newApp(ctx context.Context, cfg *config.Config, log *slog.Logger) (*app, error) {
	database, err := db.Open(ctx, cfg.DBPath)
	if err != nil {
		return nil, err
	}
	a, err := wire(ctx, cfg, log, database)
	if err != nil {
		database.Close()
		return nil, err
	}
	return a, nil
}

func wire(ctx context.Context, cfg *config.Config, log *slog.Logger, database *db.DB) (*app, error) {
	// Giá trị trong .env chỉ là giá trị ban đầu; đổi trong trang quản trị thì DB thắng.
	if err := database.SetSettingIfMissing(ctx, db.SettingAdminPasswordHash, cfg.AdminPasswordHash); err != nil {
		return nil, err
	}
	if err := database.SetSettingIfMissing(ctx, db.SettingAPIKeySHA256, adminapi.HashKey(cfg.APIKey)); err != nil {
		return nil, err
	}
	pwHash, _, err := database.GetSetting(ctx, db.SettingAdminPasswordHash)
	if err != nil {
		return nil, err
	}
	keySum, _, err := database.GetSetting(ctx, db.SettingAPIKeySHA256)
	if err != nil {
		return nil, err
	}
	keys := &adminapi.KeyHolder{}
	if !keys.SetHex(keySum) {
		return nil, errors.New("api_key_sha256 trong DB không hợp lệ")
	}

	domains := mailaddr.Domains(cfg.MailDomains)
	hb := hub.New()
	counters := stats.NewCounters()
	statsSvc := &stats.Service{DB: database, C: counters, Loc: cfg.Location}
	ip := httpx.IPResolver{Header: cfg.RealIPHeader}

	smtpSrv := smtpd.New(smtpd.Config{
		Addr: cfg.SMTPAddr, Hostname: cfg.SMTPHostname, MaxMessageBytes: cfg.MaxMessageBytes,
		MaxConn: cfg.MaxSMTPConn, MaxRecipients: cfg.MaxRecipients, MaxPerMailbox: cfg.MaxPerMailbox,
	}, database, hb, domains, counters, cfg.Location, log)

	mux := http.NewServeMux()
	pub, err := public.New(public.Options{
		DB: database, Hub: hb, Domains: domains, Reserved: cfg.Reserved, Counters: counters, IP: ip, Log: log,
		Captcha:  &captcha.Verifier{Secret: cfg.RecaptchaSecretKey, Version: cfg.RecaptchaVersion, MinScore: cfg.RecaptchaMinScore},
		Tokens:   public.NewTokens(cfg.SessionSecret, cfg.TokenTTL),
		SiteName: cfg.SiteName, SupportURL: cfg.SupportURL,
		RecaptchaSiteKey: cfg.RecaptchaSiteKey, RecaptchaVersion: cfg.RecaptchaVersion,
		Retention: cfg.MailRetention, MaxWait: cfg.MaxWait,
		AccessPerMinute: cfg.AccessPerMinute, MailboxesPerHour: cfg.MailboxesPerHour, APIPerMinute: cfg.APIPerMinute,
	})
	if err != nil {
		return nil, err
	}
	pub.Register(mux)
	(&adminapi.Handler{
		DB: database, Hub: hb, Keys: keys, Stats: statsSvc, Domains: domains, IP: ip, Allow: cfg.AdminAPIAllow,
		MaxWait: cfg.MaxWait, Retention: cfg.MailRetention, Log: log,
	}).Register(mux)
	adm := &admin.Handler{
		Path: cfg.AdminPath, SiteName: cfg.SiteName, SiteURL: cfg.SiteURL, DB: database, Hub: hb, Stats: statsSvc,
		Keys: keys, Auth: admin.NewAuth(cfg.SessionSecret, pwHash, cfg.CookieSecure, cfg.AdminPath),
		Domains: domains, IP: ip, Loc: cfg.Location, Retention: cfg.MailRetention, MaxWait: cfg.MaxWait,
		APIAllow: cfg.AdminAPIAllow, SMTPHost: cfg.SMTPHostname, Reserved: cfg.Reserved,
		Captcha: cfg.CaptchaMode(), CaptchaSiteKey: cfg.RecaptchaSiteKey, CaptchaVersion: cfg.RecaptchaVersion, Started: time.Now(), Log: log,
	}
	if err := adm.Init(); err != nil {
		return nil, err
	}
	adm.Register(mux)

	return &app{
		cfg: cfg, db: database, hub: hb, smtp: smtpSrv, handler: recoverer(log, mux), counters: counters,
		flusher: &stats.Flusher{C: counters, DB: database, Loc: cfg.Location, Retain: cfg.StatsRetention, Interval: 10 * time.Second, Log: log},
		janitor: &janitor{db: database, smtp: smtpSrv, retention: cfg.MailRetention, maxBytes: cfg.MaxDBBytes, log: log},
	}, nil
}

func serve() error {
	cfg, err := config.Load(true)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	a, err := newApp(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer a.db.Close()

	smtpLn, err := net.Listen("tcp", cfg.SMTPAddr)
	if err != nil {
		return fmt.Errorf("nghe SMTP %s: %w", cfg.SMTPAddr, err)
	}
	httpSrv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           a.handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      cfg.MaxWait + 15*time.Second, // phải lớn hơn MAX_WAIT
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelDebug),
	}
	httpLn, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		smtpLn.Close()
		return fmt.Errorf("nghe HTTP %s: %w", cfg.HTTPAddr, err)
	}

	// Tác vụ nền
	bg, cancelBG := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	run := func(f func()) { wg.Add(1); go func() { defer wg.Done(); f() }() }
	run(func() { a.flusher.Run(bg) })
	run(func() { a.janitor.run(bg, cfg.CleanupInterval) })

	errc := make(chan error, 2)
	go func() { errc <- a.smtp.Serve(smtpLn) }()
	go func() {
		if err := httpSrv.Serve(httpLn); !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()
	if !cfg.CaptchaEnabled() {
		log.Warn("reCAPTCHA đang TẮT (RECAPTCHA_SITE_KEY/RECAPTCHA_SECRET_KEY trống) — chỉ nên dùng khi thử nghiệm")
	}
	if missing := missingDVMailboxes(cfg.Reserved); len(missing) > 0 {
		log.Warn("RESERVED_MAILBOXES không chặn các hộp thư CA dùng để xác minh domain qua email — "+
			"ai cũng có thể mở chúng và nhận thư xác minh chứng chỉ", "thiếu", strings.Join(missing, ","))
	}
	log.Info("mailjp đã khởi động", "smtp", cfg.SMTPAddr, "http", cfg.HTTPAddr, "domains", cfg.MailDomains, "recaptcha", cfg.CaptchaMode(),
		"retention", cfg.MailRetention.String(), "admin", cfg.AdminPath)

	select {
	case <-ctx.Done():
		log.Info("nhận tín hiệu tắt, đang dừng")
	case err := <-errc:
		log.Error("server dừng bất thường", "err", err)
	}

	// Tắt an toàn: đánh thức long-poll, ngừng nhận kết nối, chờ phiên SMTP tối đa 10 giây.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	a.hub.Close()
	var sw sync.WaitGroup
	sw.Add(2)
	go func() { defer sw.Done(); _ = httpSrv.Shutdown(shutdownCtx) }()
	go func() { defer sw.Done(); _ = a.smtp.Shutdown(shutdownCtx) }()
	sw.Wait()
	cancelBG() // flusher ghi thống kê lần cuối
	wg.Wait()
	log.Info("đã dừng")
	return nil
}

// janitor xoá thư quá hạn lưu trữ, thu hồi dung lượng và báo SMTP tạm từ chối
// thư khi DB vượt MAX_DB_MB.
type janitor struct {
	db        *db.DB
	smtp      *smtpd.Server
	retention time.Duration
	maxBytes  int64
	log       *slog.Logger
}

func (j *janitor) run(ctx context.Context, every time.Duration) {
	j.once(ctx)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			j.once(ctx)
		}
	}
}

func (j *janitor) once(ctx context.Context) {
	start := time.Now()
	n, err := j.db.DeleteOlderThan(ctx, start.Add(-j.retention))
	if err != nil && ctx.Err() == nil {
		j.log.Error("dọn thư quá hạn lỗi", "err", err)
	}
	if n > 0 {
		// Trả lại tối đa ~40 MB (10.000 trang 4 KB) mỗi lượt để không khoá DB lâu.
		if err := j.db.Vacuum(ctx, 10000); err != nil && ctx.Err() == nil {
			j.log.Warn("incremental_vacuum lỗi", "err", err)
		}
		j.log.Info("đã dọn thư quá hạn", "deleted", n, "took", time.Since(start).Round(time.Millisecond).String())
	}
	used, _, err := j.db.SizeBytes(ctx)
	if err != nil {
		if ctx.Err() == nil {
			j.log.Warn("đọc dung lượng DB lỗi", "err", err)
		}
		return
	}
	full := j.maxBytes > 0 && used > j.maxBytes
	j.smtp.SetFull(full)
	if full {
		j.log.Warn("DB vượt giới hạn MAX_DB_MB, tạm từ chối thư mới", "used", used, "max", j.maxBytes)
	}
}

func recoverer(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				log.Error("panic trong handler", "path", r.URL.Path, "panic", fmt.Sprint(v))
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// backup ghi bản sao nhất quán của SQLite ra file chỉ định.
func backup(args []string) error {
	if len(args) != 1 {
		return errors.New("cách dùng: mailjp backup <file đích>")
	}
	cfg, err := config.Load(false)
	if err != nil {
		return err
	}
	ctx := context.Background()
	database, err := db.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer database.Close()
	if err := database.BackupTo(ctx, args[0]); err != nil {
		return err
	}
	fmt.Println("Đã sao lưu DB ra", args[0])
	return nil
}

func resetPassword() error {
	cfg, err := config.Load(false)
	if err != nil {
		return err
	}
	if _, err := bcrypt.Cost([]byte(cfg.AdminPasswordHash)); err != nil {
		return errors.New("ADMIN_PASSWORD_HASH trống hoặc không phải bcrypt hash")
	}
	return setSetting(cfg, db.SettingAdminPasswordHash, cfg.AdminPasswordHash,
		"Đã đặt lại mật khẩu admin từ ADMIN_PASSWORD_HASH. Khởi động lại app để áp dụng.")
}

func resetAPIKey() error {
	cfg, err := config.Load(false)
	if err != nil {
		return err
	}
	if len(cfg.APIKey) < 16 {
		return errors.New("API_KEY trống hoặc quá ngắn (cần ít nhất 16 ký tự)")
	}
	return setSetting(cfg, db.SettingAPIKeySHA256, adminapi.HashKey(cfg.APIKey),
		"Đã đặt lại API key từ API_KEY. Khởi động lại app để áp dụng.")
}

func setSetting(cfg *config.Config, key, value, msg string) error {
	ctx := context.Background()
	database, err := db.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer database.Close()
	if err := database.SetSetting(ctx, key, value); err != nil {
		return err
	}
	fmt.Println(msg)
	return nil
}

func hashPassword() error {
	fmt.Fprint(os.Stderr, "Nhập mật khẩu: ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return err
	}
	pw := strings.TrimRight(line, "\r\n")
	if len([]rune(pw)) < 10 {
		return errors.New("mật khẩu cần ít nhất 10 ký tự")
	}
	if len(pw) > 72 {
		return errors.New("mật khẩu tối đa 72 byte")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), 12)
	if err != nil {
		return err
	}
	fmt.Println(string(h))
	return nil
}

func healthcheck() error {
	cfg, _ := config.Load(false)
	addr := ":8080"
	if cfg != nil {
		addr = cfg.HTTPAddr
	}
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + addr + "/healthz")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz trả %d", resp.StatusCode)
	}
	return nil
}

// missingDVMailboxes trả về các tên mà CA dùng để xác minh domain qua email
// (admin@, hostmaster@...) nhưng không nằm trong danh sách dành riêng.
func missingDVMailboxes(reserved []string) []string {
	var out []string
	for _, n := range config.DomainValidationMailboxes {
		if !slices.Contains(reserved, n) {
			out = append(out, n)
		}
	}
	return out
}
