package history

import (
	"context"
	"path/filepath"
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
	scans, kept, cut, err := buffer.scansAmong(ctx, start.Add(-time.Second), minutes)
	if err != nil || cut || len(kept) != len(minutes) || len(scans) != 2 || scans[0].Time != start.Unix() || scans[1].Time != start.Add(ScanEvery).Unix() || scans[0].AccessPoints[0].ID != "0123456789ab" {
		t.Fatalf("ScansAmong() the first 6 minutes = %+v, %v; want the scans at 0 and 5 minutes", scans, err)
	}
	// The next answer has the rest, and none after its last minute.
	last := time.Unix(minutes[len(minutes)-1].Time, 0)
	minutes, _, err = buffer.Since(ctx, hub, last, 100, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if scans, _, _, err = buffer.scansAmong(ctx, last, minutes); err != nil || len(scans) != 1 || scans[0].Time != start.Add(2*ScanEvery).Unix() {
		t.Errorf("ScansAmong() the rest = %+v, %v; want the scan at 10 minutes", scans, err)
	}
	if scans, _, _, err = buffer.scansAmong(ctx, last, nil); err != nil || scans != nil {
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

func TestTooManyScansEndTheMinutesBeforeTheFirstLeftOut(t *testing.T) {
	ctx := context.Background()
	buffer := openTestBuffer(t, 24*time.Hour)
	start := time.Unix(1_800_000_000, 0)
	// A scan and a minute every 5 minutes for over two hours.
	for i := range 40 {
		at := start.Add(time.Duration(i) * ScanEvery)
		buffer.AddWiFi(LocalDevice, at, scanOf("0123456789ab"))
		if err := buffer.Add(ctx, LocalDevice, at.Add(time.Second), map[string]float64{"cpu": 1}); err != nil {
			t.Fatal(err)
		}
	}
	minutes, _, err := buffer.Since(ctx, hub, start.Add(-time.Second), 100, 1000)
	if err != nil {
		t.Fatal(err)
	}
	scans, kept, cut, err := buffer.scansAmong(ctx, start.Add(-time.Second), minutes)
	if err != nil || !cut || len(scans) != ScansPerAnswer || len(kept) != ScansPerAnswer || kept[len(kept)-1].Time < scans[len(scans)-1].Time {
		t.Fatalf("ScansAmong() = %d scans, %d minutes, cut %v, %v; want %d of each, cut", len(scans), len(kept), cut, err, ScansPerAnswer)
	}
	// The rest follow with the next answer.
	after := time.Unix(kept[len(kept)-1].Time, 0)
	minutes, _, err = buffer.Since(ctx, hub, after, 100, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if scans, _, cut, err = buffer.scansAmong(ctx, after, minutes); err != nil || cut || len(scans) != 40-ScansPerAnswer {
		t.Errorf("ScansAmong() the rest = %d scans, cut %v, %v; want %d", len(scans), cut, err, 40-ScansPerAnswer)
	}
}

func TestARestartKeepsNoExtraScan(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "buffer.db")
	start := time.Unix(1_800_000_000, 0)
	for i := range 2 {
		buffer, err := OpenBuffer(ctx, path, 24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		buffer.AddWiFi(LocalDevice, start.Add(time.Duration(i)*time.Minute), scanOf("0123456789ab"))
		_ = buffer.Close()
	}
	buffer := openBufferAt(t, path)
	var n int
	if err := buffer.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM buffer_scans`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d scans kept after a restart a minute later, %v; want 1", n, err)
	}
}

func TestALaptopsScansAreKeptApartAndDeletedWithIt(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	at := time.Unix(1_800_000_000, 0)
	found := []FoundScan{{At: at, Found: scanOf("0123456789ab").AccessPoints}, {At: at.Add(time.Hour), Found: scanOf("0123456789ab").AccessPoints}}
	for _, device := range []string{"laptop", "other"} {
		if err := store.AddDeviceScans(ctx, device, found); err != nil {
			t.Fatal(err)
		}
	}
	count := func(table, device string) int {
		var n int
		if err := store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE device = ?`, device).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count("phone_scans", "laptop"); n != 0 {
		t.Errorf("%d of the laptop's scans among the phones', want none", n)
	}
	if _, err := store.DeletePhoneDataBefore(ctx, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := count("device_scans", "laptop"); n != 1 {
		t.Errorf("%d scans left after the retention, want the newer one", n)
	}
	// At the latest with its history.
	if err := store.AddDeviceScans(ctx, "laptop", found[:1]); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeleteBefore(ctx, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := count("device_scans", "laptop"); n != 1 {
		t.Errorf("%d scans left after the history's retention, want the newer one", n)
	}
	if err := store.DeleteDevice(ctx, "laptop"); err != nil {
		t.Fatal(err)
	}
	if laptop, other := count("device_scans", "laptop"), count("device_scans", "other"); laptop != 0 || other != 1 {
		t.Errorf("after deleting the laptop, %d of its scans and %d of the other's left; want 0 and 1", laptop, other)
	}
}

func TestScansBeforeTheFirstMinuteAreSpreadNotLost(t *testing.T) {
	ctx := context.Background()
	buffer := openTestBuffer(t, 24*time.Hour)
	start := time.Unix(1_800_000_000, 0)
	// Scans for 5 hours without a minute, as while the minutes failed.
	for i := range 60 {
		buffer.AddWiFi(LocalDevice, start.Add(time.Duration(i)*ScanEvery), scanOf("0123456789ab"))
	}
	for i := range 2 {
		if err := buffer.Add(ctx, LocalDevice, start.Add(5*time.Hour+time.Duration(i)*time.Minute), map[string]float64{"cpu": 1}); err != nil {
			t.Fatal(err)
		}
	}
	minutes, _, err := buffer.Since(ctx, hub, start.Add(-time.Second), 100, 1000)
	if err != nil {
		t.Fatal(err)
	}
	scans, kept, more, err := buffer.scansAmong(ctx, start.Add(-time.Second), minutes)
	if err != nil || len(scans) != ScansPerAnswer || len(kept) != 1 || !more || scans[0].Time != start.Unix() || scans[ScansPerAnswer-1].Time < start.Add(4*time.Hour).Unix() {
		t.Errorf("ScansAmong() = %d scans from %d to %d, %d minutes, more %v, %v; want %d spread over the 5 hours, the first minute and more",
			len(scans), scans[0].Time, scans[len(scans)-1].Time, len(kept), more, err, ScansPerAnswer)
	}
}

func TestMinutesEndedByTheScansAreNotNotedAsHandedOut(t *testing.T) {
	ctx := context.Background()
	buffer := openTestBuffer(t, 24*time.Hour)
	start := time.Unix(1_800_000_000, 0)
	for i := range 40 {
		at := start.Add(time.Duration(i) * ScanEvery)
		buffer.AddWiFi(LocalDevice, at, scanOf("0123456789ab"))
		if err := buffer.Add(ctx, LocalDevice, at.Add(time.Second), map[string]float64{"cpu": 1}); err != nil {
			t.Fatal(err)
		}
	}
	minutes, scans, more, err := buffer.SinceWithScans(ctx, hub, start.Add(-time.Second), 100, 1000)
	if err != nil || !more || len(scans) != ScansPerAnswer || len(minutes) != ScansPerAnswer {
		t.Fatalf("SinceWithScans() = %d minutes, %d scans, more %v, %v; want %d each and more", len(minutes), len(scans), more, err, ScansPerAnswer)
	}
	var sent int64
	if err := buffer.DB().QueryRowContext(ctx, `SELECT sent FROM buffer_hubs WHERE hub = ?`, hub).Scan(&sent); err != nil || sent != minutes[len(minutes)-1].Time {
		t.Errorf("noted as handed out up to %d, %v; want the last minute of the answer, %d", sent, err, minutes[len(minutes)-1].Time)
	}
}

func TestTheAnswerNeverEndsBeforeAMinuteTheHubStores(t *testing.T) {
	ctx := context.Background()
	buffer := openTestBuffer(t, 24*time.Hour)
	start := time.Unix(1_800_000_000, 0)
	// A minute just after the time the hub asks after, which it skips, then
	// scans for 5 hours without a minute.
	if err := buffer.Add(ctx, LocalDevice, start, map[string]float64{"cpu": 1}); err != nil {
		t.Fatal(err)
	}
	for i := range 60 {
		buffer.AddWiFi(LocalDevice, start.Add(time.Duration(i+1)*ScanEvery), scanOf("0123456789ab"))
	}
	for i := range 2 {
		if err := buffer.Add(ctx, LocalDevice, start.Add(6*time.Hour+time.Duration(i)*time.Minute), map[string]float64{"cpu": 1}); err != nil {
			t.Fatal(err)
		}
	}
	after := start.Add(-10 * time.Second)
	minutes, scans, more, err := buffer.SinceWithScans(ctx, hub, after, 100, 1000)
	if err != nil || len(minutes) != 2 || !more || len(scans) != ScansPerAnswer {
		t.Errorf("SinceWithScans() = %d minutes, %d scans, more %v, %v; want up to the first minute past half a minute, %d scans and more", len(minutes), len(scans), more, err, ScansPerAnswer)
	}
}
