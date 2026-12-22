package quiethours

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
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "quiet.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func open(t *testing.T, db *sql.DB) *Store {
	t.Helper()
	s, err := Open(context.Background(), db)
	if err != nil {
		t.Fatalf("Open() = %v", err)
	}
	return s
}

func TestIsQuietOnlyInTheHours(t *testing.T) {
	for _, test := range []struct {
		hours Hours
		at    string
		want  bool
	}{
		{Hours{}, "00:00", false},
		{Hours{}, "12:00", false},
		{Hours{"13:00", "15:00"}, "12:59", false},
		{Hours{"13:00", "15:00"}, "13:00", true},
		{Hours{"13:00", "15:00"}, "14:59", true},
		{Hours{"13:00", "15:00"}, "15:00", false},
		{Hours{"22:00", "07:00"}, "21:59", false},
		{Hours{"22:00", "07:00"}, "22:00", true},
		{Hours{"22:00", "07:00"}, "00:00", true},
		{Hours{"22:00", "07:00"}, "06:59", true},
		{Hours{"22:00", "07:00"}, "07:00", false},
		{Hours{"22:00", "00:00"}, "23:59", true},
		{Hours{"22:00", "00:00"}, "00:00", false},
	} {
		s := open(t, openTestDB(t))
		if err := s.Set(context.Background(), test.hours); err != nil {
			t.Fatalf("Set(%v) = %v", test.hours, err)
		}
		at, _ := time.Parse(layout, test.at)
		if got := s.Quiet(at); got != test.want {
			t.Errorf("%v at %s: Quiet() = %v, want %v", test.hours, test.at, got, test.want)
		}
	}
}

func TestTheHoursAreKeptOverARestart(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if got := open(t, db).Hours(); got != (Hours{}) {
		t.Errorf("Hours() at first = %v, want none", got)
	}
	for _, want := range []Hours{{"22:00", "07:00"}, {}} {
		if err := open(t, db).Set(ctx, want); err != nil {
			t.Fatalf("Set(%v) = %v", want, err)
		}
		if got := open(t, db).Hours(); got != want {
			t.Errorf("Hours() after a restart = %v, want %v", got, want)
		}
	}
}

func TestRefusesHoursThatAreNotValid(t *testing.T) {
	s := open(t, openTestDB(t))
	for _, hours := range []Hours{{"22:00", ""}, {"", "07:00"}, {"7:00", "09:00"}, {"24:00", "07:00"}, {"22:00", "22:00"}, {"ten", "07:00"}} {
		if err := s.Set(context.Background(), hours); err == nil {
			t.Errorf("Set(%v) = nil, want it refused", hours)
		}
	}
	if got := s.Hours(); got != (Hours{}) {
		t.Errorf("Hours() = %v, want none", got)
	}
}
