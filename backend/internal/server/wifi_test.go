package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
)

// fakeWiFi returns the same history and keeps the range it was asked for.
type fakeWiFi struct {
	from, to time.Time
	step     time.Duration
}

func (f *fakeWiFi) WiFi(_ context.Context, from, to time.Time, step time.Duration) (history.WiFiHistory, error) {
	f.from, f.to, f.step = from, to, step
	return history.WiFiHistory{StepSeconds: 3600, Devices: []history.WiFiDevice{}, AccessPoints: []history.WiFiAccessPoint{{ID: "0000000000aa", SSID: "Den"}}}, nil
}

// fakeRouters tells that one box is a device.
type fakeRouters struct{}

func (fakeRouters) RouterBoxes(context.Context) (map[string]string, error) {
	return map[string]string{"0000000000bb": "living-room"}, nil
}

func TestServesWhatTheWiFiSawWithinTheRetention(t *testing.T) {
	source := &fakeWiFi{}
	handler := New(Site{Devices: DeviceList(device(fakeCollector{}, nil)), Files: site, WiFi: source, Routers: fakeRouters{}, Retention: 7 * 24 * time.Hour})
	now := time.Now()
	rec := get(handler, "/api/wifi?from=0&to="+strconv.FormatInt(now.Unix(), 10), "192.168.1.20:5000")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var got wifiResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.AccessPoints) != 1 || got.AccessPoints[0].SSID != "Den" || got.StepSeconds != 3600 || got.Routers["0000000000bb"] != "living-room" {
		t.Errorf("body = %+v", got)
	}
	if want := now.Add(-7 * 24 * time.Hour).Unix(); got.From < want-5 || source.from.Unix() != got.From {
		t.Errorf("from = %d, want it moved to the start of the retention, %d", got.From, want)
	}
	if source.step != source.to.Sub(source.from)/maxWiFiSteps {
		t.Errorf("step = %v, want the range in %d steps", source.step, maxWiFiSteps)
	}

	if rec := get(handler, "/api/wifi?from=5&to=1", "192.168.1.20:5000"); rec.Code != http.StatusBadRequest {
		t.Errorf("status of a range that ends before it starts = %d, want 400", rec.Code)
	}
}

func TestLeavesOutTheWiFiWithoutAHistory(t *testing.T) {
	handler := New(Site{Devices: DeviceList(device(fakeCollector{}, nil)), Files: site})
	if rec := get(handler, "/api/wifi?from=0&to=1", "192.168.1.20:5000"); rec.Code != http.StatusNotFound {
		t.Errorf("status of GET /api/wifi without a history = %d, want 404", rec.Code)
	}
}

// sightedWiFi returns what the hub, a server and a phone saw, the phone also
// an access point away from home.
type sightedWiFi struct{}

func (sightedWiFi) WiFi(context.Context, time.Time, time.Time, time.Duration) (history.WiFiHistory, error) {
	seen := func(device string, at int64) history.WiFiSighting {
		return history.WiFiSighting{Device: device, Points: []history.WiFiPoint{{Time: at, Seen: 1}}}
	}
	return history.WiFiHistory{
		StepSeconds: 3600,
		Devices:     []history.WiFiDevice{{Device: "local"}, {Device: "nas"}, {Device: "pixel"}},
		AccessPoints: []history.WiFiAccessPoint{
			{ID: "0000000000aa", SSID: "Den", FirstSeen: 3600, LastSeen: 10800, SeenBy: []history.WiFiSighting{seen("nas", 7200), seen("pixel", 3600), seen("local", 10800)}},
			{ID: "0000000000cc", SSID: "Gym", FirstSeen: 3600, LastSeen: 3600, SeenBy: []history.WiFiSighting{seen("pixel", 3600)}},
		},
	}, nil
}

func TestLockedLocationsLeaveThePhonesOutOfTheWiFi(t *testing.T) {
	lock := &fakeLocationLock{locked: true}
	devices := append(device(fakeCollector{}, nil),
		Device{ID: "nas", Kind: hub.KindServer, Metrics: fakeCollector{}},
		Device{ID: "pixel", Kind: hub.KindPhone, Metrics: fakeCollector{}})
	handler := New(Site{Devices: DeviceList(devices), Files: site, WiFi: sightedWiFi{}, LocationLock: lock, Retention: 7 * 24 * time.Hour})
	read := func(cookie *http.Cookie) wifiResponse {
		t.Helper()
		rec := sendWithCookie(handler, http.MethodGet, "/api/wifi?from=0&to="+strconv.FormatInt(time.Now().Unix(), 10), "", cookie)
		var got wifiResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
		}
		return got
	}

	got := read(nil)
	if len(got.Devices) != 2 || got.Devices[1].Device != "nas" {
		t.Errorf("devices while locked = %+v, want the hub and the server", got.Devices)
	}
	if len(got.AccessPoints) != 1 || len(got.AccessPoints[0].SeenBy) != 2 || got.AccessPoints[0].FirstSeen != 7200 || got.AccessPoints[0].LastSeen != 10800 {
		t.Errorf("access points while locked = %+v, want Den seen by the hub and the server only, from 7200", got.AccessPoints)
	}

	token, _ := lock.NewSession(context.Background())
	if got := read(&http.Cookie{Name: locationCookie, Value: token, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}); len(got.Devices) != 3 || len(got.AccessPoints) != 2 {
		t.Errorf("with a session = %+v, want every device and access point", got)
	}
}
