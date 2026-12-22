// Package quiethours keeps the time of day in which nobody is told about
// alerts: the page's notifications, the Windows tray icon and the phone app
// wait until it is over. The alerts themselves are raised, shown on the page
// and logged all the same. Off by default.
package quiethours

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"
)

// layout is how a time of day is written: "22:00".
const layout = "15:04"

// Hours is the quiet time of each day, on this machine's clock, from From up
// to To, over midnight when To is before From. Both are empty while it is off.
type Hours struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Check reports what is wrong with the hours; nil when nothing is.
func (h Hours) Check() error {
	if h == (Hours{}) {
		return nil
	}
	for _, t := range []string{h.From, h.To} {
		// Parse takes "7:00" too, which would not compare as text.
		if _, err := time.Parse(layout, t); err != nil || len(t) != len(layout) {
			return fmt.Errorf("%q is no time of day; write it as HH:MM, such as 22:00", t)
		}
	}
	if h.From == h.To {
		return errors.New("the quiet hours must end at another time than they start")
	}
	return nil
}

// contain reports whether now is in the hours.
func (h Hours) contain(now time.Time) bool {
	t := now.Format(layout)
	if h.From <= h.To {
		return h.From <= t && t < h.To
	}
	return t >= h.From || t < h.To
}

const schema = `
CREATE TABLE IF NOT EXISTS quiet_hours (
	id         INTEGER PRIMARY KEY CHECK (id = 1), -- there is only one setting
	start_time TEXT NOT NULL,                      -- HH:MM; empty while they are off
	end_time   TEXT NOT NULL
);
`

// Store keeps the hours in memory and in the database.
type Store struct {
	db *sql.DB

	mu    sync.Mutex
	hours Hours
}

// Open reads the hours kept in db, creating their table when needed.
func Open(ctx context.Context, db *sql.DB) (*Store, error) {
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, fmt.Errorf("create the quiet hours table: %w", err)
	}
	s := &Store{db: db}
	err := db.QueryRowContext(ctx, `SELECT start_time, end_time FROM quiet_hours WHERE id = 1`).Scan(&s.hours.From, &s.hours.To)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("read the quiet hours: %w", err)
	}
	return s, nil
}

// Hours returns the hours set.
func (s *Store) Hours() Hours {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hours
}

// Quiet reports whether now is in the quiet hours.
func (s *Store) Quiet(now time.Time) bool {
	return s.Hours().contain(now)
}

// Set checks the hours and keeps them in place of the ones before; empty ones
// turn them off. Hours that are not valid are refused.
func (s *Store) Set(ctx context.Context, hours Hours) error {
	if err := hours.Check(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO quiet_hours (id, start_time, end_time) VALUES (1, ?, ?)`, hours.From, hours.To); err != nil {
		return fmt.Errorf("keep the quiet hours: %w", err)
	}
	s.hours = hours
	return nil
}
