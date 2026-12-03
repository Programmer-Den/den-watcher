package hub

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

// startAwayDevice starts a device with the pairing code 7KQMX2RP that
// records the hub.AwayHeader of the last request for its minutes.
func startAwayDevice(t *testing.T) (string, func() string) {
	t.Helper()
	var mu sync.Mutex
	var told string
	device := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(pairing.CodeHeader) != "7KQMX2RP" {
			w.Header().Set(pairing.ProblemHeader, "needed")
			http.Error(w, "needed", http.StatusForbidden)
			return
		}
		if r.URL.Path == MinutesPath {
			mu.Lock()
			told = r.Header.Get(AwayHeader)
			mu.Unlock()
			// As a data-only device without its key yet.
			if told != "" {
				w.Header().Set(AwayKeptHeader, "none")
			}
			_, _ = w.Write([]byte(`{"now":1800000000,"minutes":[]}`))
			return
		}
		if r.Header.Get(AwayHeader) != "" {
			t.Error("the away port was told with a reading, want it only with the minutes")
		}
		_, _ = w.Write([]byte(`{"cpu":{"usagePercent":12.5,"cores":4}}`))
	}))
	t.Cleanup(device.Close)
	return strings.TrimPrefix(device.URL, "http://"), func() string {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		return told
	}
}

func TestADeviceIsToldTheAwayPortWithItsKey(t *testing.T) {
	ctx := context.Background()
	h := openTestHub(t, openTestStore(t), nil)
	address, told := startAwayDevice(t)
	if _, err := h.Add(ctx, "Laptop", address, KindPC, "7KQM-X2RP"); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	remote := h.Remotes()[0]
	if _, err := askMinutes(ctx, remote); err != nil || told() != "" {
		t.Errorf("asking for the minutes without an away port = %v, told %q; want nothing told", err, told())
	}

	h.SetAway(Away{Address: "home.example.org:9444", Pin: "pin="})
	// First without the key, until the device answers that it takes one.
	if _, err := askMinutes(ctx, remote); err != nil || told() != toldOf(h, false) {
		t.Fatalf("asking for the minutes = %v, told %q; want the away port without the key", err, told())
	}
	if _, err := askMinutes(ctx, remote); err != nil {
		t.Fatalf("asking for the minutes: %v", err)
	}
	key := hex.EncodeToString(deviceKey(h.phoneSecret, "7KQMX2RP"))
	if want := toldOf(h, true); told() != want || !strings.HasSuffix(want, key) {
		t.Errorf("told %q, want %q", told(), want)
	}
	if key == hex.EncodeToString(phoneKey(h.phoneSecret, "7KQMX2RP")) {
		t.Error("the device's key is a phone's with the same code")
	}
	if !h.DeviceKey("7kqm-x2rp", key) || h.DeviceKey("7KQM-X2RP", key[:62]) || h.DeviceKey("AAAA-BBBB", key) {
		t.Error("DeviceKey() takes another key, or not the device's own")
	}
}

