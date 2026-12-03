package history

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"
)

// Minute is the average of a device's readings over one SampleInterval, as
// stored at Time: what a hub fetches from a device to fill its history.
type Minute struct {
	Time   int64              `json:"time"` // Unix time in seconds, on the device's clock
	Values map[string]float64 `json:"values"`
}

// DefaultBufferSpan is how far back a device without a history of its own
// keeps its minutes for the hub, unless BUFFER_HOURS says otherwise.
const DefaultBufferSpan = 24 * time.Hour

// bufferSchema keeps the minutes of a device without a history of its own,
// one row per value, until every hub that fetches them has them;
// buffer_hubs keeps, per hub, up to which minute it has them (see Since);
// buffer_extra_info describes the extras among the values, as extra_info
// does in a history.
const bufferSchema = `
CREATE TABLE IF NOT EXISTS buffer (
	time   INTEGER NOT NULL, -- Unix time in seconds
	metric TEXT    NOT NULL,
	value  REAL    NOT NULL,
	PRIMARY KEY (time, metric)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS buffer_hubs (
	hub     TEXT    NOT NULL PRIMARY KEY, -- the id the hub sends
	fetched INTEGER NOT NULL, -- Unix time of the newest minute the hub has
	sent    INTEGER NOT NULL, -- Unix time of the newest minute handed to it
	asked   INTEGER NOT NULL  -- Unix time it last asked
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS buffer_extra_info (
	metric  TEXT    NOT NULL PRIMARY KEY,
	info    TEXT    NOT NULL, -- ExtraInfo as JSON
	written INTEGER NOT NULL  -- Unix time in seconds
) WITHOUT ROWID;
`

// Buffer keeps the minutes of a device without a history of its own, so a
// hub that cannot reach it for a while fetches them later and its history
// has no gap. It also keeps the scans of the Wi-Fi nearby among them (see
// AddWiFi). Minutes are deleted once every hub that fetched them has them,
// and in any case once they are older than Span. It is a table on disk, so a
// restart of the device loses nothing either.
type Buffer struct {
	db   *sql.DB
	span time.Duration

	// mu lets one Since run at a time, as each moves a hub's place and
	// deletes up to the place of the hub furthest behind.
	mu sync.Mutex
	// brokenInfo is Store.brokenInfo for the buffer's descriptions.
	brokenInfo sync.Map

	// scanMu guards lastScan, when the newest scan was kept, scansRead,
	// set once that was read from the database, and scanFailing, set while
	// keeping one fails, so that is logged once.
	scanMu      sync.Mutex
	lastScan    time.Time
	scansRead   bool
	scanFailing bool
}

// OpenBuffer opens the buffer in the database at path, creating the file and
// its tables when needed, which keeps minutes for up to span. A device
// without a history of its own needs no other table.
func OpenBuffer(ctx context.Context, path string, span time.Duration) (*Buffer, error) {
	db, err := openDB(path)
	if err != nil {
		return nil, err
	}
	// Hubs used to be kept by the address they ask from; a hub is kept by its
	// id now, and such a row would keep every minute for the span.
	if _, err := db.ExecContext(ctx, bufferSchema+bufferScansSchema+`DELETE FROM buffer_hubs WHERE length(hub) != 32 OR hub GLOB '*[^0-9a-f]*';`); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Buffer{db: db, span: span}, nil
}

// Close closes the database.
func (b *Buffer) Close() error {
	return b.db.Close()
}

// DB returns the database the buffer is kept in, for the other tables of a
// device without a history of its own.
func (b *Buffer) DB() *sql.DB {
	return b.db
}

