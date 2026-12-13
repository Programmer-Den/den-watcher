package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/version"
)

func TestStateOf(t *testing.T) {
	tests := []struct {
		service        serviceState
		answers, pause bool
		want           state
		icon           string
	}{
		{serviceRunning, true, false, stateRunning, "running.ico"},
		{serviceRunning, false, false, stateNotAnswering, "stopped.ico"},
		{serviceStarting, false, false, stateStarting, "paused.ico"},
		{serviceStopping, false, true, stateStopping, "paused.ico"},
		{serviceStopped, false, false, stateStopped, "stopped.ico"},
		{serviceStopped, false, true, statePaused, "paused.ico"},
		{serviceMissing, false, false, stateMissing, "stopped.ico"},
	}
	for _, tt := range tests {
		got := stateOf(tt.service, tt.answers, tt.pause)
		if got != tt.want || got.icon() != tt.icon || got.running() != (tt.service == serviceRunning || tt.service == serviceStarting) {
			t.Errorf("stateOf(%d, %v, %v) = %d with %s, want %d with %s", tt.service, tt.answers, tt.pause, got, got.icon(), tt.want, tt.icon)
		}
	}
}

func TestStillPaused(t *testing.T) {
	for service, want := range map[serviceState]bool{
		serviceStopping: true,
		serviceStopped:  true,
		serviceMissing:  true,
		serviceStarting: false,
		serviceRunning:  false,
	} {
		if got := stillPaused(service, true); got != want {
			t.Errorf("stillPaused(%d, true) = %v, want %v", service, got, want)
		}
		if stillPaused(service, false) {
			t.Errorf("stillPaused(%d, false) = true, want false", service)
		}
	}
}

func TestNewSettings(t *testing.T) {
	tests := []struct {
		port, website string
		want          settings
	}{
		{"", "", settings{port: "9393"}},
		{"8091", "1", settings{port: "8091", website: true}},
		{"0", "0", settings{port: "9393"}},
		{"70000", "yes", settings{port: "9393"}},
		{"80/x", "1", settings{port: "9393", website: true}},
	}
	for _, tt := range tests {
		if got := newSettings(tt.port, tt.website); got != tt.want {
			t.Errorf("newSettings(%q, %q) = %+v, want %+v", tt.port, tt.website, got, tt.want)
		}
	}
	if got, want := newSettings("8091", "1").pageURL(), "http://localhost:8091/"; got != want {
		t.Errorf("pageURL() = %q, want %q", got, want)
	}
}

// serveHub answers GET /api/hub with body and returns the port it listens on.
func serveHub(t *testing.T, status int, body string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/hub" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return address.Port()
}

func TestAskHub(t *testing.T) {
	port := serveHub(t, http.StatusOK, `{"url":"http://192.168.1.20:9393/"}`)
	told, err := askHub(context.Background(), http.DefaultClient, port)
	if err != nil || told.URL != "http://192.168.1.20:9393/" || told.Away != nil || told.AwayAddress != "" {
		t.Errorf("askHub() = %+v, %v, want the hub's page", told, err)
	}

	port = serveHub(t, http.StatusOK, `{"url":""}`)
	if told, err := askHub(context.Background(), http.DefaultClient, port); err != nil || told.URL != "" {
		t.Errorf("askHub() before a hub asked = %+v, %v, want no link and no error", told, err)
	}

	port = serveHub(t, http.StatusOK, `{"url":"http://192.168.1.20:9393/","away":[{"name":"NAS","state":"offline","alerts":2}]}`)
	if told, err := askHub(context.Background(), http.DefaultClient, port); err != nil || len(told.Away) != 1 || told.Away[0] != (awayDevice{"NAS", "offline", 2}) {
		t.Errorf("askHub() away = %v, %v, want the hub's devices", told.Away, err)
	}

	port = serveHub(t, http.StatusOK, `{"url":"","awayAddress":"home.example.org:9444"}`)
	if told, err := askHub(context.Background(), http.DefaultClient, port); err != nil || told.AwayAddress != "home.example.org:9444" {
		t.Errorf("askHub() away address = %q, %v, want the hub's away port", told.AwayAddress, err)
	}
}

func TestAskHubRefusesOtherAnswers(t *testing.T) {
	for _, answer := range []struct {
		status int
		body   string
	}{
		{http.StatusForbidden, `{"url":""}`},
		{http.StatusOK, `not json`},
		{http.StatusOK, `{"url":"file:///C:/Windows/System32/calc.exe"}`},
		{http.StatusOK, `{"url":"http://user@192.168.1.20/"}`},
		{http.StatusOK, `{"url":"http:///"}`},
		{http.StatusOK, `{"url":"","awayAddress":"no port"}`},
	} {
		port := serveHub(t, answer.status, answer.body)
		if told, err := askHub(context.Background(), http.DefaultClient, port); err == nil {
			t.Errorf("askHub() with %d %s = %+v, want an error", answer.status, answer.body, told)
		}
	}
}

