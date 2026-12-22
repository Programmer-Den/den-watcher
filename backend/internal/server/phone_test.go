package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/alerts"
	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

func TestAddAPhone(t *testing.T) {
	devices := &fakeHub{}
	handler := newChangeHandler(devices, &fakePassword{password: "correct horse"})

	add := send(handler, http.MethodPost, "/api/phones", `{"name":"Pixel","code":"7kqm-x2rp","password":"correct horse"}`)
	wrong := send(handler, http.MethodPost, "/api/phones", `{"name":"Pixel","code":"7KQM-X2RP","password":"wrong"}`)

	if add.Code != http.StatusCreated {
		t.Fatalf("add = %d, want 201: %s", add.Code, add.Body)
	}
	if body := add.Body.String(); !strings.Contains(body, `"kind":"phone","removable":true`) || strings.Contains(body, `"address"`) {
		t.Errorf("body = %s, want a phone without an address", body)
	}
	if wrong.Code != http.StatusForbidden {
		t.Errorf("add with a wrong password = %d, want 403", wrong.Code)
	}
	if len(devices.codes) != 1 || devices.codes[0] != "pixel=7kqm-x2rp" {
		t.Errorf("codes = %q, want the one phone added with its code as given", devices.codes)
	}

	devices.err = &hub.InputError{Problem: hub.ProblemPairingTaken, Message: "taken"}
	if taken := send(handler, http.MethodPost, "/api/phones", `{"name":"Galaxy","code":"7KQM-X2RP","password":"correct horse"}`); taken.Code != http.StatusConflict {
		t.Errorf("add with a code another phone has = %d, want 409", taken.Code)
	}
}

func push(handler http.Handler, code, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, hub.PhoneMinutesPath, strings.NewReader(body))
	req.RemoteAddr = "192.168.1.40:5000"
	req.Host = "192.168.1.9:9393"
	req.Header.Set("Content-Type", "application/json")
	if code != "" {
		req.Header.Set(pairing.CodeHeader, code)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestAPhonePushesWithItsCode(t *testing.T) {
	delay := wrongCodeDelay
	wrongCodeDelay = 0
	t.Cleanup(func() { wrongCodeDelay = delay })
	devices := &fakeHub{phoneCode: "7KQMX2RP"}
	handler := newChangeHandler(devices, &fakePassword{password: "correct horse"})

	// Sent by the app as shown, with the dash and in small letters, without
	// a password: the code is what lets it in.
	ok := push(handler, "7kqm-x2rp", `{"now":1800000000,"snapshot":{"cpu":{"usagePercent":3}},"minutes":[{"time":1799999940,"values":{"memory":40}}],"newerField":true}`)
	if ok.Code != http.StatusOK || strings.TrimSpace(ok.Body.String()) != `{"after":1800000000,"alerts":[]}` {
		t.Fatalf("push = %d %s, want 200 with the newest minute the hub has", ok.Code, ok.Body)
	}
	if len(devices.pushes) != 1 || len(devices.pushes[0].Minutes) != 1 || devices.pushes[0].Snapshot == nil {
		t.Errorf("pushes = %+v, want the one push with its minute and reading", devices.pushes)
	}

	for name, rec := range map[string]*httptest.ResponseRecorder{
		"wrong code": push(handler, "AAAA-BBBB", `{"now":1800000000,"minutes":[]}`),
		"no code":    push(handler, "", `{"now":1800000000,"minutes":[]}`),
	} {
		if rec.Code != http.StatusForbidden || rec.Header().Get(pairing.ProblemHeader) != "wrong" {
			t.Errorf("%s = %d, %s header %q; want 403 and wrong", name, rec.Code, pairing.ProblemHeader, rec.Header().Get(pairing.ProblemHeader))
		}
	}
	if rec := push(handler, "7KQM-X2RP", `{"now":`); rec.Code != http.StatusBadRequest {
		t.Errorf("push that is no JSON = %d, want 400", rec.Code)
	}
	devices.err = hub.ErrStaleProof
	if rec := push(handler, "7KQM-X2RP", `{"now":1800000000,"minutes":[]}`); rec.Code != http.StatusForbidden || rec.Header().Get(pairing.ProblemHeader) != "stale" {
		t.Errorf("push with a stale proof = %d, %s header %q; want 403 and stale", rec.Code, pairing.ProblemHeader, rec.Header().Get(pairing.ProblemHeader))
	}
	devices.err = hub.ErrPushTooLarge
	if rec := push(handler, "7KQM-X2RP", `{"now":1800000000,"minutes":[]}`); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("push with too many minutes = %d, want 413", rec.Code)
	}
}

// awayHub takes a push from away with the code 7KQMX2RP and the key "k1",
// and one from a device with the code AAAABBBB and the key "d1".
type awayHub struct {
	fakeHub
	devicePushes []hub.MinutesAnswer
}

func (a *awayHub) AwayKey(code, key string) bool {
	return pairing.Normalize(code) == a.phoneCode && key == "k1"
}

