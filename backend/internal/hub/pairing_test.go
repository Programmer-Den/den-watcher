package hub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

// startPairedDevice starts a device that answers a hub only with code, as
// the device's own server does (see server.pairedOnly); up, when given, is
// whether it answers at all.
func startPairedDevice(t *testing.T, code string, up *atomic.Bool) string {
	t.Helper()
	device := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if up != nil && !up.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		if r.Header.Get(HubIDHeader) != "" {
			switch given := r.Header.Get(pairing.CodeHeader); {
			case given == "":
				w.Header().Set(pairing.ProblemHeader, "needed")
				http.Error(w, "needed", http.StatusForbidden)
				return
			case given != code:
				w.Header().Set(pairing.ProblemHeader, "wrong")
				http.Error(w, "wrong", http.StatusForbidden)
				return
			}
		}
		_, _ = w.Write([]byte(`{"cpu":{"usagePercent":12.5,"cores":4}}`))
	}))
	t.Cleanup(device.Close)
	return strings.TrimPrefix(device.URL, "http://")
}

func TestAddingADeviceAsksForItsPairingCode(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	h := openTestHub(t, store, nil)
	address := startPairedDevice(t, "7KQMX2RP", nil)

	if _, err := h.Add(ctx, "Laptop", address, KindPC, ""); problemOf(err) != ProblemPairingNeeded {
		t.Fatalf("Add() without the code = %v, want %s", err, ProblemPairingNeeded)
	}
	if _, err := h.Add(ctx, "Laptop", address, KindPC, "7KQM-X2RQ"); problemOf(err) != ProblemPairingWrong {
		t.Fatalf("Add() with another code = %v, want %s", err, ProblemPairingWrong)
	}
	if _, err := h.Add(ctx, "Laptop", address, KindPC, "no code!"); problemOf(err) != ProblemPairingWrong {
		t.Fatalf("Add() with what is no code = %v, want %s", err, ProblemPairingWrong)
	}
	// Written as it may be typed.
	if _, err := h.Add(ctx, "Laptop", address, KindPC, " 7kqm-x2rp "); err != nil {
		t.Fatalf("Add() with the code = %v", err)
	}
	if code, err := readCode(ctx, store.DB(), "laptop"); err != nil || code != "7KQMX2RP" {
		t.Fatalf("stored code = %q, %v; want 7KQMX2RP", code, err)
	}
	// The recorder sends it with every reading, after a restart too.
	again := openTestHub(t, store, nil)
	remote := again.Remotes()[0]
	if _, err := remote.watched.Collect(ctx); err != nil {
		t.Fatalf("Collect() after a restart = %v, want the code sent", err)
	}
}

func TestADeviceWithoutPairingTakesNoCode(t *testing.T) {
	h := openTestHub(t, openTestStore(t), nil)
	if _, err := h.Add(context.Background(), "Laptop", startDevice(t), KindPC, ""); err != nil {
		t.Fatalf("Add() of a device on a version without pairing = %v", err)
	}
}

func TestWithoutThePairingCodeOnlyTheAvailabilityIsKept(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	openTestHub(t, store, nil)
	var up atomic.Bool
	up.Store(true)
	agent := NewAgent(startPairedDevice(t, "7KQMX2RP", &up))
	agent.hubID = "0123456789abcdef0123456789abcdef"
	now := time.Now()
	watched := &watchedAgent{agent: agent, db: store.DB(), device: "nas", clock: func() time.Time { return now }}
	remote := &Remote{Agent: agent, watched: watched}
	collect := func() {
		t.Helper()
		now = now.Add(5 * time.Second)
		_, _ = watched.Collect(ctx)
	}

	for range 3 {
		collect()
	}
	if got := remote.Pairing(); got != "needed" {
		t.Fatalf("Pairing() = %q, want needed", got)
	}
	if since, unreachable := remote.Unreachable(); !unreachable || !since.IsZero() {
		t.Fatalf("Unreachable() = %v, %v; want no usage, and no outage", since, unreachable)
	}
	if _, _, ok := watched.ongoing(); ok {
		t.Fatal("an outage while the device answers without the code, want it counted as answering")
	}

	// A device that is down is an outage, whether or not it has the code.
	up.Store(false)
	collect()
	collect()
	if _, _, ok := watched.ongoing(); !ok {
		t.Fatal("no outage while the device is down, want one")
	}
	if got := remote.Pairing(); got != "" {
		t.Fatalf("Pairing() while down = %q, want none", got)
	}
	up.Store(true)
	collect()
	if _, _, ok := watched.ongoing(); ok {
		t.Fatal("the outage lasts once the device answers without the code, want it ended")
	}

	// With the code, the device gives its usage.
	agent.setPairingCode("7KQMX2RP")
	if _, err := watched.Collect(ctx); err != nil {
		t.Fatalf("Collect() with the code = %v", err)
	}
	if got := remote.Pairing(); got != "" {
		t.Fatalf("Pairing() once paired = %q, want none", got)
	}
}

