package program

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
	"github.com/Programmer-Den/den-watcher/backend/internal/netcheck"
)

func newInternetTargets(t *testing.T, base []string, baseFixed bool) (*internetTargets, *hub.Hub, *metrics.InternetCheck) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "netcheck.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := netcheck.Open(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	h, check := &hub.Hub{}, metrics.NewInternetCheck(base, baseFixed)
	targets := &internetTargets{store: store, hub: h, check: check, base: base, baseFixed: baseFixed}
	if err := targets.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return targets, h, check
}

func TestAHubShowsAndTellsTheTargetsItFollows(t *testing.T) {
	ctx := context.Background()
	targets, h, check := newInternetTargets(t, metrics.DefaultInternetTargets, false)
	targets.FollowHub("example.org:443")
	want := []string{"example.org:443"}
	shown, chosen, _ := targets.Read(ctx)
	if !slices.Equal(shown, want) || chosen || !slices.Equal(targets.Defaults(), want) {
		t.Errorf("Read() = %v %v, Defaults() = %v; want %v followed", shown, chosen, targets.Defaults(), want)
	}
	if h.InternetTargets() != "example.org:443" || !slices.Equal(check.Targets(), want) {
		t.Errorf("tells %q, checks %v; want %v", h.InternetTargets(), check.Targets(), want)
	}

	// A choice on the page wins, and going back to the defaults follows again.
	_ = targets.Write(ctx, []string{"example.net:443"})
	targets.FollowHub("example.com:443")
	if got := check.Targets(); !slices.Equal(got, []string{"example.net:443"}) {
		t.Errorf("checks %v after a choice, want the chosen one", got)
	}
	_ = targets.Write(ctx, nil)
	if got := check.Targets(); !slices.Equal(got, []string{"example.com:443"}) || h.InternetTargets() != "example.com:443" {
		t.Errorf("checks %v, tells %q after the defaults; want the followed one", got, h.InternetTargets())
	}
}

func TestAHubWithItsOwnTargetsFollowsNone(t *testing.T) {
	own := []string{"example.org:443"}
	targets, h, check := newInternetTargets(t, own, true)
	targets.FollowHub("example.com:443")
	if !slices.Equal(check.Targets(), own) || h.InternetTargets() != "example.org:443" || !slices.Equal(targets.Defaults(), own) {
		t.Errorf("checks %v, tells %q, defaults %v; want INTERNET_CHECK's %v", check.Targets(), h.InternetTargets(), targets.Defaults(), own)
	}
}