func (a *awayHub) ReceiveAway(ctx context.Context, code, key string, push hub.Push) (hub.PushAnswer, error) {
	if key != "k1" {
		return hub.PushAnswer{}, hub.ErrUnknownPhone
	}
	return a.ReceiveProven(ctx, code, "", nil, push)
}

func (a *awayHub) DeviceKey(code, key string) bool {
	return pairing.Normalize(code) == "AAAABBBB" && key == "d1"
}

func (a *awayHub) ReceiveDevice(_ context.Context, code, key string, push hub.MinutesAnswer, _ time.Time) (hub.DevicePushAnswer, error) {
	if !a.DeviceKey(code, key) {
		return hub.DevicePushAnswer{}, hub.ErrUnknownDevice
	}
	if a.err != nil {
		return hub.DevicePushAnswer{}, a.err
	}
	a.devicePushes = append(a.devicePushes, push)
	return hub.DevicePushAnswer{After: push.Now}, nil
}

func (a *awayHub) AwayMember(code, phoneKey, deviceKey string) bool {
	return phoneKey != "" && a.AwayKey(code, phoneKey) || deviceKey != "" && a.DeviceKey(code, deviceKey)
}

func TestTheAwayPortTellsHowDevicesAreOnlyToAPhoneOrPCWithItsKey(t *testing.T) {
	delay := wrongCodeDelay
	wrongCodeDelay = 0
	t.Cleanup(func() { wrongCodeDelay = delay })
	handler := NewAway(&awayHub{fakeHub: fakeHub{phoneCode: "7KQMX2RP"}}, func() []hub.AwayDevice {
		return []hub.AwayDevice{{Name: "Pi", State: "online"}, {Name: "NAS", State: "offline", Alerts: 2}}
	}, noAlerts)
	ask := func(method, code, header, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, hub.AwayStatusPath, nil)
		req.RemoteAddr = "203.0.113.5:4000"
		req.Host = "home.example.org:9444"
		req.Header.Set(pairing.CodeHeader, code)
		if key != "" {
			req.Header.Set(header, key)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	const want = `{"devices":[{"name":"Pi","state":"online","alerts":0},{"name":"NAS","state":"offline","alerts":2}]}`
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"a phone": ask(http.MethodGet, "7kqm-x2rp", hub.KeyHeader, "k1"),
		"a PC":    ask(http.MethodGet, "AAAA-BBBB", hub.DeviceKeyHeader, "d1"),
	} {
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("status for %s = %d %s, want 200 %s, not kept", name, rec.Code, rec.Body, want)
		}
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"no key":                  ask(http.MethodGet, "7KQM-X2RP", hub.KeyHeader, ""),
		"a wrong key":             ask(http.MethodGet, "7KQM-X2RP", hub.KeyHeader, "k2"),
		"a PC's key as a phone's": ask(http.MethodGet, "AAAA-BBBB", hub.KeyHeader, "d1"),
	} {
		if rec.Code != http.StatusForbidden {
			t.Errorf("status with %s = %d %s, want 403", name, rec.Code, rec.Body)
		}
	}
	if rec := ask(http.MethodPost, "7KQM-X2RP", hub.KeyHeader, "k1"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST status = %d, want 405", rec.Code)
	}
}