func TestSetCodeChecksTheCodeWithTheDevice(t *testing.T) {
	ctx := context.Background()
	fixed, err := ParseDevices("NAS=" + startPairedDevice(t, "7KQMX2RP", nil))
	if err != nil {
		t.Fatal(err)
	}
	store := openTestStore(t)
	h := openTestHub(t, store, fixed)
	if err := h.SetCode(ctx, "nas", "7KQM-X2RQ"); problemOf(err) != ProblemPairingWrong {
		t.Fatalf("SetCode() with another code = %v, want %s", err, ProblemPairingWrong)
	}
	if err := h.SetCode(ctx, "nas", "7KQM-X2RP"); err != nil {
		t.Fatalf("SetCode() = %v", err)
	}
	if code, err := readCode(ctx, store.DB(), "nas"); err != nil || code != "7KQMX2RP" {
		t.Fatalf("stored code = %q, %v; want 7KQMX2RP", code, err)
	}
	if got := h.Remotes()[0].Agent.pairingCode(); got != "7KQMX2RP" {
		t.Fatalf("code sent = %q, want 7KQMX2RP", got)
	}
	if err := h.SetCode(ctx, "tv", "7KQM-X2RP"); problemOf(err) != ProblemNotFound {
		t.Fatalf("SetCode() of an unknown device = %v, want %s", err, ProblemNotFound)
	}
}

func TestARouterHasNoPairingCode(t *testing.T) {
	router, err := NewRouter("Router", "192.168.1.1", &countingUsage{})
	if err != nil {
		t.Fatal(err)
	}
	h := openTestHub(t, openTestStore(t), []Device{router})
	if err := h.SetCode(context.Background(), router.ID, "7KQM-X2RP"); problemOf(err) != ProblemPairingNone {
		t.Fatalf("SetCode() of a router = %v, want %s", err, ProblemPairingNone)
	}
}

