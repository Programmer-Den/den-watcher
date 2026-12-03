package hub

import (
	"context"
	"encoding/hex"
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
	if err := f.keepScans(ctx, answer, now.Unix()-120, now); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		at   int64
		want bool
	}{{now.Unix() - 900 + 30, false}, {now.Unix() - 300 + 30, true}, {now.Unix() - 60 + 30, false}} {
		got, err := store.PhoneScanNear(ctx, "laptop", time.Unix(c.at, 0), 0)
		if err != nil || (got != nil) != c.want {
			t.Errorf("scan at %d on the hub's clock = %+v, %v; want kept %v", c.at, got, err, c.want)
		}
	}

	// A server's are not kept: it does not move.
	pc = false
	f.device = "server"
	if err := f.keepScans(ctx, answer, now.Unix()-120, now); err != nil {
		t.Fatal(err)
	}
	if got, err := store.PhoneScanNear(ctx, "server", time.Unix(now.Unix()-270, 0), 0); err != nil || got != nil {
		t.Errorf("a server's scan = %+v, %v; want none kept", got, err)
	}
}

func TestADevicePushWithTooManyScansIsRefused(t *testing.T) {
	h := openTestHub(t, openTestStore(t), nil)
	push := MinutesAnswer{Now: time.Now().Unix(), WiFi: make([]history.NearbyScan, history.ScansPerAnswer+1)}
	if _, err := h.ReceiveDevice(context.Background(), "7KQMX2RP", hex.EncodeToString(deviceKey(h.phoneSecret, "7KQMX2RP")), push, time.Now()); err != ErrDevicePushTooLarge {
		t.Errorf("ReceiveDevice() with %d scans = %v, want %v", len(push.WiFi), err, ErrDevicePushTooLarge)
	}
}