func TestTheAwayPortTakesOnlyDevicePushesWithTheKey(t *testing.T) {
	delay := wrongCodeDelay
	wrongCodeDelay = 0
	t.Cleanup(func() { wrongCodeDelay = delay })
	devices := &awayHub{fakeHub: fakeHub{phoneCode: "7KQMX2RP"}}
	handler := NewAway(devices, nil, noAlerts)
	send := func(code, key string, body io.Reader) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, hub.DeviceMinutesPath, body)
		req.RemoteAddr = "203.0.113.5:4000"
		req.Host = "home.example.org:9444"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(pairing.CodeHeader, code)
		if key != "" {
			req.Header.Set(hub.DeviceKeyHeader, key)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	minutes := func() io.Reader {
		return strings.NewReader(`{"now":1800000000,"minutes":[{"time":1799999940,"values":{"memory":40}}],"more":false}`)
	}

	if rec := send("aaaa-bbbb", "d1", minutes()); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"after":1800000000}` {
		t.Errorf("push with the key = %d %s, want 200 with the newest minute the hub has", rec.Code, rec.Body)
	}
	if len(devices.devicePushes) != 1 || len(devices.devicePushes[0].Minutes) != 1 {
		t.Errorf("device pushes = %+v, want the one with its minute", devices.devicePushes)
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"no key":          send("AAAA-BBBB", "", minutes()),
		"wrong key":       send("AAAA-BBBB", "d2", minutes()),
		"a phone's key":   send("7KQM-X2RP", "k1", minutes()),
		"another's code":  send("7KQM-X2RP", "d1", minutes()),
		"unread when bad": send("AAAA-BBBB", "d2", iotest.ErrReader(errors.New("the body was read"))),
	} {
		if rec.Code != http.StatusForbidden || rec.Header().Get(pairing.ProblemHeader) != "wrong" {
			t.Errorf("push with %s = %d %s, want 403", name, rec.Code, rec.Body)
		}
	}
	if rec := send("AAAA-BBBB", "d1", strings.NewReader(`{"now":1800000000,"minutes":[],"pad":"`+strings.Repeat("x", hub.MaxPushBytes)+`"}`)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("push larger than the hub reads = %d, want 413", rec.Code)
	}
	if rec := send("AAAA-BBBB", "d1", strings.NewReader(`{"now":`)); rec.Code != http.StatusBadRequest {
		t.Errorf("push that is no JSON = %d, want 400", rec.Code)
	}
	devices.err = hub.ErrDevicePushTooLarge
	if rec := send("AAAA-BBBB", "d1", minutes()); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("push with too many minutes = %d, want 413", rec.Code)
	}
	if len(devices.devicePushes) != 1 {
		t.Errorf("%d device pushes taken, want 1", len(devices.devicePushes))
	}
}

func TestTheAwayPortTakesOnlyPushesWithTheKey(t *testing.T) {
	delay := wrongCodeDelay
	wrongCodeDelay = 0
	t.Cleanup(func() { wrongCodeDelay = delay })
	devices := &awayHub{fakeHub: fakeHub{phoneCode: "7KQMX2RP"}}
	handler := NewAway(devices, nil, noAlerts)
	send := func(method, path, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(`{"now":1800000000,"minutes":[]}`))
		// From the internet, to a name the hub does not know: the away
		// port answers all the same.
		req.RemoteAddr = "203.0.113.5:4000"
		req.Host = "home.example.org:9444"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(pairing.CodeHeader, "7KQM-X2RP")
		if key != "" {
			req.Header.Set(hub.KeyHeader, key)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	if rec := send(http.MethodPost, hub.PhoneMinutesPath, "k1"); rec.Code != http.StatusOK {
		t.Errorf("push with the key = %d %s, want 200", rec.Code, rec.Body)
	}
	for name, key := range map[string]string{"no key": "", "wrong key": "k2"} {
		if rec := send(http.MethodPost, hub.PhoneMinutesPath, key); rec.Code != http.StatusForbidden {
			t.Errorf("push with %s = %d, want 403", name, rec.Code)
		}
	}
	for _, path := range []string{"/", "/api/devices", "/api/metrics", "/api/pairing"} {
		if rec := send(http.MethodGet, path, "k1"); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404: the away port serves only the push", path, rec.Code)
		}
	}
	if len(devices.pushes) != 1 {
		t.Errorf("%d pushes taken, want 1", len(devices.pushes))
	}

	// Without the key, the body is not even read: a stranger cannot have the
	// hub parse a large one.
	req := httptest.NewRequest(http.MethodPost, hub.PhoneMinutesPath, iotest.ErrReader(errors.New("the body was read")))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(pairing.CodeHeader, "7KQM-X2RP")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("push without the key = %d %s, want 403 before the body is read", rec.Code, rec.Body)
	}
}

func noAlerts() []hub.PhoneAlert { return nil }

func TestAPhonesPushIsAnsweredWithTheAlertsOutsideTheQuietHours(t *testing.T) {
	value := 93.0
	quiet := &fakeQuietHours{}
	devices := DeviceList{
		Device{ID: "pi", Alerts: []alerts.Alert{{ID: 1, Kind: "disk", Subject: "/", Level: "warning", Value: &value}}},
		Device{ID: "nas", Name: "NAS", Alerts: []alerts.Alert{{ID: 2, Kind: "offline", Level: "alert"}}},
	}
	phones := &awayHub{fakeHub: fakeHub{phoneCode: "7KQMX2RP"}}
	home := New(Site{Devices: devices, Hub: phones, Password: &fakePassword{}, Files: site, QuietHours: quiet})
	away := NewAway(phones, nil, PhoneAlerts(devices, quiet))
	push := func(handler http.Handler) string {
		req := httptest.NewRequest(http.MethodPost, hub.PhoneMinutesPath, strings.NewReader(`{"now":1}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(pairing.CodeHeader, "7KQM-X2RP")
		req.Header.Set(hub.KeyHeader, "k1")
		req.RemoteAddr, req.Host = "192.168.1.5:4000", "192.168.1.9:9393"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return strings.TrimSpace(rec.Body.String())
	}
	const want = `{"after":1,"alerts":[{"id":2,"device":"NAS","kind":"offline","level":"alert"},{"id":1,"kind":"disk","subject":"/","level":"warning","value":93}]}`
	for name, handler := range map[string]http.Handler{"home": home, "away": away} {
		quiet.quiet = false
		if got := push(handler); got != want {
			t.Errorf("%s: push answered %s, want %s", name, got, want)
		}
		quiet.quiet = true
		if got := push(handler); got != `{"after":1}` {
			t.Errorf("%s: push in the quiet hours answered %s, want no alerts", name, got)
		}
	}
	quiet.quiet = false
	if got := PhoneAlerts(DeviceList{Device{ID: "pi"}}, quiet)(); got == nil || len(got) != 0 {
		t.Errorf("without alerts = %v, want an empty list, so the phone forgets the ones told", got)
	}
}
