package hub

import (
	"context"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
)

func TestAPCsScansAmongItsMinutesAreKept(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	now := time.Unix(1_800_000_000, 0)
	pc := true
	f := &fetcher{store: store, device: "laptop", after: now.Unix() - 600, offset: 30, scans: func() bool { return pc }}
	scan := func(at int64) history.NearbyScan {
		return history.NearbyScan{Time: at, AccessPoints: []metrics.NearbyAccessPoint{{ID: "0123456789ab", Box: "0123456789ab", SSID: "Den", SignalPercent: 60}}}
	}
	answer := MinutesAnswer{Now: now.Unix(), WiFi: []history.NearbyScan{
		scan(now.Unix() - 900), // the hub has the minutes up to it already
		scan(now.Unix() - 300),
		scan(now.Unix() - 60), // after the last minute stored, so it comes again
	}}
	f.keepScans(ctx, answer, now.Unix()-120, now)
	for _, c := range []struct {
		at   int64
		want bool
	}{{now.Unix() - 900 + 30, false}, {now.Unix() - 300 + 30, true}, {now.Unix() - 60 + 30, false}} {
		if got := scanKept(t, store, "laptop", c.at); got != c.want {
			t.Errorf("scan at %d on the hub's clock kept = %v, want %v", c.at, got, c.want)
		}
	}

	// After a restart the hub gets them again, moved by a newly measured
	// offset, and keeps them once.
	again := &fetcher{store: store, device: "laptop", after: now.Unix() - 600, offset: 31, scans: func() bool { return true }}
	again.keepScans(ctx, answer, now.Unix()-120, now)
	var n int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM device_scans WHERE device = 'laptop'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d scans after the same came again, %v; want 1", n, err)
	}

	// A server's are not kept: it does not move.
	pc = false
	f.device = "server"
	f.keepScans(ctx, answer, now.Unix()-120, now)
	if scanKept(t, store, "server", now.Unix()-270) {
		t.Error("a server's scan was kept, want none")
	}
}

// scanKept reports whether the store has a scan of device at the time.
func scanKept(t *testing.T, store *history.Store, device string, at int64) bool {
	t.Helper()
	var kept bool
	if err := store.DB().QueryRow(`SELECT EXISTS (SELECT 1 FROM device_scans WHERE device = ? AND time = ?)`, device, at).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	return kept
}

func TestADevicePushWithTooManyScansIsRefused(t *testing.T) {
	h := openTestHub(t, openTestStore(t), nil)
	push := MinutesAnswer{Now: time.Now().Unix(), WiFi: make([]history.NearbyScan, history.ScansPerAnswer+1)}
	if _, err := h.ReceiveDevice(context.Background(), "7KQMX2RP", hex.EncodeToString(deviceKey(h.phoneSecret, "7KQMX2RP")), push, time.Now()); !errors.Is(err, ErrDevicePushTooLarge) {
		t.Errorf("ReceiveDevice() with %d scans = %v, want %v", len(push.WiFi), err, ErrDevicePushTooLarge)
	}
}
