package history

import (
	"context"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
)

func TestDeviceWayPlacesALaptopByAPhoneNearbyOrByTheTownMap(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	hour := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	lat := func(step int) float64 { return 53.5755 + float64(step)*100/metersPerDegree }
	// The pixel walks north, 100 m a step, scanning a minute after each point.
	heard := [][]metrics.NearbyAccessPoint{
		{ap("a", 90), ap("b", 30)},
		{ap("a", 30), ap("b", 90), ap("c", 30)},
		{ap("b", 30), ap("c", 90)},
	}
	for step, found := range heard {
		at := hour.Add(time.Duration(step) * 10 * time.Minute)
		if err := store.AddRoutePoints(ctx, "pixel", []RoutePoint{routePoint(at, lat(step), 9.953, 12)}); err != nil {
			t.Fatal(err)
		}
		if err := store.AddPhoneScans(ctx, "pixel", []FoundScan{{At: at.Add(time.Minute), Found: found}}); err != nil {
			t.Fatal(err)
		}
	}
	// The laptop is with the pixel at the second point, hears b and c later
	// without a phone nearby, and then only networks nobody placed.
	if err := store.AddDeviceScans(ctx, "laptop", []FoundScan{
		{At: hour.Add(13 * time.Minute), Found: []metrics.NearbyAccessPoint{ap("a", 30), ap("b", 90), ap("c", 30)}},
		{At: hour.Add(2 * time.Hour), Found: []metrics.NearbyAccessPoint{ap("b", 50), ap("c", 50)}},
		{At: hour.Add(3 * time.Hour), Found: []metrics.NearbyAccessPoint{ap("new", 50)}},
	}); err != nil {
		t.Fatal(err)
	}

	way, err := store.DeviceWay(ctx, "laptop", hour, hour.Add(4*time.Hour))
	if err != nil || len(way) != 3 {
		t.Fatalf("DeviceWay() = %+v, %v; want 3 points", way, err)
	}
	if p := way[0]; p.By != PlacedByPhone || p.Phone != "pixel" || p.Alike != 100 || p.Lat != round6(lat(1)) || p.Meters != 15 {
		t.Errorf("with the pixel nearby = %+v, want at its GPS position, 100 %% alike", p)
	}
	if p := way[1]; p.By != PlacedByWiFi || p.Known != 2 || distanceMeters(p.Lat, p.Lon, (lat(1)+lat(2))/2, 9.953) > 60 {
		t.Errorf("without a phone = %+v, want between b and c by the town map", p)
	}
	if p := way[2]; p.By != "" || p.Known != 0 || p.Lat != 0 {
		t.Errorf("hearing nothing placed = %+v, want a gap", p)
	}
	if other, err := store.DeviceWay(ctx, "other", hour, hour.Add(4*time.Hour)); err != nil || len(other) != 0 {
		t.Errorf("DeviceWay() of a device without scans = %+v, %v; want none", other, err)
	}
}

func TestAPhoneNearbyHearingOtherNetworksDoesNotPlaceTheLaptop(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	at := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	if err := store.AddRoutePoints(ctx, "pixel", []RoutePoint{routePoint(at, 53.5755, 9.953, 12)}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddPhoneScans(ctx, "pixel", []FoundScan{{At: at, Found: []metrics.NearbyAccessPoint{ap("a", 90), ap("b", 50), ap("c", 50)}}}); err != nil {
		t.Fatal(err)
	}
	// Only one of four alike, as a phone in the next street.
	if err := store.AddDeviceScans(ctx, "laptop", []FoundScan{{At: at.Add(time.Minute), Found: []metrics.NearbyAccessPoint{ap("a", 20), ap("x", 90)}}}); err != nil {
		t.Fatal(err)
	}
	way, err := store.DeviceWay(ctx, "laptop", at, at.Add(time.Hour))
	if err != nil || len(way) != 1 || way[0].By == PlacedByPhone {
		t.Errorf("DeviceWay() = %+v, %v; want not placed by the phone", way, err)
	}
}

func TestTheClosestPhoneInTimeOfTheEquallyAlikePlacesTheLaptop(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	at := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	found := []metrics.NearbyAccessPoint{ap("a", 90), ap("b", 50)}
	for _, c := range []struct {
		phone string
		apart time.Duration
		lat   float64
	}{{"far", -4 * time.Minute, 53.50}, {"close", time.Minute, 53.60}, {"outside", -PhoneNearby - time.Second, 53.70}} {
		if err := store.AddRoutePoints(ctx, c.phone, []RoutePoint{routePoint(at.Add(c.apart), c.lat, 9.953, 12)}); err != nil {
			t.Fatal(err)
		}
		if err := store.AddPhoneScans(ctx, c.phone, []FoundScan{{At: at.Add(c.apart), Found: found}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.AddDeviceScans(ctx, "laptop", []FoundScan{{At: at, Found: found}}); err != nil {
		t.Fatal(err)
	}
	way, err := store.DeviceWay(ctx, "laptop", at.Add(-time.Hour), at.Add(time.Hour))
	if err != nil || len(way) != 1 || way[0].Phone != "close" || way[0].Lat != 53.6 {
		t.Errorf("DeviceWay() = %+v, %v; want placed by the phone closest in time", way, err)
	}
	// One just outside the window is no phone nearby.
	way, err = store.DeviceWay(ctx, "laptop", at.Add(-time.Hour), at.Add(time.Hour))
	if err != nil || way[0].Phone == "outside" {
		t.Errorf("DeviceWay() = %+v, %v; want the phone outside the window left out", way, err)
	}
}
