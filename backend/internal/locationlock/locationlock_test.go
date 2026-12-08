package locationlock

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "lock.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func open(t *testing.T, db *sql.DB) *Lock {
	t.Helper()
	l, err := Open(context.Background(), db)
	if err != nil {
		t.Fatalf("Open() = %v", err)
	}
	return l
}

func TestTheLockIsOffUntilSetAndKept(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	l := open(t, db)
	if l.Locked() {
		t.Fatal("Locked() = true at first, want false")
	}
	if err := l.Set(ctx, true); err != nil {
		t.Fatalf("Set(true) = %v", err)
	}
	if !open(t, db).Locked() {
		t.Error("Locked() after a restart = false, want true")
	}
}

func TestASessionLastsOverARestartUntilItEndsOrTheLockIsSetAgain(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	l := open(t, db)
	if err := l.Set(ctx, true); err != nil {
		t.Fatal(err)
	}
	token, err := l.NewSession(ctx)
	if err != nil {
		t.Fatalf("NewSession() = %v", err)
	}
	if !l.Session(token) || l.Session("") || l.Session("other") {
		t.Fatal("Session() takes the wrong tokens")
	}
	again := open(t, db)
	if !again.Session(token) {
		t.Error("Session() after a restart = false, want true")
	}
	later := time.Now().Add(SessionLife + time.Minute)
	again.now = func() time.Time { return later }
	if again.Session(token) {
		t.Error("Session() after its life = true, want false")
	}
	// Locking again ends every session.
	if err := l.Set(ctx, true); err != nil {
		t.Fatal(err)
	}
	if l.Session(token) || open(t, db).Session(token) {
		t.Error("Session() after locking again = true, want false")
	}
}

func TestTheSessionsAreBounded(t *testing.T) {
	ctx := context.Background()
	l := open(t, openTestDB(t))
	first, err := l.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for range maxSessions {
		if _, err := l.NewSession(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(l.sessions) != maxSessions || l.Session(first) {
		t.Errorf("%d sessions kept, first kept %v; want %d, the first forgotten", len(l.sessions), l.Session(first), maxSessions)
	}
}