func TestADeviceAwayPushesItsMinutes(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	h := openTestHub(t, store, nil)
	address, _ := startAwayDevice(t)
	if _, err := h.Add(ctx, "Laptop", address, KindPC, "7KQM-X2RP"); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if _, err := h.AddPhone(ctx, "Pixel", "AAAA-BBBB"); err != nil {
		t.Fatalf("AddPhone() error = %v", err)
	}
	key := hex.EncodeToString(deviceKey(h.phoneSecret, "7KQMX2RP"))

	// The device's clock is an hour behind the hub's; its minutes are moved
	// to the hub's time, as fetched ones are.
	now := time.Now()
	deviceNow := now.Add(-time.Hour)
	minute := deviceNow.Truncate(history.SampleInterval)
	push := MinutesAnswer{
		Now:     deviceNow.Unix(),
		Minutes: []history.Minute{memoryMinute(minute.Add(-2*time.Minute), 40), memoryMinute(minute.Add(-time.Minute), 41)},
		WiFi:    []history.NearbyScan{{Time: minute.Add(-90 * time.Second).Unix(), AccessPoints: []metrics.NearbyAccessPoint{{ID: "0123456789ab", Box: "0123456789ab", SSID: "Café"}}}},
	}

	for name, wrong := range map[string]struct{ code, key string }{
		"no key":                {"7KQM-X2RP", ""},
		"a phone's key":         {"7KQM-X2RP", hex.EncodeToString(phoneKey(h.phoneSecret, "7KQMX2RP"))},
		"the phone's code":      {"AAAA-BBBB", hex.EncodeToString(deviceKey(h.phoneSecret, "AAAABBBB"))},
		"a code no one has":     {"CCCC-DDDD", hex.EncodeToString(deviceKey(h.phoneSecret, "CCCCDDDD"))},
		"another device's code": {"AAAA-BBBB", key},
	} {
		if _, err := h.ReceiveDevice(ctx, wrong.code, wrong.key, push, time.Now()); !errors.Is(err, ErrUnknownDevice) {
			t.Errorf("ReceiveDevice() with %s error = %v, want ErrUnknownDevice", name, err)
		}
	}
	if got := pushedMinutes(t, store, "laptop"); len(got) != 0 {
		t.Fatalf("stored minutes = %v, want none from a refused push", got)
	}

	answer, err := h.ReceiveDevice(ctx, "7kqm-x2rp", key, push, time.Now())
	if err != nil || answer.After != minute.Add(-time.Minute).Unix() {
		t.Fatalf("ReceiveDevice() = %+v, %v; want the device's time of its newest minute %d", answer, err, minute.Add(-time.Minute).Unix())
	}
	hubMinute := now.Truncate(history.SampleInterval)
	if got := pushedMinutes(t, store, "laptop"); len(got) != 2 || got[hubMinute.Add(-2*time.Minute).Unix()] != 40 || got[hubMinute.Add(-time.Minute).Unix()] != 41 {
		t.Errorf("stored minutes = %v, want both at the hub's time", got)
	}
	// With the Wi-Fi it heard, so the hub can tell where it was.
	var scans int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM device_scans WHERE device = 'laptop'`).Scan(&scans); err != nil || scans != 1 {
		t.Errorf("stored %d scans, %v; want the one pushed", scans, err)
	}

	tooMany := MinutesAnswer{Now: deviceNow.Unix(), Minutes: make([]history.Minute, MinutesPerAnswer+1)}
	if _, err := h.ReceiveDevice(ctx, "7KQM-X2RP", key, tooMany, time.Now()); !errors.Is(err, ErrDevicePushTooLarge) {
		t.Errorf("ReceiveDevice() with too many minutes error = %v, want ErrDevicePushTooLarge", err)
	}
}

func TestARemovedDeviceStoresNoPush(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	h := openTestHub(t, store, nil)
	address, _ := startAwayDevice(t)
	if _, err := h.Add(ctx, "Laptop", address, KindPC, "7KQM-X2RP"); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	remote := h.Remotes()[0]

	// A push that found the device before it was removed stores nothing once
	// its data is deleted.
	remote.pushed.mu.Lock()
	if err := h.Remove(ctx, "laptop", false); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	remote.pushed.mu.Unlock()
	if err := h.waitRemoved(ctx, "laptop", time.Minute); err != nil {
		t.Fatalf("waitRemoved() error = %v", err)
	}
	push := MinutesAnswer{Now: time.Now().Unix(), Minutes: []history.Minute{memoryMinute(time.Now().Add(-time.Minute), 40)}}
	if _, err := remote.pushed.receive(ctx, push, time.Now()); !errors.Is(err, ErrUnknownDevice) {
		t.Errorf("receive() after the removal error = %v, want %v", err, ErrUnknownDevice)
	}
	key := hex.EncodeToString(deviceKey(h.phoneSecret, "7KQMX2RP"))
	if _, err := h.ReceiveDevice(ctx, "7KQM-X2RP", key, push, time.Now()); !errors.Is(err, ErrUnknownDevice) {
		t.Errorf("ReceiveDevice() after the removal error = %v, want %v", err, ErrUnknownDevice)
	}
	if got := pushedMinutes(t, store, "laptop"); len(got) != 0 {
		t.Errorf("minutes of the removed device = %v, want none", got)
	}
}

func TestOnlyAPCOrLaptopSendsFromAway(t *testing.T) {
	ctx := context.Background()
	h := openTestHub(t, openTestStore(t), nil)
	address, told := startAwayDevice(t)
	if _, err := h.Add(ctx, "NAS", address, KindServer, "7KQM-X2RP"); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	h.SetAway(Away{Address: "home.example.org:9444", Pin: "pin="})
	remote := h.Remotes()[0]
	if _, err := askMinutes(ctx, remote); err != nil || told() != "" {
		t.Errorf("asking a server for its minutes = %v, told %q; want nothing told", err, told())
	}
	key := hex.EncodeToString(deviceKey(h.phoneSecret, "7KQMX2RP"))
	push := MinutesAnswer{Now: time.Now().Unix(), Minutes: []history.Minute{memoryMinute(time.Now().Add(-time.Minute), 40)}}
	if _, err := h.ReceiveDevice(ctx, "7KQM-X2RP", key, push, time.Now()); !errors.Is(err, ErrUnknownDevice) {
		t.Errorf("ReceiveDevice() of a server error = %v, want ErrUnknownDevice", err)
	}

	if err := h.SetKind(ctx, remote.ID, KindPC); err != nil {
		t.Fatalf("SetKind() error = %v", err)
	}
	if _, err := askMinutes(ctx, remote); err != nil || told() == "" {
		t.Errorf("asking once a PC = %v, told %q; want the away port", err, told())
	}
}

// askMinutes asks the device for its minutes as the hub does every minute.
func askMinutes(ctx context.Context, remote *Remote) (MinutesAnswer, error) {
	var answer MinutesAnswer
	_, err := remote.Agent.get(ctx, remote.Agent.minutesURL+"?after=1", maxMinutesBytes, &answer)
	return answer, err
}

func TestAReadingDoesNotTellTheAwayPort(t *testing.T) {
	ctx := context.Background()
	h := openTestHub(t, openTestStore(t), nil)
	address, _ := startAwayDevice(t)
	if _, err := h.Add(ctx, "Laptop", address, KindPC, "7KQM-X2RP"); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	h.SetAway(Away{Address: "home.example.org:9444", Pin: "pin="})
	// The device fails the test when a reading carries it.
	if _, err := h.Remotes()[0].watched.Collect(ctx); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
}

func TestTheKeyIsSentUntilTheDeviceProvesItKeepsIt(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	h := openTestHub(t, store, nil)
	var mu sync.Mutex
	var told []string
	proof := "00"
	device := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == MinutesPath {
			mu.Lock()
			told = append(told, r.Header.Get(AwayHeader))
			w.Header().Set(AwayKeptHeader, proof)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"now":1800000000,"minutes":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"cpu":{"usagePercent":12.5,"cores":4}}`))
	}))
	t.Cleanup(device.Close)
	if _, err := h.Add(ctx, "Laptop", strings.TrimPrefix(device.URL, "http://"), KindPC, "7KQM-X2RP"); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	h.SetAway(Away{Address: "home.example.org:9444", Pin: "pin="})
	remote := h.Remotes()[0]
	key := deviceKey(h.phoneSecret, "7KQMX2RP")
	last := func() string {
		mu.Lock()
		defer mu.Unlock()
		return told[len(told)-1]
	}
	withKey := toldOf(h, true)

	// A wrong proof, as from whatever answers at the address, keeps it sent.
	for range 2 {
		if _, err := askMinutes(ctx, remote); err != nil {
			t.Fatalf("asking for the minutes: %v", err)
		}
	}
	if last() != withKey {
		t.Fatalf("told %q after a wrong proof, want the key %q", last(), withKey)
	}

	mu.Lock()
	proof = hex.EncodeToString(keptProof(key))
	mu.Unlock()
	for range 2 {
		if _, err := askMinutes(ctx, remote); err != nil {
			t.Fatalf("asking for the minutes: %v", err)
		}
	}
	if want := toldOf(h, false); last() != want {
		t.Errorf("told %q once the device proved it keeps the key, want %q without it", last(), want)
	}
	// After a restart too.
	again := openTestHub(t, store, nil)
	if got := again.awayHeader("7KQMX2RP", true); got != "" {
		t.Errorf("awayHeader() without an away port = %q", got)
	}
	again.SetAway(Away{Address: "home.example.org:9444", Pin: "pin="})
	if got := again.awayHeader("7KQMX2RP", true); got != toldOf(again, false) {
		t.Errorf("awayHeader() after a restart = %q, want it without the key", got)
	}

	// Given the same pairing code again, it is given the key again.
	if err := h.SetCode(ctx, "laptop", "7KQM-X2RP"); err != nil {
		t.Fatalf("SetCode() error = %v", err)
	}
	if got := h.awayHeader("7KQMX2RP", true); got != withKey {
		t.Errorf("awayHeader() once the code was given again = %q, want the key again", got)
	}
	mu.Lock()
	proof = hex.EncodeToString(keptProof(key))
	mu.Unlock()
	if _, err := askMinutes(ctx, remote); err != nil {
		t.Fatalf("asking for the minutes: %v", err)
	}

	// Removed and added again, it is given the key again.
	if err := h.Remove(ctx, "laptop", true); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if err := h.waitRemoved(ctx, "laptop", time.Minute); err != nil {
		t.Fatalf("waitRemoved() error = %v", err)
	}
	if got := h.awayHeader("7KQMX2RP", true); got != withKey {
		t.Errorf("awayHeader() once removed = %q, want the key again", got)
	}
}

