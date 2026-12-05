package db

import "context"

// CounterDelta là phần thống kê cộng dồn trong RAM, ghi gộp định kỳ.
type CounterDelta struct {
	Day      string // "2026-12-04" theo múi giờ cấu hình
	Hour     string // "2026-12-04 14"
	Rejected int64  // mail bị từ chối ở bước RCPT (sai domain, sai địa chỉ)
	Accesses int64  // lượt mở hộp thư thành công (đã qua captcha)
	Blocked  int64  // lượt bị chặn (rate limit, captcha sai)
}

// AddCounters cộng dồn delta vào SQLite.
func (d *DB) AddCounters(ctx context.Context, c CounterDelta) error {
	tx, err := d.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO stats_daily (day, rejected, accesses, blocked) VALUES (?, ?, ?, ?)
		ON CONFLICT(day) DO UPDATE SET rejected = rejected + excluded.rejected,
			accesses = accesses + excluded.accesses, blocked = blocked + excluded.blocked`,
		c.Day, c.Rejected, c.Accesses, c.Blocked); err != nil {
		return err
	}
	if c.Accesses != 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO stats_hourly (hour, accesses) VALUES (?, ?)
			ON CONFLICT(hour) DO UPDATE SET accesses = accesses + excluded.accesses`, c.Hour, c.Accesses); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DayRow là số liệu của một ngày.
type DayRow struct {
	Day      string `json:"day,omitempty"`
	Received int64  `json:"received"`
	Rejected int64  `json:"rejected"`
	Bytes    int64  `json:"bytes"`
	Accesses int64  `json:"accesses"`
	Blocked  int64  `json:"blocked"`
}

// Add cộng r vào d (dùng khi gộp theo tuần/tháng).
func (d *DayRow) Add(r DayRow) {
	d.Received += r.Received
	d.Rejected += r.Rejected
	d.Bytes += r.Bytes
	d.Accesses += r.Accesses
	d.Blocked += r.Blocked
}

// DailyRange trả số liệu các ngày trong [fromDay, toDay] (định dạng 2006-01-02),
// chỉ gồm ngày có dữ liệu.
func (d *DB) DailyRange(ctx context.Context, fromDay, toDay string) (map[string]DayRow, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT day, received, rejected, bytes, accesses, blocked
		FROM stats_daily WHERE day BETWEEN ? AND ?`, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]DayRow{}
	for rows.Next() {
		var r DayRow
		if err := rows.Scan(&r.Day, &r.Received, &r.Rejected, &r.Bytes, &r.Accesses, &r.Blocked); err != nil {
			return nil, err
		}
		out[r.Day] = r
	}
	return out, rows.Err()
}

// HourRow là số liệu một giờ.
type HourRow struct {
	Received int64
	Accesses int64
}

// HourlyRange trả số liệu theo giờ trong [fromHour, toHour] (định dạng "2006-01-02 15").
func (d *DB) HourlyRange(ctx context.Context, fromHour, toHour string) (map[string]HourRow, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT hour, received, accesses FROM stats_hourly WHERE hour BETWEEN ? AND ?`, fromHour, toHour)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]HourRow{}
	for rows.Next() {
		var h string
		var r HourRow
		if err := rows.Scan(&h, &r.Received, &r.Accesses); err != nil {
			return nil, err
		}
		out[h] = r
	}
	return out, rows.Err()
}

// TotalAllTime trả tổng số liệu từ trước tới nay.
func (d *DB) TotalAllTime(ctx context.Context) (DayRow, error) {
	var r DayRow
	err := d.r.QueryRowContext(ctx, `SELECT COALESCE(SUM(received),0), COALESCE(SUM(rejected),0), COALESCE(SUM(bytes),0),
		COALESCE(SUM(accesses),0), COALESCE(SUM(blocked),0) FROM stats_daily`).
		Scan(&r.Received, &r.Rejected, &r.Bytes, &r.Accesses, &r.Blocked)
	return r, err
}

// DomainCount là số thư nhận của một domain nhận.
type DomainCount struct {
	Domain   string `json:"domain"`
	Received int64  `json:"received"`
	Bytes    int64  `json:"bytes"`
}

// DomainDailyRange trả số thư nhận theo domain của các ngày trong [fromDay, toDay]:
// ngày → domain → số liệu. Chỉ gồm ngày/domain có dữ liệu.
func (d *DB) DomainDailyRange(ctx context.Context, fromDay, toDay string) (map[string]map[string]DomainCount, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT day, domain, received, bytes FROM stats_domain_daily
		WHERE day BETWEEN ? AND ?`, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]DomainCount{}
	for rows.Next() {
		var day string
		var c DomainCount
		if err := rows.Scan(&day, &c.Domain, &c.Received, &c.Bytes); err != nil {
			return nil, err
		}
		if out[day] == nil {
			out[day] = map[string]DomainCount{}
		}
		out[day][c.Domain] = c
	}
	return out, rows.Err()
}

// PruneStats xóa thống kê cũ hơn ngày/giờ cho trước.
func (d *DB) PruneStats(ctx context.Context, beforeDay, beforeHour string) error {
	if _, err := d.w.ExecContext(ctx, `DELETE FROM stats_daily WHERE day < ?`, beforeDay); err != nil {
		return err
	}
	if _, err := d.w.ExecContext(ctx, `DELETE FROM stats_domain_daily WHERE day < ?`, beforeDay); err != nil {
		return err
	}
	_, err := d.w.ExecContext(ctx, `DELETE FROM stats_hourly WHERE hour < ?`, beforeHour)
	return err
}
