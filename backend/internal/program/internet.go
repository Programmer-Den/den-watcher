package program

import (
	"context"
	"slices"

	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
	"github.com/Programmer-Den/den-watcher/backend/internal/netcheck"
)

// internetTargets are the targets of the internet check on a hub: those
// chosen on its page, or without a choice the ones of INTERNET_CHECK. The
// hub checks its own connection with them and tells every device it
// collects from.
type internetTargets struct {
	store *netcheck.Store
	hub   *hub.Hub
	// check is the hub's own check; nil when INTERNET_CHECK turns it off.
	check *metrics.InternetCheck
	// base are the targets without a choice, and baseFixed is set when
	// INTERNET_CHECK named them.
	base      []string
	baseFixed bool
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

// apply checks with chosen, or the base targets without.
func (t *internetTargets) apply(chosen []string) {
	targets, fixed := t.base, t.baseFixed
	if len(chosen) > 0 {
		// Chosen on this hub's page, so another hub's do not replace them.
		targets, fixed = chosen, true
	}
	t.hub.SetInternetTargets(targets)
	if t.check != nil {
		t.check.SetTargets(targets, fixed)
	}
}

func (t *internetTargets) Read(ctx context.Context) ([]string, bool, error) {
	chosen, err := t.store.Read(ctx)
	if err != nil {
		return nil, false, err
	}
	if len(chosen) > 0 {
		return chosen, true, nil
	}
	return slices.Clone(t.base), false, nil
}

func (t *internetTargets) Write(ctx context.Context, targets []string) error {
	if err := t.store.Write(ctx, targets); err != nil {
		return err
	}
	t.apply(targets)
	return nil
}