// startProvingDevice starts a device that lets a hub in only by a proof of
// its pairing code, as one of this version does, whose clock is ahead of
// the hub's by skew; sent counts the requests that carried the code itself.
func startProvingDevice(t *testing.T, skew time.Duration, sent *atomic.Int32) (string, string) {
	t.Helper()
	p, err := pairing.Open(context.Background(), openTestStore(t).DB(), false, nil)
	if err != nil {
		t.Fatalf("pairing.Open() = %v", err)
	}
	device := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(pairing.CodeHeader) != "" {
			sent.Add(1)
		}
		w.Header().Set("Date", time.Now().Add(skew).UTC().Format(http.TimeFormat))
		// The clock is the device's: a proof from the hub's own time is
		// too far off it.
		proof := r.Header.Get(pairing.ProofHeader)
		if at, _, ok := strings.Cut(proof, " "); ok && skew != 0 {
			unix, _ := strconv.ParseInt(at, 10, 64)
			if d := time.Now().Add(skew).Sub(time.Unix(unix, 0)); d > pairing.ProofWindow || d < -pairing.ProofWindow {
				w.Header().Set(pairing.ProblemHeader, "stale")
				http.Error(w, "stale", http.StatusForbidden)
				return
			}
			// Checked as the device would at the time it was made.
			if got, _ := p.Check(r.Context(), r.Header.Get(HubIDHeader), "", proof, r.Method, r.URL.RequestURI()); got != pairing.Paired && got != pairing.Stale {
				w.Header().Set(pairing.ProblemHeader, "wrong")
				http.Error(w, "wrong", http.StatusForbidden)
				return
			}
		} else if got, _ := p.Check(r.Context(), r.Header.Get(HubIDHeader), pairing.Header(r.Header, pairing.CodeHeader), proof, r.Method, r.URL.RequestURI()); got != pairing.Paired {
			w.Header().Set(pairing.ProblemHeader, map[pairing.Answer]string{pairing.Needed: "needed", pairing.Wrong: "wrong", pairing.Stale: "stale"}[got])
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"cpu":{"usagePercent":12.5,"cores":4}}`))
	}))
	t.Cleanup(device.Close)
	return strings.TrimPrefix(device.URL, "http://"), p.Code()
}

func TestTheHubProvesThePairingCodeWithoutSendingIt(t *testing.T) {
	ctx := context.Background()
	h := openTestHub(t, openTestStore(t), nil)
	var sent atomic.Int32
	address, code := startProvingDevice(t, 0, &sent)
	if _, err := h.Add(ctx, "Laptop", address, KindPC, "2222-2222"); problemOf(err) != ProblemPairingWrong && code != "2222-2222" {
		t.Fatalf("Add() with another code = %v, want %s", err, ProblemPairingWrong)
	}
	if _, err := h.Add(ctx, "Laptop", address, KindPC, code); err != nil {
		t.Fatalf("Add() with the code = %v", err)
	}
	if _, err := h.Remotes()[0].watched.Collect(ctx); err != nil {
		t.Fatalf("Collect() = %v", err)
	}
	if n := sent.Load(); n != 0 {
		t.Errorf("the code itself went with %d requests, want none", n)
	}
}

func TestTheHubProvesWithTheDevicesTime(t *testing.T) {
	ctx := context.Background()
	h := openTestHub(t, openTestStore(t), nil)
	var sent atomic.Int32
	address, code := startProvingDevice(t, time.Hour, &sent)
	if _, err := h.Add(ctx, "Laptop", address, KindPC, code); err != nil {
		t.Fatalf("Add() of a device an hour ahead = %v", err)
	}
	if n := sent.Load(); n != 0 {
		t.Errorf("the code itself went with %d requests, want none", n)
	}
}

func TestTheHubNeverSendsTheCodeToWhatAsksForItAfterTheDeviceTookAProof(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	h := openTestHub(t, store, nil)
	// Once the laptop left, a stranger takes its address and asks for the
	// code, as a device before proofs would.
	var stranger atomic.Bool
	var sent atomic.Int32
	device := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(pairing.CodeHeader) != "" {
			sent.Add(1)
		}
		if stranger.Load() || r.Header.Get(pairing.ProofHeader) == "" {
			w.Header().Set(pairing.ProblemHeader, "needed")
			http.Error(w, "needed", http.StatusForbidden)
			return
		}
		w.Header().Set(pairing.ProvenHeader, "1")
		_, _ = w.Write([]byte(`{"cpu":{"usagePercent":12.5,"cores":4}}`))
	}))
	t.Cleanup(device.Close)
	address := strings.TrimPrefix(device.URL, "http://")
	if _, err := h.Add(ctx, "Laptop", address, KindPC, "7KQM-X2RP"); err != nil {
		t.Fatalf("Add() = %v", err)
	}
	if _, err := h.Remotes()[0].watched.Collect(ctx); err != nil {
		t.Fatalf("Collect() = %v", err)
	}
	stranger.Store(true)
	if _, err := h.Remotes()[0].watched.Collect(ctx); err == nil {
		t.Fatal("Collect() from the stranger = nil, want an error")
	}
	// Also after a restart.
	again := openTestHub(t, store, nil)
	if _, err := again.Remotes()[0].watched.Collect(ctx); err == nil {
		t.Fatal("Collect() from the stranger after a restart = nil, want an error")
	}
	if n := sent.Load(); n != 0 {
		t.Errorf("the code itself went with %d requests, want none", n)
	}
	// Given again on the page, as for a device put back to a version before
	// proofs, it is sent once more.
	if err := again.SetCode(ctx, again.Remotes()[0].ID, "7KQM-X2RP"); err != nil && problemOf(err) != ProblemPairingNeeded {
		t.Fatalf("SetCode() = %v", err)
	}
	if _, err := again.Remotes()[0].watched.Collect(ctx); err == nil || sent.Load() == 0 {
		t.Errorf("Collect() after the code was given again = %v with the code sent %d times, want it sent", err, sent.Load())
	}
}

func TestTheHubStillSendsTheCodeToADeviceThatNeverCheckedAProof(t *testing.T) {
	ctx := context.Background()
	h := openTestHub(t, openTestStore(t), nil)
	// A device of a version before proofs that had the hub paired answers
	// without checking the proof, until it forgot the pairing.
	var forgot atomic.Bool
	var sent atomic.Int32
	device := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(pairing.CodeHeader) != "" {
			sent.Add(1)
		} else if forgot.Load() {
			w.Header().Set(pairing.ProblemHeader, "needed")
			http.Error(w, "needed", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"cpu":{"usagePercent":12.5,"cores":4}}`))
	}))
	t.Cleanup(device.Close)
	if _, err := h.Add(ctx, "NAS", strings.TrimPrefix(device.URL, "http://"), KindServer, "7KQM-X2RP"); err != nil {
		t.Fatalf("Add() = %v", err)
	}
	if _, err := h.Remotes()[0].watched.Collect(ctx); err != nil {
		t.Fatalf("Collect() = %v", err)
	}
	forgot.Store(true)
	if _, err := h.Remotes()[0].watched.Collect(ctx); err != nil || sent.Load() == 0 {
		t.Errorf("Collect() after the device forgot the pairing = %v with the code sent %d times, want it sent", err, sent.Load())
	}
}
