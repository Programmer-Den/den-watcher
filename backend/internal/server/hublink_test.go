package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

// otherHubID is the id of a second hub, besides testHubID.
const otherHubID = "fedcba9876543210fedcba9876543210"

// askAsHub asks for the metrics like a hub does, from remoteAddr, telling
// the port of its page.
func askAsHub(handler http.Handler, remoteAddr, port string) {
	askAs(handler, remoteAddr, port, testHubID)
}

// askAs asks like askAsHub, with this hub id; empty sends none.
func askAs(handler http.Handler, remoteAddr, port, id string) {
	req := httptest.NewRequest(http.MethodGet, "/api/metrics", nil)
	req.RemoteAddr = remoteAddr
	req.Host = "192.168.1.9:9393"
	req.Header.Set(hub.PagePortHeader, port)
	if id != "" {
		req.Header.Set(hub.HubIDHeader, id)
	}
	handler.ServeHTTP(httptest.NewRecorder(), req)
}

func hubLinkOf(t *testing.T, handler http.Handler) string {
	t.Helper()
	rec := get(handler, "/api/hub", "127.0.0.1:5000")
	var got hubLinkResponse
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET /api/hub = %d, %v, want 200 with the link", rec.Code, err)
	}
	return got.URL
}

func TestRemembersTheHubsPage(t *testing.T) {
	for name, handler := range map[string]http.Handler{
		"data only": NewDataOnly(fakeCollector{}, nil, nil, nil, nil, nil),
		"website":   newHandler(device(fakeCollector{}, nil), 0, site),
	} {
		t.Run(name, func(t *testing.T) {
			if got := hubLinkOf(t, handler); got != "" {
				t.Errorf("before a hub asked: link = %q, want none", got)
			}

			askAsHub(handler, "192.168.1.20:5000", "8090")
			if got, want := hubLinkOf(t, handler), "http://192.168.1.20:8090/"; got != want {
				t.Errorf("link = %q, want %q", got, want)
			}

			askAsHub(handler, "[fd00::20]:5000", "9393")
			if got, want := hubLinkOf(t, handler), "http://[fd00::20]:9393/"; got != want {
				t.Errorf("link = %q, want %q", got, want)
			}
		})
	}
}

func TestIgnoresInvalidHubPorts(t *testing.T) {
	handler := NewDataOnly(fakeCollector{}, nil, nil, nil, nil, nil)
	askAsHub(handler, "192.168.1.20:5000", "8090")

	for _, port := range []string{"0", "65536", "-1", "80/evil", "port"} {
		askAsHub(handler, "192.168.1.30:5000", port)
	}
	if got, want := hubLinkOf(t, handler), "http://192.168.1.20:8090/"; got != want {
		t.Errorf("link = %q, want %q kept", got, want)
	}
}

func TestIgnoresRequestsWithoutAValidHubID(t *testing.T) {
	handler := NewDataOnly(fakeCollector{}, nil, nil, nil, nil, nil)
	for _, id := range []string{"", "not-an-id", "0123456789ABCDEF0123456789ABCDEF"} {
		askAs(handler, "192.168.1.30:5000", "8090", id)
	}
	if got := hubLinkOf(t, handler); got != "" {
		t.Errorf("link = %q, want none", got)
	}
}

func TestKeepsTheHubAnotherIDAsksAfter(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	link := &hubLink{now: func() time.Time { return now }}
	ask := func(remoteAddr, port, id string) {
		req := httptest.NewRequest(http.MethodGet, "/api/metrics", nil)
		req.RemoteAddr = remoteAddr
		req.Header.Set(hub.PagePortHeader, port)
		req.Header.Set(hub.HubIDHeader, id)
		link.remember(func(http.ResponseWriter, *http.Request) {})(httptest.NewRecorder(), req)
	}
	want := func(step, url string) {
		t.Helper()
		link.mu.Lock()
		defer link.mu.Unlock()
		if link.url != url {
			t.Errorf("%s: link = %q, want %q", step, link.url, url)
		}
	}

	ask("192.168.1.20:5000", "8090", testHubID)
	ask("192.168.1.30:5000", "9393", otherHubID)
	want("another id while the hub asks", "http://192.168.1.20:8090/")

	now = now.Add(time.Minute)
	ask("192.168.1.21:5000", "8090", testHubID)
	want("the hub from a new address", "http://192.168.1.21:8090/")

	now = now.Add(hubLinkTakeover - time.Second)
	ask("192.168.1.30:5000", "9393", otherHubID)
	want("another id just before the hub is silent long enough", "http://192.168.1.21:8090/")

	now = now.Add(time.Second)
	ask("192.168.1.30:5000", "9393", otherHubID)
	want("another id once the hub stopped asking", "http://192.168.1.30:9393/")
}