func TestTextsFor(t *testing.T) {
	if got := textsFor([]string{"de-DE", "en-US"}).pause; got != "Pausieren" {
		t.Errorf("de-DE: pause = %q, want Pausieren", got)
	}
	if got := textsFor([]string{"it-IT", "fr-CA"}).pause; got != "Mettre en pause" {
		t.Errorf("it-IT, fr-CA: pause = %q, want the French one", got)
	}
	if got := textsFor(nil).pause; got != "Pause" {
		t.Errorf("no languages: pause = %q, want English", got)
	}
}

func TestEveryLanguageHasEveryText(t *testing.T) {
	for language, text := range translations {
		value := reflect.ValueOf(text)
		for i := range value.NumField() {
			if value.Field(i).String() == "" {
				t.Errorf("%s: %s is empty", language, value.Type().Field(i).Name)
			}
		}
		for s := stateRunning; s <= stateMissing; s++ {
			if text.stateText(s) == "" {
				t.Errorf("%s: state %d has no text", language, s)
			}
		}
	}
}

func TestStatusTextNamesTheVersion(t *testing.T) {
	want := "Den-Watcher " + version.Version + ": Läuft"
	if got := translations["de"].statusText(stateRunning); got != want {
		t.Errorf("statusText = %q, want %q", got, want)
	}
}

func TestPickAddress(t *testing.T) {
	addr := netip.MustParseAddr
	tests := []struct {
		name       string
		routed     netip.Addr
		candidates []netip.Addr
		want       string
	}{
		{"the routed one first", addr("192.168.0.20"), []netip.Addr{addr("10.0.75.1"), addr("192.168.0.20")}, "192.168.0.20"},
		{"no route", netip.Addr{}, []netip.Addr{addr("fe80::1"), addr("169.254.3.4"), addr("172.16.0.5")}, "172.16.0.5"},
		{"public route", addr("203.0.113.7"), []netip.Addr{addr("203.0.113.7"), addr("10.1.2.3")}, "10.1.2.3"},
		{"IPv4 in IPv6", addr("::ffff:192.168.1.9"), nil, "192.168.1.9"},
		{"none", addr("203.0.113.7"), []netip.Addr{addr("fd00::1"), addr("127.0.0.1")}, ""},
	}
	for _, tt := range tests {
		got, found := pickAddress(tt.routed, tt.candidates)
		if (tt.want == "" && found) || (tt.want != "" && (!found || got.String() != tt.want)) {
			t.Errorf("%s: pickAddress() = %v, %v, want %q", tt.name, got, found, tt.want)
		}
	}
}

func TestAddressText(t *testing.T) {
	text := translations["en"]
	if got, want := text.addressText(netip.MustParseAddr("192.168.0.20"), true, "9393"), "Address: 192.168.0.20:9393"; got != want {
		t.Errorf("addressText() = %q, want %q", got, want)
	}
	if got, want := text.addressText(netip.Addr{}, false, "9393"), "Address: no local network"; got != want {
		t.Errorf("addressText() without an address = %q, want %q", got, want)
	}
}

func TestHubTextNamesTheHubsAddress(t *testing.T) {
	text := translations["en"]
	if got, want := text.hubText("http://192.168.0.5:9393/"), "Open hub (192.168.0.5:9393)"; got != want {
		t.Errorf("hubText() = %q, want %q", got, want)
	}
	if got, want := text.hubText("not a link"), "Open hub"; got != want {
		t.Errorf("hubText() of an odd link = %q, want %q", got, want)
	}
}

func TestLocalAddressIsAPrivateIPv4Address(t *testing.T) {
	if addr, found := localAddress(); found && (!addr.Is4() || !addr.IsPrivate()) {
		t.Errorf("localAddress() = %v, want a private IPv4 address or none", addr)
	}
}

func TestCachedAddressIsLookedUpOnceAMinute(t *testing.T) {
	lookups := 0
	c := cachedAddress{lookup: func() (netip.Addr, bool) {
		lookups++
		return netip.MustParseAddr("192.168.0.20"), true
	}}
	start := time.Now()
	for _, after := range []time.Duration{0, 5 * time.Second, 55 * time.Second} {
		if addr, found := c.get(start.Add(after)); !found || addr != netip.MustParseAddr("192.168.0.20") {
			t.Errorf("get() = %v, %v", addr, found)
		}
	}
	if lookups != 1 {
		t.Errorf("looked up %d times within a minute, want 1", lookups)
	}
	c.get(start.Add(time.Minute))
	if lookups != 2 {
		t.Errorf("looked up %d times after a minute, want 2", lookups)
	}
}

