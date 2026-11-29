package netcheck

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

	_ "modernc.org/sqlite"
)

func TestTargetsAreKeptUntilReset(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "netcheck.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	s, err := Open(ctx, db)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if got, err := s.Read(ctx); err != nil || got != nil {
		t.Fatalf("Read() before any = %v, %v; want none", got, err)
	}
	want := []string{"example.org:443", "192.0.2.1:53"}
	if err := s.Write(ctx, want); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if err := s.Write(ctx, want); err != nil {
		t.Fatalf("Write() again error = %v", err)
	}
	// Opening again keeps them.
	if s, err = Open(ctx, db); err != nil {
		t.Fatalf("Open() again error = %v", err)
	}
	if got, err := s.Read(ctx); err != nil || !slices.Equal(got, want) {
		t.Errorf("Read() = %v, %v; want %v", got, err, want)
	}
	if err := s.Write(ctx, nil); err != nil {
		t.Fatalf("Write(nil) error = %v", err)
	}
	if got, err := s.Read(ctx); err != nil || got != nil {
		t.Errorf("Read() after a reset = %v, %v; want none", got, err)
	}
}
