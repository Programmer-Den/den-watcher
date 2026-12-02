package program

import (
	"context"
	"slices"
	"sync"

	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
	"github.com/Programmer-Den/den-watcher/backend/internal/netcheck"
)

// internetTargets are the targets of the internet check on a hub: those
// chosen on its page, or without a choice the ones of INTERNET_CHECK, or the
// ones a hub that collects from it tells. The hub checks its own connection
// with them and tells every device it collects from, so what its page shows
// is what it and its devices check.
type internetTargets struct {
	store *netcheck.Store
	hub   *hub.Hub
	// check is the hub's own check; nil when INTERNET_CHECK turns it off.
	check *metrics.InternetCheck
	// base are the targets without a choice, and baseFixed is set when
	// INTERNET_CHECK named them, so another hub's do not replace them.
	base      []string
	baseFixed bool

	mu sync.Mutex
	// chosen are the targets chosen on the page; none without a choice.
	chosen []string
	// followed are the targets the hub that collects from this one tells;
	// none before it told any.
	followed []string
}

// start applies the targets chosen before, if any.
func (t *internetTargets) start(ctx context.Context) error {
	chosen, err := t.store.Read(ctx)
	if err != nil {
		return err
	}
	t.apply(chosen)
	return nil
}

// apply checks with chosen, or the defaults without.
func (t *internetTargets) apply(chosen []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.chosen = slices.Clone(chosen)
	t.applyLocked()
}

// applyLocked checks with the targets chosen, or the defaults without. The
// caller holds mu.
func (t *internetTargets) applyLocked() {
	targets := t.chosen
	if len(targets) == 0 {
		targets = t.defaultsLocked()
	}
	t.hub.SetInternetTargets(targets)
	if t.check != nil {
		// Fixed, as following another hub is done here, so the hub tells its
		// devices what it checks itself.
		t.check.SetTargets(targets, true)
	}
}

// defaultsLocked returns the targets without a choice: the ones the hub that
// collects from this one tells, unless INTERNET_CHECK named some. The caller
// holds mu.
func (t *internetTargets) defaultsLocked() []string {
	if !t.baseFixed && len(t.followed) > 0 {
		return slices.Clone(t.followed)
	}
	return slices.Clone(t.base)
}

// FollowHub takes the targets the hub that collects from this one tells, as
// a comma-separated list, unless INTERNET_CHECK named this hub's own; they
// are checked while none are chosen on the page. A list that cannot be read
// is ignored.
func (t *internetTargets) FollowHub(value string) {
	if t.baseFixed {
		return
	}
	targets, err := metrics.ParseInternetTargets(value)
	if err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if slices.Equal(t.followed, targets) {
		return
	}
	t.followed = targets
	t.applyLocked()
}

func (t *internetTargets) Read(ctx context.Context) ([]string, bool, error) {
	chosen, err := t.store.Read(ctx)
	if err != nil {
		return nil, false, err
	}
	if len(chosen) > 0 {
		return chosen, true, nil
	}
	return t.Defaults(), false, nil
}

// Defaults returns the targets checked without a choice.
func (t *internetTargets) Defaults() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.defaultsLocked()
}

func (t *internetTargets) Write(ctx context.Context, targets []string) error {
	if err := t.store.Write(ctx, targets); err != nil {
		return err
	}
	t.apply(targets)
	return nil
}