// servePairing answers GET /api/pairing with status and body, and returns the port.
func servePairing(t *testing.T, status int, body string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/pairing" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return address.Port()
}

func TestAskPairing(t *testing.T) {
	port := servePairing(t, http.StatusOK, `{"code":"7KQM-X2RP"}`)
	if code, err := askPairing(context.Background(), http.DefaultClient, port); err != nil || code != "7KQM-X2RP" {
		t.Errorf("askPairing() = %q, %v, want the code", code, err)
	}
	// A service from before pairing has none.
	port = servePairing(t, http.StatusNotFound, `404 page not found`)
	if code, err := askPairing(context.Background(), http.DefaultClient, port); err != nil || code != "" {
		t.Errorf("askPairing() of an older service = %q, %v, want no code and no error", code, err)
	}
	for _, body := range []string{`not json`, `{"code":""}`, `{"code":"7kqm-x2rp"}`, `{"code":"7KQM-X2RP\nOpen"}`} {
		port := servePairing(t, http.StatusOK, body)
		if code, err := askPairing(context.Background(), http.DefaultClient, port); err == nil {
			t.Errorf("askPairing() with %s = %q, want an error", body, code)
		}
	}
}

func TestPairingText(t *testing.T) {
	if got := translations["en"].pairingText("7KQM-X2RP"); got != "Pairing code for the hub: 7KQM-X2RP" {
		t.Errorf("pairingText() = %q", got)
	}
}

func TestAwayLinesListWhatNeedsALookFirst(t *testing.T) {
	text := translations["en"]
	if lines := text.awayLines(nil); lines != nil {
		t.Errorf("awayLines() at home = %q, want none", lines)
	}
	if lines := text.awayLines([]awayDevice{}); len(lines) != 1 || lines[0] != "Hub, from away: 0 of 0 answer" {
		t.Errorf("awayLines() away with no devices = %q, want only the heading", lines)
	}
	if got := menuName("R&D NAS"); got != "R&&D NAS" {
		t.Errorf("menuName(R&D NAS) = %q, want R&&D NAS", got)
	}
	got := text.awayLines([]awayDevice{
		{Name: "Pi", State: "online"},
		{Name: "Laptop", State: "off"},
		{Name: "Router", State: "online", Alerts: 1},
		{Name: "NAS\x00\n", State: "offline", Alerts: 3},
	})
	want := []string{
		"Hub, from away: 2 of 4 answer",
		"    NAS: no answer, 3 alerts",
		"    Router: online, 1 alert",
		"    Pi: online",
		"    Laptop: not in use",
	}
	if !slices.Equal(got, want) {
		t.Errorf("awayLines() = %q, want %q", got, want)
	}

	many := make([]awayDevice, maxAwayLines+3)
	for i := range many {
		many[i] = awayDevice{Name: strings.Repeat("x", 50), State: "online"}
	}
	lines := text.awayLines(many)
	if len(lines) != maxAwayLines+2 || lines[len(lines)-1] != "    and 3 more" {
		t.Errorf("awayLines() of %d devices = %d lines ending %q, want %d ending with the 3 more", len(many), len(lines), lines[len(lines)-1], maxAwayLines+2)
	}
	if name := strings.TrimSuffix(strings.TrimPrefix(lines[1], "    "), ": online"); len([]rune(name)) != 40 {
		t.Errorf("a long name is shown as %q, want it cut to 40 characters", name)
	}
}

func TestEveryLanguageHasTheAwayTexts(t *testing.T) {
	for language, text := range translations {
		if text.awayHeading == "" || text.awayOnline == "" || text.awayOffline == "" || text.awayOff == "" || text.awayAlert == "" || text.awayAlerts == "" || text.awayMore == "" {
			t.Errorf("%s lacks an away text", language)
		}
	}
}

func TestLastSentText(t *testing.T) {
	now := time.Date(2026, 12, 13, 19, 30, 0, 0, time.UTC)
	en, de := translations["en"], translations["de"]
	for _, tt := range []struct {
		t    texts
		sent int64
		want string
	}{
		{en, 0, "Last sent to the hub: not yet"},
		{en, now.Add(-time.Minute).Unix(), "Last sent to the hub: 19:29"},
		{de, time.Date(2026, 12, 12, 8, 5, 0, 0, time.UTC).Unix(), "Zuletzt an den Hub gesendet: 12.12.2026 08:05"},
	} {
		if got := tt.t.lastSentText(tt.sent, now); got != tt.want {
			t.Errorf("lastSentText(%d) = %q, want %q", tt.sent, got, tt.want)
		}
	}
}