// Hubs returns the ids of the hubs that fetched minutes from the buffer.
func (b *Buffer) Hubs(ctx context.Context) ([]string, error) {
	rows, err := b.db.QueryContext(ctx, `SELECT hub FROM buffer_hubs ORDER BY hub`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var hubs []string
	for rows.Next() {
		var hub string
		if err := rows.Scan(&hub); err != nil {
			return nil, err
		}
		hubs = append(hubs, hub)
	}
	return hubs, rows.Err()
}

// Add keeps the averages measured at one time and deletes what is older than
// the span, minutes and descriptions of extras alike. The buffer holds only
// the machine's own minutes, so device is not stored; it is there so a
// Recorder can use a Buffer like a Store.
func (b *Buffer) Add(ctx context.Context, _ string, at time.Time, values map[string]float64) error {
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	insert, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO buffer (time, metric, value) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	defer func() { _ = insert.Close() }()
	for metric, value := range values {
		if _, err := insert.ExecContext(ctx, at.Unix(), metric, value); err != nil {
			return err
		}
	}
	before := at.Add(-b.span).Unix()
	for _, query := range []string{
		`DELETE FROM buffer WHERE time < ?`,
		`DELETE FROM buffer_scans WHERE time < ?`,
		`DELETE FROM buffer_extra_info WHERE written < ?`,
	} {
		if _, err := tx.ExecContext(ctx, query, before); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetExtraInfo keeps how the given extras are described, for a hub to fetch
// with the minutes. The buffer holds only the machine's own, so device is
// not stored, as for Add.
func (b *Buffer) SetExtraInfo(ctx context.Context, _ string, info map[string]ExtraInfo, now time.Time) error {
	return writeExtraInfo(ctx, b.db, `INSERT OR REPLACE INTO buffer_extra_info (metric, info, written) VALUES (?2, ?3, ?4)`, "", info, now)
}

// ExtraInfo returns how the extras among the minutes are described, by the
// metric they are stored under.
func (b *Buffer) ExtraInfo(ctx context.Context) (map[string]ExtraInfo, error) {
	return readExtraInfo(ctx, b.db, &b.brokenInfo, LocalDevice, `SELECT metric, info FROM buffer_extra_info`)
}

// maxBufferHubs is how many hubs a buffer keeps apart: the ones that asked
// most recently. More than any home network has collecting from one device.
const maxBufferHubs = 16

// Since returns the oldest minutes after the given time, at most minutes of
// them and values values in all (one minute at least), and whether more
// follow. hub is the id of the hub asking, or empty for a request that
// is not from a hub. A hub asking after a time tells that it has stored
// everything up to it. The buffer keeps that per hub, as far as it handed the
// minutes out to that hub, and deletes the minutes that every hub it knows
// has. A request not from a hub deletes nothing. A hub stays known however
// long it does not ask, until maxBufferHubs others asked after it, so one
// that was away for longer than the span still gets every minute kept; one
// that is gone for good leaves the buffer at a span of minutes.
func (b *Buffer) Since(ctx context.Context, hub string, after time.Time, minutes, values int) ([]Minute, bool, error) {
	list, _, more, err := b.since(ctx, hub, after, minutes, values, false)
	return list, more, err
}

// SinceWithScans is Since, and also returns the scans of the Wi-Fi nearby
// among the minutes (see scansAmong), which may end the minutes earlier.
func (b *Buffer) SinceWithScans(ctx context.Context, hub string, after time.Time, minutes, values int) ([]Minute, []NearbyScan, bool, error) {
	return b.since(ctx, hub, after, minutes, values, true)
}

func (b *Buffer) since(ctx context.Context, hub string, after time.Time, minutes, values int, withScans bool) ([]Minute, []NearbyScan, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	list, more, err := readMinutes(ctx, b.db,
		`SELECT time, COUNT(*) FROM buffer WHERE time > ?1 GROUP BY time ORDER BY time LIMIT ?2`,
		`SELECT time, metric, value FROM buffer WHERE time > ?1 AND time <= ?2 ORDER BY time`,
		after, minutes, values)
	var scans []NearbyScan
	if err == nil && withScans {
		// Before the minutes handed out are noted, as it may end them earlier.
		var cut bool
		scans, list, cut, err = b.scansAmong(ctx, after, list)
		more = more || cut
	}
	if err != nil {
		return nil, nil, false, err
	}
	if hub == "" {
		return list, scans, more, nil
	}
	var fetched, sent, asked int64
	known := true
	err = b.db.QueryRowContext(ctx, `SELECT fetched, sent, asked FROM buffer_hubs WHERE hub = ?`, hub).Scan(&fetched, &sent, &asked)
	if errors.Is(err, sql.ErrNoRows) {
		known, err = false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	nowFetched, nowSent := min(after.Unix(), sent), sent
	if len(list) > 0 {
		nowSent = max(sent, list[len(list)-1].Time)
	}
	// Asking every minute for the newest minute writes only when it changed
	// what the hub has, or once a minute that it still asks.
	now := time.Now()
	if known && nowFetched == fetched && nowSent == sent && now.Unix()-asked < int64(SampleInterval/time.Second) {
		return list, scans, more, nil
	}
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, step := range []struct {
		query string
		args  []any
	}{
		{`INSERT OR REPLACE INTO buffer_hubs (hub, fetched, sent, asked) VALUES (?, ?, ?, ?)`, []any{hub, nowFetched, nowSent, now.Unix()}},
		{`DELETE FROM buffer_hubs WHERE hub NOT IN (SELECT hub FROM buffer_hubs ORDER BY asked DESC LIMIT ?)`, []any{maxBufferHubs}},
		{`DELETE FROM buffer WHERE time <= (SELECT MIN(fetched) FROM buffer_hubs)`, nil},
		{`DELETE FROM buffer_scans WHERE time <= (SELECT MIN(fetched) FROM buffer_hubs)`, nil},
	} {
		if _, err := tx.ExecContext(ctx, step.query, step.args...); err != nil {
			return nil, nil, false, err
		}
	}
	return list, scans, more, tx.Commit()
}

// Fetched returns the time up to which the hub with the id has the minutes,
// as it told when it last asked (see Since); zero for a hub that never did.
func (b *Buffer) Fetched(ctx context.Context, hub string) (time.Time, error) {
	var fetched int64
	err := b.db.QueryRowContext(ctx, `SELECT fetched FROM buffer_hubs WHERE hub = ?`, hub).Scan(&fetched)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(fetched, 0), nil
}

// Since returns the device's stored minutes after the given time, at most
// minutes of them and values values in all (one minute at least), and
// whether more follow. They are its history, so unlike a Buffer's they stay
// until the retention deletes them, whichever hub asks.
func (r Reader) Since(ctx context.Context, _ string, after time.Time, minutes, values int) ([]Minute, bool, error) {
	// One more than asked for tells whether more follow.
	rows, err := r.Store.db.QueryContext(ctx, `SELECT time, data FROM history_minutes WHERE device = ? AND time > ? ORDER BY time LIMIT ?`, r.Device, after.Unix(), minutes+1)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()
	var list []Minute
	for rows.Next() {
		var at int64
		var data []byte
		if err := rows.Scan(&at, &data); err != nil {
			return nil, false, err
		}
		stored, err := unpack(data)
		if err != nil {
			return nil, false, fmt.Errorf("minute %d of %s: %w", at, r.Device, err)
		}
		minute := Minute{Time: at, Values: make(map[string]float64, len(stored))}
		for _, v := range stored {
			name, err := r.Store.nameOf(ctx, v.id)
			if err != nil {
				return nil, false, err
			}
			minute.Values[name] = float64(v.value)
		}
		list = append(list, minute)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	// The minutes that wait come last, unless the stored ones are more than
	// asked for: they follow in a later request.
	if len(list) <= minutes {
		list = mergeMinutes(list, r.Store.pend.between(r.Device, after.Unix()+1, math.MaxInt64))
	}
	taken, total := 0, 0
	for taken < len(list) && taken < minutes && (taken == 0 || total+len(list[taken].Values) <= values) {
		total += len(list[taken].Values)
		taken++
	}
	if taken == 0 {
		return []Minute{}, false, nil
	}
	return list[:taken], taken < len(list), nil
}

// mergeMinutes adds to the minutes in stored, in order of time, those in
// waiting, in order too: a minute in both keeps the stored values and gets
// the others.
func mergeMinutes(stored, waiting []Minute) []Minute {
	for _, w := range waiting {
		i, found := slices.BinarySearchFunc(stored, w.Time, func(m Minute, t int64) int { return cmp.Compare(m.Time, t) })
		if !found {
			stored = slices.Insert(stored, i, w)
			continue
		}
		for metric, value := range w.Values {
			if _, ok := stored[i].Values[metric]; !ok {
				stored[i].Values[metric] = value
			}
		}
	}
	return stored
}

// readMinutes reads the oldest minutes after the given time, at most minutes
// of them and maxValues values in all, but one minute at least: times lists
// the times of the minutes with how many values each has (?1 after, ?2 how
// many), values the values up to the last of them (?1 after, ?2 the last
// time); further arguments go to both as ?3 and on, such as the device.
func readMinutes(ctx context.Context, db *sql.DB, times, values string, after time.Time, minutes, maxValues int, args ...any) ([]Minute, bool, error) {
	// One more than asked for tells whether more follow.
	var last int64
	var taken, total int
	more := false
	rows, err := db.QueryContext(ctx, times, append([]any{after.Unix(), minutes + 1}, args...)...)
	if err != nil {
		return nil, false, err
	}
	for rows.Next() {
		var t int64
		var count int
		if err := rows.Scan(&t, &count); err != nil {
			_ = rows.Close()
			return nil, false, err
		}
		if more || taken == minutes || (taken > 0 && total+count > maxValues) {
			more = true
			continue
		}
		taken, total, last = taken+1, total+count, t
	}
	if err := rows.Close(); err != nil {
		return nil, false, err
	}
	if err := rows.Err(); err != nil || taken == 0 {
		return []Minute{}, false, err
	}

	rows, err = db.QueryContext(ctx, values, append([]any{after.Unix(), last}, args...)...)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()
	list := []Minute{}
	for rows.Next() {
		var t int64
		var metric string
		var value float64
		if err := rows.Scan(&t, &metric, &value); err != nil {
			return nil, false, err
		}
		if len(list) == 0 || list[len(list)-1].Time != t {
			list = append(list, Minute{Time: t, Values: map[string]float64{}})
		}
		list[len(list)-1].Values[metric] = value
	}
	return list, more, rows.Err()
}
