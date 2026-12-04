package db

import (
	"context"
	"database/sql"
	"errors"
)

// Khóa trong bảng settings.
const (
	SettingAdminPasswordHash = "admin_password_hash"
	SettingAPIKeySHA256      = "api_key_sha256" // hex SHA-256 của API key admin
)

// GetSetting trả giá trị; ok=false nếu chưa có.
func (d *DB) GetSetting(ctx context.Context, key string) (value string, ok bool, err error) {
	err = d.r.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

// SetSetting ghi đè giá trị.
func (d *DB) SetSetting(ctx context.Context, key, value string) error {
	_, err := d.w.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value)
	return err
}

// SetSettingIfMissing chỉ ghi khi khóa chưa tồn tại (dùng để nạp giá trị ban đầu từ .env).
func (d *DB) SetSettingIfMissing(ctx context.Context, key, value string) error {
	_, err := d.w.ExecContext(ctx, `INSERT OR IGNORE INTO settings (key, value) VALUES (?, ?)`, key, value)
	return err
}