func TestADeviceThatDoesNotAnswerForTheKeyIsNotGivenIt(t *testing.T) {
	ctx := context.Background()
	h := openTestHub(t, openTestStore(t), nil)
	var mu sync.Mutex
	var told []string
	// As a device with a website of its own, or on an older version.
	device := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == MinutesPath {
			mu.Lock()
			told = append(told, r.Header.Get(AwayHeader))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"now":1800000000,"minutes":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"cpu":{"usagePercent":12.5,"cores":4}}`))
	}))
	t.Cleanup(device.Close)
	if _, err := h.Add(ctx, "Laptop", strings.TrimPrefix(device.URL, "http://"), KindPC, "7KQM-X2RP"); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	h.SetAway(Away{Address: "home.example.org:9444", Pin: "pin="})
	for range 3 {
		if _, err := askMinutes(ctx, h.Remotes()[0]); err != nil {
			t.Fatalf("asking for the minutes: %v", err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for _, got := range told {
		if got != "" && got != toldOf(h, false) {
			t.Errorf("told %q, want never the key", got)
		}
	}
}

func TestADeviceThatLostItsKeyIsNotGivenItAgainOnItsWord(t *testing.T) {
	h := openTestHub(t, openTestStore(t), nil)
	address, _ := startAwayDevice(t)
	if _, err := h.Add(context.Background(), "Laptop", address, KindPC, "7KQM-X2RP"); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	h.SetAway(Away{Address: "home.example.org:9444", Pin: "pin="})
	key := deviceKey(h.phoneSecret, "7KQMX2RP")
	h.awayKept("7KQMX2RP", hex.EncodeToString(keptProof(key)))
	// Whatever answers at the device's address says it has none.
	h.awayKept("7KQMX2RP", "none")
	if got := h.awayHeader("7KQMX2RP", true); got != toldOf(h, false) {
		t.Errorf("awayHeader() after a device said it has no key = %q, want still without it", got)
	}
	if _, warned := h.keysLost.Load(keyHash(key)); !warned {
		t.Error("not warned that the device lost its key")
	}
}

func TestAProofForARemovedDeviceIsNotNoted(t *testing.T) {
	h := openTestHub(t, openTestStore(t), nil)
	key := deviceKey(h.phoneSecret, "7KQMX2RP")
	// As an answer that came in after the device was removed.
	h.awayKept("7KQMX2RP", hex.EncodeToString(keptProof(key)))
	if kept, err := h.keyKept(key); err != nil || kept {
		t.Errorf("keyKept() after a proof of no device = %v, %v; want false", kept, err)
	}
}

// toldOf is the AwayHeader h tells the device with the code 7KQMX2RP at
// home.example.org:9444 with the pin "pin=", with its key or without.
func toldOf(h *Hub, withKey bool) string {
	key := deviceKey(h.phoneSecret, "7KQMX2RP")
	told := "home.example.org:9444 pin= " + awayProof(key, Away{Address: "home.example.org:9444", Pin: "pin="})
	if withKey {
		told += " " + hex.EncodeToString(key)
	}
	return told
}

func TestTheKeyIsNotSentAgainAfterAFailedAnswer(t *testing.T) {
	ctx := context.Background()
	h := openTestHub(t, openTestStore(t), nil)
	var mu sync.Mutex
	var told []string
	// Ready for the key once, then something else answers at the address.
	device := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == MinutesPath {
			mu.Lock()
			told = append(told, r.Header.Get(AwayHeader))
			first := len(told) == 1
			mu.Unlock()
			if !first {
				http.Error(w, "something else", http.StatusInternalServerError)
				return
			}
			w.Header().Set(AwayKeptHeader, "none")
			_, _ = w.Write([]byte(`{"now":1800000000,"minutes":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"cpu":{"usagePercent":12.5,"cores":4}}`))
	}))
	t.Cleanup(device.Close)
	if _, err := h.Add(ctx, "Laptop", strings.TrimPrefix(device.URL, "http://"), KindPC, "7KQM-X2RP"); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	h.SetAway(Away{Address: "home.example.org:9444", Pin: "pin="})
	for range 3 {
		_, _ = askMinutes(ctx, h.Remotes()[0])
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{toldOf(h, false), toldOf(h, true), toldOf(h, false)}
	if !slices.Equal(told, want) {
		t.Errorf("told %q, want the key only right after the answer that asked for it %q", told, want)
	}
}
