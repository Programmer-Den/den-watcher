// Package locationlock keeps whether where the phones and laptops were (their
// routes, Wi-Fi scans, places and ways) is shown only to a browser that gave
// the hub's password, and the sessions of the browsers that gave it. Off by
// default: everyone on the local network sees the page.
package locationlock

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"sync"
	"time"
)

// SessionLife is how long a browser that gave the password sees the
// locations without giving it again.
const SessionLife = 30 * 24 * time.Hour

// maxSessions is how many browsers are kept; past it, the one whose session
// ends first is forgotten.
const maxSessions = 100

const schema = `
CREATE TABLE IF NOT EXISTS location_lock (
	id     INTEGER PRIMARY KEY CHECK (id = 1), -- there is only one setting
	locked INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS location_sessions (
	hash  BLOB    NOT NULL PRIMARY KEY, -- SHA-256 of the browser's token
	until INTEGER NOT NULL              -- Unix time in seconds the session ends
) WITHOUT ROWID;
`

// Lock is the setting and the sessions, kept in memory and in the database,
// so a browser stays let in over a restart of the hub.
type Lock struct {
	db *sql.DB
	// now tells the time; time.Now unless a test replaces it.
	now func() time.Time

	mu       sync.Mutex
	locked   bool
	sessions map[[sha256.Size]byte]time.Time
}

// Open reads the setting and the sessions kept in db, creating their tables
// when needed.
func Open(ctx context.Context, db *sql.DB) (*Lock, error) {
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, err
	}
	l := &Lock{db: db, now: time.Now, sessions: map[[sha256.Size]byte]time.Time{}}
	err := db.QueryRowContext(ctx, `SELECT locked FROM location_lock WHERE id = 1`).Scan(&l.locked)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM location_sessions WHERE until <= ?`, l.now().Unix()); err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT hash, until FROM location_sessions`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var hash []byte
		var until int64
		if err := rows.Scan(&hash, &until); err != nil {
			return nil, err
		}
		if len(hash) == sha256.Size {
			l.sessions[[sha256.Size]byte(hash)] = time.Unix(until, 0)
		}
	}
	return l, rows.Err()
}

// Locked reports whether the locations are shown only to a browser with a
// session.
func (l *Lock) Locked() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.locked
}

// Set locks or unlocks the locations. Locking ends every session, so each
// browser gives the password again.
func (l *Lock) Set(ctx context.Context, locked bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO location_lock (id, locked) VALUES (1, ?)`, locked); err != nil {
		return err
	}
	if locked {
		if _, err := tx.ExecContext(ctx, `DELETE FROM location_sessions`); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	l.locked = locked
	if locked {
		clear(l.sessions)
	}
	return nil
}

// NewSession starts a session for a browser that gave the password and
// returns its token, which only the browser keeps; the hub keeps its hash.
func (l *Lock) NewSession(ctx context.Context) (string, error) {
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(random)
	hash := sha256.Sum256([]byte(token))
	now := l.now()
	until := now.Add(SessionLife)

	l.mu.Lock()
	defer l.mu.Unlock()
	for key, ends := range l.sessions {
		if !now.Before(ends) {
			delete(l.sessions, key)
		}
	}
	var forget [][]byte
	if len(l.sessions) >= maxSessions {
		var first [sha256.Size]byte
		var firstEnds time.Time
		for key, ends := range l.sessions {
			if firstEnds.IsZero() || ends.Before(firstEnds) {
				first, firstEnds = key, ends
			}
		}
		delete(l.sessions, first)
		forget = append(forget, first[:])
	}
	if _, err := l.db.ExecContext(ctx, `INSERT INTO location_sessions (hash, until) VALUES (?, ?)`, hash[:], until.Unix()); err != nil {
		return "", err
	}
	for _, key := range forget {
		_, _ = l.db.ExecContext(ctx, `DELETE FROM location_sessions WHERE hash = ? OR until <= ?`, key, now.Unix())
	}
	l.sessions[hash] = until
	return token, nil
}

// Session reports whether token is that of a browser whose session has not
// ended.
func (l *Lock) Session(token string) bool {
	if token == "" {
		return false
	}
	hash := sha256.Sum256([]byte(token))
	l.mu.Lock()
	defer l.mu.Unlock()
	ends, ok := l.sessions[hash]
	return ok && l.now().Before(ends)
}
