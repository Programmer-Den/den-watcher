package hub

import (
	"context"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
)

// A scan is matched to a survey point by the hub's clock, however far off the
// phone's is, also by less than the clock jitter the minutes allow.
func TestASurveyPointIsMatchedByTheHubsClock(t *testing.T) {
	dbm := -50.0
	found := func(ssid string) []metrics.NearbyAccessPoint {
		return []metrics.NearbyAccessPoint{{ID: "0000000000aa", Box: "0000000000bb", SSID: ssid, SignalPercent: 100, SignalDBm: &dbm}}
	}
	for name, off := range map[string]time.Duration{
		"right": 0, "an hour behind": -time.Hour, "a day ahead": 24 * time.Hour,
		"a little behind": -8 * time.Second, "a little ahead": 8 * time.Second,
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store := openTestStore(t)
			h := openTestHub(t, store, nil)
			if _, err := h.AddPhone(ctx, "Pixel", "7KQM-X2RP"); err != nil {
				t.Fatal(err)
			}
			floor, err := store.AddSurveyFloor(ctx, "Ground", nil)
			if err != nil {
				t.Fatal(err)
			}
			// Tapped 30 seconds ago, with a scan 5 seconds before it and one 20 after.
			now := time.Now()
			if _, err := store.AddSurveyPoint(ctx, floor, 1, 1, "pixel", now.Add(-30*time.Second)); err != nil {
				t.Fatal(err)
			}
			// A push before, with the right time, which the minutes' offset is
			// kept from while the clock moves by less than maxClockJitter, and
			// one with the phone's time now, so the offset is sure.
			phoneNow := now.Add(off)
			for _, push := range []Push{{Now: now.Unix()}, {Now: phoneNow.Unix()}, {
				Now: phoneNow.Unix(), SurveySince: phoneNow.Add(-time.Minute).Unix(), WiFi: []history.NearbyScan{
					{Time: phoneNow.Add(-10 * time.Second).Unix(), AccessPoints: found("after")},
					{Time: phoneNow.Add(-35 * time.Second).Unix(), AccessPoints: found("before")},
				},
			}} {
				if _, err := h.Receive(ctx, "7KQM-X2RP", push); err != nil {
					t.Fatal(err)
				}
			}
			floors, err := store.Survey(ctx, now)
			if err != nil {
				t.Fatal(err)
			}
			if p := floors[0].Points[0]; len(p.Networks) != 1 || p.Networks[0].SSID != "after" || p.Networks[0].Box != "0000000000bb" {
				t.Errorf("point = %+v, want the scan made after the tap", p)
			}
		})
	}
}

// Only a scan of a running survey is matched, and only once the phone's clock
// is sure: a later one then still can be.
func TestOnlyASureScanOfASurveyIsMatched(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	h := openTestHub(t, store, nil)
	if _, err := h.AddPhone(ctx, "Pixel", "7KQM-X2RP"); err != nil {
		t.Fatal(err)
	}
	floor, err := store.AddSurveyFloor(ctx, "Ground", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := store.AddSurveyPoint(ctx, floor, 1, 1, "pixel", now.Add(-50*time.Second)); err != nil {
		t.Fatal(err)
	}
	dbm := -50.0
	for _, push := range []struct {
		name         string
		since, scan  time.Duration // before now; since 0 is no survey
		wantNetworks int
	}{
		{"the first push", time.Minute, 40 * time.Second, 0},
		{"no survey", 0, 30 * time.Second, 0},
		{"a scan before the survey", 15 * time.Second, 20 * time.Second, 0},
		{"a scan of the survey", 15 * time.Second, 10 * time.Second, 1},
	} {
		sent := Push{Now: now.Unix(), WiFi: []history.NearbyScan{{
			Time:         now.Add(-push.scan).Unix(),
			AccessPoints: []metrics.NearbyAccessPoint{{ID: "0000000000aa", Box: "0000000000bb", SignalDBm: &dbm}},
		}}}
		if push.since > 0 {
			sent.SurveySince = now.Add(-push.since).Unix()
		}
		if _, err := h.Receive(ctx, "7KQM-X2RP", sent); err != nil {
			t.Fatal(err)
		}
		floors, err := store.Survey(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(floors[0].Points[0].Networks); got != push.wantNetworks {
			t.Fatalf("%s: the point has %d networks, want %d", push.name, got, push.wantNetworks)
		}
	}
}

func TestTheClockOffsetIsTheOneOfTheFastestPush(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	p := &phone{}
	for _, push := range []struct {
		name               string
		sent, took, behind time.Duration // behind is how far the phone's clock is
		want               time.Duration
		sure               bool
	}{
		{"the first push", 0, 4 * time.Second, time.Hour, time.Hour + 4*time.Second, false},
		{"a faster one", 30 * time.Second, time.Second, time.Hour, time.Hour + time.Second, true},
		{"a slow one", time.Minute, 18 * time.Second, time.Hour, time.Hour + time.Second, true},
		{"one later", 6 * time.Minute, 3 * time.Second, time.Hour, time.Hour + time.Second, true},
		{"a slow one once the fastest is old", 11 * time.Minute, 12 * time.Second, time.Hour, time.Hour + 3*time.Second, true},
		{"after a long time", time.Hour, 2 * time.Second, time.Hour, time.Hour + 2*time.Second, false},
		{"the clock set right", time.Hour + time.Minute, 0, 0, 0, false},
		{"the clock set back", time.Hour + 2*time.Minute, 0, time.Minute, time.Minute, false},
	} {
		sent := start.Add(push.sent)
		if got, sure := p.clockOffset(sent.Add(-push.behind).Unix(), sent.Add(push.took)); got != push.want || sure != push.sure {
			t.Errorf("%s: %v, sure %t, want %v, %t", push.name, got, sure, push.want, push.sure)
		}
	}
}
