// Package db lưu mail, thống kê và cài đặt trong SQLite (chế độ WAL).
//
// Dùng hai pool kết nối: pool ghi chỉ có 1 kết nối (SQLite chỉ cho một bên ghi
// tại một thời điểm, gom về một chỗ để không bao giờ gặp SQLITE_BUSY), pool đọc
// có nhiều kết nối chạy song song nhờ WAL.
package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"

	_ "modernc.org/sqlite" // driver "sqlite", thuần Go, không cần CGO
)

// DB bọc hai pool kết nối và cung cấp các truy vấn của ứng dụng.
type DB struct {
	w *sql.DB // ghi (1 kết nối)
	r *sql.DB // đọc (nhiều kết nối, query_only)
}

func dsn(path string, readOnly bool) string {
	q := url.Values{}
	pragmas := []string{"busy_timeout(10000)", "foreign_keys(1)", "synchronous(NORMAL)"}
	if readOnly {
		pragmas = append(pragmas, "query_only(1)")
	} else {
		// auto_vacuum chỉ có tác dụng khi đặt trước khi tạo bảng đầu tiên: trả lại
		// dung lượng cho ổ đĩa sau khi dọn mail cũ (PRAGMA incremental_vacuum).
		pragmas = append(pragmas, "auto_vacuum(INCREMENTAL)", "journal_mode(WAL)")
		q.Set("_txlock", "immediate")
	}
	for _, p := range pragmas {
		q.Add("_pragma", p)
	}
	return "file:" + path + "?" + q.Encode()
}

// Open mở (hoặc tạo) file SQLite và chạy migration.
func Open(ctx context.Context, path string) (*DB, error) {
	w, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetConnMaxIdleTime(0)
	if err := w.PingContext(ctx); err != nil {
		w.Close()
		return nil, fmt.Errorf("mở %s: %w", path, err)
	}
	d := &DB{w: w}
	if err := d.migrate(ctx); err != nil {
		w.Close()
		return nil, err
	}
	r, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(8)
	r.SetMaxIdleConns(8)
	d.r = r
	return d, nil
}

// Close đóng DB.
func (d *DB) Close() error {
	err := d.r.Close()
	if err2 := d.w.Close(); err == nil {
		err = err2
	}
	return err
}

// Ping kiểm tra DB còn đọc được.
func (d *DB) Ping(ctx context.Context) error { return d.r.PingContext(ctx) }

// BackupTo ghi một bản sao nhất quán của DB ra file mới (VACUUM INTO),
// an toàn khi app đang chạy.
func (d *DB) BackupTo(ctx context.Context, dst string) error {
	_, err := d.w.ExecContext(ctx, "VACUUM INTO ?", dst)
	return err
}

// SizeBytes trả số byte DB đang dùng (không tính trang trống) và tổng kích thước file.
func (d *DB) SizeBytes(ctx context.Context) (used, total int64, err error) {
	var pages, size, free int64
	err = d.r.QueryRowContext(ctx,
		`SELECT p.page_count, s.page_size, f.freelist_count FROM pragma_page_count() p, pragma_page_size() s, pragma_freelist_count() f`).
		Scan(&pages, &size, &free)
	return (pages - free) * size, pages * size, err
}

// migrations chạy lần lượt; PRAGMA user_version lưu số migration đã chạy.
// Thêm thay đổi schema mới bằng cách nối thêm phần tử vào cuối, không sửa phần tử cũ.
var migrations = []string{
	`CREATE TABLE messages (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		mailbox     TEXT    NOT NULL,
		from_name   TEXT    NOT NULL DEFAULT '',
		from_addr   TEXT    NOT NULL DEFAULT '',
		to_addr     TEXT    NOT NULL DEFAULT '',
		subject     TEXT    NOT NULL DEFAULT '',
		snippet     TEXT    NOT NULL DEFAULT '',
		body_text   TEXT    NOT NULL DEFAULT '',
		body_html   TEXT    NOT NULL DEFAULT '',
		attachments TEXT    NOT NULL DEFAULT '[]',
		attach_count INTEGER NOT NULL DEFAULT 0,
		size        INTEGER NOT NULL DEFAULT 0,
		remote_ip   TEXT    NOT NULL DEFAULT '',
		seen        INTEGER NOT NULL DEFAULT 0,
		received_at INTEGER NOT NULL
	);
	CREATE INDEX idx_messages_mailbox  ON messages(mailbox, id);
	CREATE INDEX idx_messages_received ON messages(received_at);
	CREATE TABLE message_raw (
		message_id INTEGER PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
		data       BLOB NOT NULL
	);
	CREATE TABLE stats_daily (
		day      TEXT PRIMARY KEY,
		received INTEGER NOT NULL DEFAULT 0,
		rejected INTEGER NOT NULL DEFAULT 0,
		bytes    INTEGER NOT NULL DEFAULT 0,
		accesses INTEGER NOT NULL DEFAULT 0,
		blocked  INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE stats_hourly (
		hour     TEXT PRIMARY KEY,
		received INTEGER NOT NULL DEFAULT 0,
		accesses INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);`,
	// 2: thống kê thư nhận theo từng domain nhận (flashmail.pro, mail-jp.net…), giữ
	// lại sau khi thư bị dọn. Chỉ đếm từ lúc nâng cấp; dữ liệu cũ không tách được.
	`CREATE TABLE stats_domain_daily (
		day      TEXT    NOT NULL,
		domain   TEXT    NOT NULL,
		received INTEGER NOT NULL DEFAULT 0,
		bytes    INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (day, domain)
	) WITHOUT ROWID;`,
}

func (d *DB) migrate(ctx context.Context) error {
	var version int
	if err := d.w.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		tx, err := d.w.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
