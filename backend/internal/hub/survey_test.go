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
			// A push before, with the right time, which the offset is kept from
			// while the clock moves by less than maxClockJitter.
			if _, err := h.Receive(ctx, "7KQM-X2RP", Push{Now: now.Unix()}); err != nil {
				t.Fatal(err)
			}
			phoneNow := now.Add(off)
			if _, err := h.Receive(ctx, "7KQM-X2RP", Push{Now: phoneNow.Unix(), WiFi: []history.NearbyScan{
				{Time: phoneNow.Add(-10 * time.Second).Unix(), AccessPoints: found("after")},
				{Time: phoneNow.Add(-35 * time.Second).Unix(), AccessPoints: found("before")},
			}}); err != nil {
				t.Fatal(err)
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