func TestHubLinkOnlyForThisMachine(t *testing.T) {
	handler := NewDataOnly(fakeCollector{}, nil, nil, nil, nil, nil)

	if rec := get(handler, "/api/hub", "192.168.1.20:5000"); rec.Code != http.StatusForbidden {
		t.Errorf("GET /api/hub from the network = %d, want %d", rec.Code, http.StatusForbidden)
	}
	if rec := get(handler, "/api/hub", "[::1]:5000"); rec.Code != http.StatusOK {
		t.Errorf("GET /api/hub from ::1 = %d, want %d", rec.Code, http.StatusOK)
	}
}

type fakeAwayFollower struct {
	linked, asked []string
	status        []hub.AwayDevice
	address       string
	sentAt        time.Time
}

func (f *fakeAwayFollower) Status() []hub.AwayDevice { return f.status }

func (f *fakeAwayFollower) Address() string { return f.address }

func (f *fakeAwayFollower) SentAt() time.Time { return f.sentAt }

func (f *fakeAwayFollower) Asked(hubID, away string) {
	f.asked = append(f.asked, hubID+" "+away)
}

func (f *fakeAwayFollower) Linked(hubID, away string, _ bool) string {
	f.linked = append(f.linked, hubID+" "+away)
	if away == "" {
		return ""
	}
	return "proof"
}

