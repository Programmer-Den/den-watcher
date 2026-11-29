// Package netcheck keeps the targets of the internet check chosen on the
// hub's page, which the hub checks its own connection with and tells every
// device it collects from.
package netcheck

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

const schema = `
CREATE TABLE IF NOT EXISTS internet_check (
	id      INTEGER PRIMARY KEY CHECK (id = 1), -- there is only one list
	targets TEXT NOT NULL                       -- host:port each, as a JSON array
);
`

// Store keeps the targets in the database.
type Store struct{ db *sql.DB }

// Open creates the targets' table in db when it does not exist yet.
func Open(ctx context.Context, db *sql.DB) (*Store, error) {
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

// Read returns the stored targets, or nil when none were chosen.
func (s *Store) Read(ctx context.Context) ([]string, error) {
	var stored string
	err := s.db.QueryRowContext(ctx, `SELECT targets FROM internet_check WHERE id = 1`).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var targets []string
	if err := json.Unmarshal([]byte(stored), &targets); err != nil {
		return nil, fmt.Errorf("read the stored targets of the internet check: %w", err)
	}
	return targets, nil
}

// Write stores targets in place of the ones before; none deletes them, so
// the defaults apply again. They are checked before.
func (s *Store) Write(ctx context.Context, targets []string) error {
	if len(targets) == 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM internet_check WHERE id = 1`)
		return err
	}
	stored, err := json.Marshal(targets)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO internet_check (id, targets) VALUES (1, ?)
		ON CONFLICT (id) DO UPDATE SET targets = excluded.targets`, string(stored))
	return err
}
