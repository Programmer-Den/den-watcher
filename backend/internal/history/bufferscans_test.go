package history

import (
	"context"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
)

func scanOf(id string) *metrics.NearbyWiFi {
	return &metrics.NearbyWiFi{AccessPoints: []metrics.NearbyAccessPoint{{ID: id, Box: id, SSID: "Den", SignalPercent: 60}}}
}

func TestBufferKeepsAScanEveryFiveMinutesAmongTheMinutes(t *testing.T) {
	ctx := context.Background()
	buffer := openTestBuffer(t, 24*time.Hour)
	start := time.Unix(1_800_000_000, 0)
	// A reading every 5 seconds for 12 minutes, and a minute kept each minute.
	for at := start; at.Before(start.Add(12 * time.Minute)); at = at.Add(RecentInterval) {
		buffer.AddWiFi(LocalDevice, at, scanOf("0123456789ab"))
		if at.Sub(start)%time.Minute == 0 {
			if err := buffer.Add(ctx, LocalDevice, at, map[string]float64{"cpu": 1}); err != nil {
				t.Fatal(err)
			}
		}
	}
	// None without the Wi-Fi add-on or with nothing in range.
	buffer.AddWiFi(LocalDevice, start.Add(20*time.Minute), nil)
	buffer.AddWiFi(LocalDevice, start.Add(25*time.Minute), &metrics.NearbyWiFi{})

	minutes, _, err := buffer.Since(ctx, hub, start.Add(-time.Second), 6, 100)
	if err != nil {
		t.Fatal(err)
	}
	scans, err := buffer.ScansAmong(ctx, start.Add(-time.Second), minutes)
	if err != nil || len(scans) != 2 || scans[0].Time != start.Unix() || scans[1].Time != start.Add(ScanEvery).Unix() || scans[0].AccessPoints[0].ID != "0123456789ab" {
		t.Fatalf("ScansAmong() the first 6 minutes = %+v, %v; want the scans at 0 and 5 minutes", scans, err)
	}
	// The next answer has the rest, and none after its last minute.
	last := time.Unix(minutes[len(minutes)-1].Time, 0)
	minutes, _, err = buffer.Since(ctx, hub, last, 100, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if scans, err = buffer.ScansAmong(ctx, last, minutes); err != nil || len(scans) != 1 || scans[0].Time != start.Add(2*ScanEvery).Unix() {
		t.Errorf("ScansAmong() the rest = %+v, %v; want the scan at 10 minutes", scans, err)
	}
	if scans, err = buffer.ScansAmong(ctx, last, nil); err != nil || scans != nil {
		t.Errorf("ScansAmong() without minutes = %+v, %v; want none", scans, err)
	}
	// Once the hub has every minute, the scans are deleted with them.
	end := time.Unix(minutes[len(minutes)-1].Time, 0)
	if _, _, err := buffer.Since(ctx, hub, end, 100, 1000); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := buffer.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM buffer_scans`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d scans left once the hub has every minute, %v; want none", left, err)
	}
}

func TestBufferForgetsScansOlderThanItsSpan(t *testing.T) {
	ctx := context.Background()
	buffer := openTestBuffer(t, time.Hour)
	start := time.Unix(1_800_000_000, 0)
	buffer.AddWiFi(LocalDevice, start, scanOf("0123456789ab"))
	if err := buffer.Add(ctx, LocalDevice, start.Add(2*time.Hour), map[string]float64{"cpu": 1}); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := buffer.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM buffer_scans`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d scans left older than the span, %v; want none", left, err)
	}
}