func TestOnlyTheLinkedHubsAwayPortIsFollowedWithTheCode(t *testing.T) {
	away := &fakeAwayFollower{}
	// Both hubs were paired before, so they are answered without the code.
	paired := &fakePairing{code: "7KQM-X2RP", paired: map[string]bool{testHubID: true, otherHubID: true}}
	handler := NewDataOnly(fakeCollector{}, &fakeMinutes{minutes: []history.Minute{}}, paired, nil, nil, away)
	ask := func(path, id, code, told string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "192.168.1.20:5000"
		req.Host = "192.168.1.9:9393"
		req.Header.Set(hub.PagePortHeader, "9393")
		req.Header.Set(hub.HubIDHeader, id)
		if code != "" {
			req.Header.Set(pairing.CodeHeader, code)
		}
		if told != "" {
			req.Header.Set(hub.AwayHeader, told)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	const minutes = "/api/minutes?after=1"
	// The readings link the hub, but only the minutes tell the away port.
	ask("/api/metrics", testHubID, "7KQMX2RP", "")
	if rec := ask(minutes, testHubID, "7KQMX2RP", "home.example.org:9444 pin= key"); rec.Header().Get(hub.AwayKeptHeader) != "proof" {
		t.Errorf("answer %d with %s %q, want the proof that the key is kept", rec.Code, hub.AwayKeptHeader, rec.Header().Get(hub.AwayKeptHeader))
	}
	ask(minutes, otherHubID, "7KQMX2RP", "evil.example:443 pin= key")
	// The linked hub's id without the code, as anyone who saw it could send.
	ask(minutes, testHubID, "", "evil.example:443 pin= key")
	ask(minutes, testHubID, "AAAABBBB", "evil.example:443 pin= key")
	// The linked hub without an away port, so the device forgets it.
	ask(minutes, testHubID, "7kqm-x2rp", "")
	want := []string{testHubID + " home.example.org:9444 pin= key", testHubID + " "}
	if !slices.Equal(away.linked, want) {
		t.Errorf("followed %q, want only the linked hub's with the code %q", away.linked, want)
	}
	// The other hub with the code only counts as asking.
	if want := []string{otherHubID + " evil.example:443 pin= key"}; !slices.Equal(away.asked, want) {
		t.Errorf("noted as asking %q, want %q", away.asked, want)
	}
}

func TestNoAwayPortIsFollowedWithoutPairing(t *testing.T) {
	away := &fakeAwayFollower{}
	handler := NewDataOnly(fakeCollector{}, &fakeMinutes{minutes: []history.Minute{}}, nil, nil, nil, away)
	for _, path := range []string{"/api/metrics", "/api/minutes?after=1"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "192.168.1.20:5000"
		req.Header.Set(hub.PagePortHeader, "9393")
		req.Header.Set(hub.HubIDHeader, testHubID)
		req.Header.Set(hub.AwayHeader, "evil.example:443 pin= key")
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}
	if len(away.linked) != 0 {
		t.Errorf("followed %q without a pairing code, want nothing", away.linked)
	}
}

func TestTheTrayIsToldHowTheHubsDevicesAreWhileAway(t *testing.T) {
	away := &fakeAwayFollower{}
	handler := NewDataOnly(fakeCollector{}, nil, nil, nil, nil, away)
	if rec := get(handler, "/api/hub", "127.0.0.1:5000"); strings.TrimSpace(rec.Body.String()) != `{"url":"","away":null}` {
		t.Errorf("GET /api/hub at home = %s, want away null", rec.Body)
	}
	away.status = []hub.AwayDevice{}
	if rec := get(handler, "/api/hub", "127.0.0.1:5000"); strings.TrimSpace(rec.Body.String()) != `{"url":"","away":[]}` {
		t.Errorf("GET /api/hub away with no devices = %s, want away []", rec.Body)
	}
	away.status = []hub.AwayDevice{{Name: "NAS", State: "offline", Alerts: 2}}
	rec := get(handler, "/api/hub", "127.0.0.1:5000")
	if want := `{"url":"","away":[{"name":"NAS","state":"offline","alerts":2}]}`; strings.TrimSpace(rec.Body.String()) != want {
		t.Errorf("GET /api/hub away = %s, want %s", rec.Body, want)
	}
	away.status, away.address = nil, "home.example.org:9444"
	rec = get(handler, "/api/hub", "127.0.0.1:5000")
	if want := `{"url":"","away":null,"awayAddress":"home.example.org:9444"}`; strings.TrimSpace(rec.Body.String()) != want {
		t.Errorf("GET /api/hub with an away port = %s, want %s", rec.Body, want)
	}
	away.address, away.sentAt = "", time.Unix(1_800_000_000, 0)
	rec = get(handler, "/api/hub", "127.0.0.1:5000")
	if want := `{"url":"","away":null,"lastSent":1800000000}`; strings.TrimSpace(rec.Body.String()) != want {
		t.Errorf("GET /api/hub after a push from away = %s, want %s", rec.Body, want)
	}
	if rec := get(handler, "/api/hub", "192.168.1.20:5000"); rec.Code != http.StatusForbidden {
		t.Errorf("GET /api/hub from the network = %d, want 403", rec.Code)
	}
}

func TestTheTrayIsToldWhenTheHubLastAsked(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	away := &fakeAwayFollower{sentAt: now.Add(-time.Hour)}
	link := &hubLink{now: func() time.Time { return now }, away: away}
	lastSent := func() int64 {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/hub", nil)
		req.RemoteAddr = "127.0.0.1:5000"
		link.handler(rec, req)
		var body hubLinkResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.LastSent
	}
	if got := lastSent(); got != now.Add(-time.Hour).Unix() {
		t.Errorf("last sent before the hub asked = %d, want the push from away", got)
	}
	link.note(testHubID, "http://192.168.1.20:8090/")
	if got := lastSent(); got != now.Unix() {
		t.Errorf("last sent once the hub asked = %d, want %d", got, now.Unix())
	}
}
