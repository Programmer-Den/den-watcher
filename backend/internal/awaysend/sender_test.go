package awaysend

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

const (
	testHubID = "0123456789abcdef0123456789abcdef"
	testKey   = "00000000000000000000000000000000000000000000000000000000000000ff"
)

// fakeHub is a hub's away port, which takes pushes with the code 7KQMX2RP
// and testKey and answers with the newest minute of each.
type fakeHub struct {
	mu     sync.Mutex
	pushes []hub.MinutesAnswer
	// status, when set, answers every push with it.
	status int
	// slow, when set, is how long the next push takes to be answered.
	slow time.Duration
	// asked counts the requests for the status.
	asked int
}

func (f *fakeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The status is asked before each send, so it is never the slow one.
	if r.Method == http.MethodGet && r.URL.Path == hub.AwayStatusPath {
		if pairing.Normalize(r.Header.Get(pairing.CodeHeader)) != "7KQMX2RP" || r.Header.Get(hub.DeviceKeyHeader) != testKey {
			http.Error(w, "wrong", http.StatusForbidden)
			return
		}
		f.mu.Lock()
		f.asked++
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(hub.AwayStatus{Devices: []hub.AwayDevice{{Name: "Pi", State: "online"}, {Name: "NAS", State: "offline", Alerts: 2}}})
		return
	}
	f.mu.Lock()
	slow := f.slow
	f.slow = 0
	f.mu.Unlock()
	if slow > 0 {
		select {
		case <-time.After(slow):
		case <-r.Context().Done():
		}
		http.Error(w, "too late", http.StatusServiceUnavailable)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method != http.MethodPost || r.URL.Path != hub.DeviceMinutesPath {
		http.NotFound(w, r)
		return
	}
	if f.status != 0 {
		http.Error(w, "refused", f.status)
		return
	}
	if pairing.Normalize(r.Header.Get(pairing.CodeHeader)) != "7KQMX2RP" || r.Header.Get(hub.DeviceKeyHeader) != testKey {
		http.Error(w, "wrong", http.StatusForbidden)
		return
	}
	var push hub.MinutesAnswer
	if err := json.NewDecoder(r.Body).Decode(&push); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.pushes = append(f.pushes, push)
	var after int64
	if len(push.Minutes) > 0 {
		after = push.Minutes[len(push.Minutes)-1].Time
	}
	_ = json.NewEncoder(w).Encode(hub.DevicePushAnswer{After: after})
}

func (f *fakeHub) taken() []hub.MinutesAnswer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pushes
}

// startHub starts an away port with its own certificate and returns it with
// what the hub tells the device with hub.AwayHeader.
func startHub(t *testing.T) (*fakeHub, string) {
	t.Helper()
	f := &fakeHub{}
	server := httptest.NewTLSServer(f)
	t.Cleanup(server.Close)
	sum := sha256.Sum256(server.Certificate().RawSubjectPublicKeyInfo)
	address, pin := strings.TrimPrefix(server.URL, "https://"), base64.StdEncoding.EncodeToString(sum[:])
	return f, address + " " + pin + " " + proofOf(testKey, address, pin) + " " + testKey
}

// proofOf is what the hub proves address and pin with, with key.
func proofOf(key, address, pin string) string {
	k, _ := hex.DecodeString(key)
	mac := hmac.New(sha256.New, k)
	mac.Write([]byte("den-watcher away " + address + " " + pin))
	return hex.EncodeToString(mac.Sum(nil))
}

// openSender opens a Sender over a buffer of minutes, at the time now
// returns.
func openSender(t *testing.T, now *time.Time) (*Sender, *history.Buffer) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "device.db")
	buffer, err := history.OpenBuffer(context.Background(), path, 72*time.Hour)
	if err != nil {
		t.Fatalf("OpenBuffer() error = %v", err)
	}
	t.Cleanup(func() { _ = buffer.Close() })
	s, err := Open(context.Background(), buffer.DB(), buffer, func() string { return "7KQM-X2RP" })
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	s.now = func() time.Time { return *now }
	s.asked = *now
	return s, buffer
}

func addMinutes(t *testing.T, buffer *history.Buffer, from time.Time, n int) {
	t.Helper()
	for i := range n {
		at := from.Add(time.Duration(i) * time.Minute)
		if err := buffer.Add(context.Background(), "", at, map[string]float64{"memory": float64(i)}); err != nil {
			t.Fatalf("Add() error = %v", err)
		}
	}
}

func TestParseTakesOnlyAWholeAwayHeader(t *testing.T) {
	pin := base64.StdEncoding.EncodeToString(make([]byte, 32))
	proof := proofOf(testKey, "home.example.org:9444", pin)
	if got, gotProof, withKey, ok := parse("home.example.org:9444 " + pin + " " + proof + " " + testKey); !ok || !withKey || gotProof != proof || got.address != "home.example.org:9444" || got.pin != pin || got.key != testKey {
		t.Errorf("parse() = %+v, %q, %v, %v; want the address, pin, proof and key", got, gotProof, withKey, ok)
	}
	if got, gotProof, withKey, ok := parse("home.example.org:9444 " + pin + " " + proof); !ok || withKey || gotProof != proof || got.key != "" {
		t.Errorf("parse() without the key = %+v, %q, %v, %v; want the address, pin and proof", got, gotProof, withKey, ok)
	}
	for _, away := range []string{
		"",
		"home.example.org:9444 " + pin,
		"home.example.org " + pin + " " + proof + " " + testKey,
		"home.example.org:0 " + pin + " " + proof + " " + testKey,
		"home.example.org:9444 short= " + proof + " " + testKey,
		"home.example.org:9444 " + pin + " " + proof[:62],
		"home.example.org:9444 " + pin + " " + proof + " " + testKey[:62],
		"home.example.org:9444 " + pin + " " + proof + " " + testKey + " more",
	} {
		if _, _, _, ok := parse(away); ok {
			t.Errorf("parse(%q) = ok, want refused", away)
		}
	}
}

func TestOnlyTheHubsProofChangesWhereToSend(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s, _ := openSender(t, &now)
	_, told := startHub(t)
	s.Linked(testHubID, told, true)
	want := s.target
	pin := base64.StdEncoding.EncodeToString(make([]byte, 32))
	otherKey := strings.Repeat("ab", 32)
	for name, away := range map[string]string{
		"no proof":        "evil.example:443 " + pin + " " + strings.Repeat("0", 64),
		"another's proof": "evil.example:443 " + pin + " " + proofOf(otherKey, "evil.example:443", pin),
		"another key":     "evil.example:443 " + pin + " " + proofOf(otherKey, "evil.example:443", pin) + " " + otherKey,
	} {
		if got := s.Linked(testHubID, away, true); got != "" || s.target != want || s.keys[testHubID] != testKey {
			t.Errorf("Linked() with %s = %q, %+v, key %q; want nothing changed", name, got, s.target, s.keys[testHubID])
		}
	}
	// The hub's own proof of a new address is taken.
	moved := "home.example.org:9444 " + pin + " " + proofOf(testKey, "home.example.org:9444", pin)
	if s.Linked(testHubID, moved, true); s.target.address != "home.example.org:9444" || s.target.key != testKey {
		t.Errorf("target after the hub's proof = %+v, want the new address with the key", s.target)
	}
}

func TestTheFirstKeyIsTakenOnlyWithAProofOfTheCode(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s, _ := openSender(t, &now)
	_, told := startHub(t)
	// Sent with the code itself, which may have been read off the network.
	if got := s.Linked(testHubID, told, false); got != "" || s.target != (target{}) || s.keys[testHubID] != "" {
		t.Errorf("Linked() with the code itself = %q, %+v, key %q; want nothing taken", got, s.target, s.keys[testHubID])
	}
	if s.Linked(testHubID, told, true); s.keys[testHubID] != testKey {
		t.Errorf("key after a proof = %q, want %q", s.keys[testHubID], testKey)
	}
}

func TestTheKeyIsKeptOnceTheHubLeavesItOut(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s, _ := openSender(t, &now)
	_, told := startHub(t)
	withoutKey := strings.Join(strings.Fields(told)[:3], " ")

	if kept := s.Linked(testHubID, withoutKey, true); kept != "none" || s.target.key != "" {
		t.Errorf("Linked() without ever a key = %q, key %q; want none, so the hub gives it", kept, s.target.key)
	}
	kept := s.Linked(testHubID, told, true)
	key, _ := hex.DecodeString(testKey)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("den-watcher device key kept"))
	if want := hex.EncodeToString(mac.Sum(nil)); kept != want {
		t.Errorf("Linked() with the key = %q, want the proof %q", kept, want)
	}
	if again := s.Linked(testHubID, withoutKey, true); again != kept || s.target.key != testKey {
		t.Errorf("Linked() once the hub leaves the key out = %q, key %q; want the proof and the key kept", again, s.target.key)
	}
	// The hub without an away port for a while, as when it restarts: the
	// key stays.
	s.Linked(testHubID, "", true)
	now = now.Add(missingFor)
	if none := s.Linked(testHubID, "", true); none != "" || s.target != (target{}) || s.keys[testHubID] != testKey {
		t.Errorf("Linked() without an away port = %q, %+v, key %q; want no answer and the key kept", none, s.target, s.keys[testHubID])
	}
	if again := s.Linked(testHubID, withoutKey, true); again != kept {
		t.Errorf("Linked() once the away port is back = %q, want the proof %q", again, kept)
	}
	// Another hub does not get this one's proof or key, and this one's key
	// stays for when it collects again.
	const otherHub = "fedcba9876543210fedcba9876543210"
	if other := s.Linked(otherHub, withoutKey, true); other != "none" || s.target.hub != testHubID || s.keys[otherHub] != "" {
		t.Errorf("Linked() of another hub = %q, %+v; want none, so it gives its own key, and the first hub kept", other, s.target)
	}
	if back := s.Linked(testHubID, withoutKey, true); back != kept {
		t.Errorf("Linked() once the first hub collects again = %q, want its proof %q", back, kept)
	}
}

func TestWhereToSendIsKeptAndForgotten(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, buffer := openSender(t, &now)
	if got := s.Address(); got != "" {
		t.Errorf("Address() before the hub told one = %q, want none", got)
	}
	_, told := startHub(t)
	s.Linked(testHubID, told, true)
	if got := s.Address(); got == "" || got != s.target.address {
		t.Errorf("Address() = %q, want the away port %q", got, s.target.address)
	}

	again, err := Open(ctx, buffer.DB(), buffer, func() string { return "7KQM-X2RP" })
	if err != nil || again.target.hub != testHubID || again.target.key != testKey {
		t.Fatalf("Open() after a restart = %+v, %v; want the away port kept", again.target, err)
	}

	// Without an away port for a moment, as right after the hub started,
	// nothing changes; for a while, the address is forgotten but the key
	// kept, as the hub gives it once.
	s.Linked(testHubID, "", true)
	if s.target.address == "" {
		t.Fatal("the away port was forgotten as soon as the hub told none")
	}
	now = now.Add(missingFor)
	s.Linked(testHubID, "", true)
	again, err = Open(ctx, buffer.DB(), buffer, func() string { return "7KQM-X2RP" })
	if err != nil || again.target != (target{}) || again.keys[testHubID] != testKey {
		t.Errorf("Open() once the hub has no away port = %+v, keys %v, %v; want no away port and the key", again.target, again.keys, err)
	}
	if got := s.Address(); got != "" {
		t.Errorf("Address() once the hub has no away port = %q, want none", got)
	}
}

func TestSendsOnlyWhileTheHubDoesNotAskOnceAnHour(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, buffer := openSender(t, &now)
	f, told := startHub(t)
	addMinutes(t, buffer, now.Add(-3*time.Hour), 150)

	s.tick(ctx)
	if len(f.taken()) != 0 {
		t.Fatal("sent without an away port")
	}
	s.Linked(testHubID, told, true)
	now = now.Add(quietFor - time.Second)
	s.tick(ctx)
	if len(f.taken()) != 0 {
		t.Fatal("sent while the hub asked recently")
	}

	now = now.Add(time.Second)
	s.tick(ctx)
	pushes := f.taken()
	if len(pushes) != 2 || len(pushes[0].Minutes) != hub.MinutesPerAnswer || !pushes[0].More || len(pushes[1].Minutes) != 30 || pushes[1].More {
		t.Fatalf("sent %d pushes, want the 150 minutes in two", len(pushes))
	}
	if pushes[0].Now != now.Unix() {
		t.Errorf("Now = %d, want the device's time %d", pushes[0].Now, now.Unix())
	}
	// The buffer forgets what the hub has.
	if fetched, err := buffer.Fetched(ctx, testHubID); err != nil || fetched.Unix() != pushes[1].Minutes[29].Time {
		t.Errorf("Fetched() = %v, %v; want the newest minute sent", fetched, err)
	}
	if left, _, err := buffer.Since(ctx, "", time.Unix(0, 0), 1000, 100_000); err != nil || len(left) != 0 {
		t.Errorf("the buffer kept %d minutes, %v; want none once the hub has them", len(left), err)
	}

	addMinutes(t, buffer, now, 5)
	now = now.Add(every - time.Second)
	s.tick(ctx)
	if len(f.taken()) != 2 {
		t.Fatal("sent again within the hour")
	}
	now = now.Add(time.Second)
	s.tick(ctx)
	if pushes := f.taken(); len(pushes) != 3 || len(pushes[2].Minutes) != 5 {
		t.Fatalf("sent %d pushes after the hour, want a third with the 5 new minutes", len(pushes))
	}

	// The hub asks again, as back home: nothing is sent.
	now = now.Add(every)
	s.Linked(testHubID, told, true)
	now = now.Add(quietFor - time.Second)
	s.tick(ctx)
	if len(f.taken()) != 3 {
		t.Error("sent while the hub asks again")
	}
}

func TestSendingTriesAgainSoonerAfterAFailure(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, buffer := openSender(t, &now)
	f, told := startHub(t)
	addMinutes(t, buffer, now.Add(-time.Hour), 10)
	s.Linked(testHubID, told, true)
	f.status = http.StatusServiceUnavailable

	now = now.Add(quietFor)
	s.tick(ctx)
	if s.failures != 1 || !s.next.Equal(now.Add(retry)) {
		t.Fatalf("after a failure: %d failures, next at %v; want 1, in %v", s.failures, s.next, retry)
	}
	if !s.SentAt().IsZero() {
		t.Errorf("SentAt() after a failed push = %v, want none", s.SentAt())
	}
	now = s.next
	s.tick(ctx)
	if s.failures != 2 || !s.next.Equal(now.Add(2*retry)) {
		t.Fatalf("after two failures: %d failures, next at %v; want 2, in %v", s.failures, s.next, 2*retry)
	}
	for range 10 {
		now = s.next
		s.tick(ctx)
	}
	if !s.next.Equal(now.Add(every)) {
		t.Errorf("after many failures, next in %v; want %v at most", s.next.Sub(now), every)
	}

	f.mu.Lock()
	f.status = 0
	f.mu.Unlock()
	now = s.next
	s.tick(ctx)
	if s.failures != 0 || len(f.taken()) != 1 || !s.next.Equal(now.Add(every)) {
		t.Errorf("once it works: %d failures, %d pushes, next in %v; want 0, 1, %v", s.failures, len(f.taken()), s.next.Sub(now), every)
	}
	if !s.SentAt().Equal(now) {
		t.Errorf("SentAt() = %v, want the push at %v", s.SentAt(), now)
	}
}

func TestSendsOnlyToTheHubsOwnCertificate(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, buffer := openSender(t, &now)
	f, told := startHub(t)
	addMinutes(t, buffer, now.Add(-time.Hour), 10)
	fields := strings.Fields(told)
	other := base64.StdEncoding.EncodeToString(make([]byte, 32))
	// The hub has not asked for a while, as away from home.
	s.asked = now.Add(-quietFor)

	t.Run("another certificate", func(t *testing.T) {
		err := s.send(ctx, target{hub: testHubID, address: fields[0], pin: other, key: testKey})
		if !errors.Is(err, errNotTheHub) || len(f.taken()) != 0 {
			t.Errorf("send() = %v with %d pushes, want errNotTheHub and none", err, len(f.taken()))
		}
	})
	t.Run("a wrong key", func(t *testing.T) {
		err := s.send(ctx, target{hub: testHubID, address: fields[0], pin: fields[1], key: strings.Repeat("0", 64)})
		if !errors.Is(err, errWrongKey) {
			t.Errorf("send() = %v, want errWrongKey", err)
		}
	})
	if left, _, err := buffer.Since(ctx, "", time.Unix(0, 0), 1000, 100_000); err != nil || len(left) != 10 {
		t.Errorf("the buffer kept %d minutes, %v; want all 10 when nothing reached the hub", len(left), err)
	}
}

func TestARefusedKeyStopsSendingUntilTheHubAsks(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, buffer := openSender(t, &now)
	f, told := startHub(t)
	addMinutes(t, buffer, now.Add(-time.Hour), 10)
	s.Linked(testHubID, told, true)
	// The hub no longer takes the device, as after it was removed there.
	f.mu.Lock()
	f.status = http.StatusForbidden
	f.mu.Unlock()

	now = now.Add(quietFor)
	s.tick(ctx)
	if !s.refused {
		t.Fatal("not refused after a refused key")
	}
	s.mu.Lock()
	s.status = []hub.AwayDevice{{Name: "NAS", State: "online"}}
	s.mu.Unlock()
	if got := s.Status(); got != nil {
		t.Errorf("Status() after a refused key = %v, want none", got)
	}
	f.mu.Lock()
	f.status = 0
	f.mu.Unlock()
	now = now.Add(2 * every)
	s.tick(ctx)
	if len(f.taken()) != 0 {
		t.Fatal("sent again after a refused key, before the hub asked")
	}
	// Taken again at home, as when it was added again.
	s.Linked(testHubID, told, true)
	now = now.Add(quietFor)
	s.tick(ctx)
	if len(f.taken()) != 1 {
		t.Errorf("sent %d pushes once the hub asked again, want 1", len(f.taken()))
	}
}

func TestALongSendTellsTheBufferWhatTheHubHas(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, buffer := openSender(t, &now)
	f, told := startHub(t)
	n := maxPushesPerSend*hub.MinutesPerAnswer + 30
	addMinutes(t, buffer, now.Add(-time.Duration(n)*time.Minute), n)
	s.Linked(testHubID, told, true)

	now = now.Add(quietFor)
	s.tick(ctx)
	pushes := f.taken()
	if len(pushes) != maxPushesPerSend {
		t.Fatalf("sent %d pushes, want %d at most", len(pushes), maxPushesPerSend)
	}
	last := pushes[len(pushes)-1].Minutes
	if fetched, err := buffer.Fetched(ctx, testHubID); err != nil || fetched.Unix() != last[len(last)-1].Time {
		t.Errorf("Fetched() = %v, %v; want the newest minute of the last push", fetched, err)
	}
	now = now.Add(every)
	s.tick(ctx)
	if pushes := f.taken(); len(pushes) != maxPushesPerSend+1 || len(pushes[maxPushesPerSend].Minutes) != 30 {
		t.Errorf("the next send sent %d pushes, want one with the 30 minutes left", len(pushes)-maxPushesPerSend)
	}
}

func TestAPushThatRunsOutOfTimeSendsFewerValues(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, buffer := openSender(t, &now)
	s.timeout = 200 * time.Millisecond
	f, told := startHub(t)
	addMinutes(t, buffer, now.Add(-time.Hour), 10)
	s.Linked(testHubID, told, true)
	now = now.Add(quietFor)

	// The first push reaches the hub but takes too long, as over a slow
	// connection.
	f.mu.Lock()
	f.slow = time.Second
	f.mu.Unlock()
	s.tick(ctx)
	if s.values != hub.ValuesPerAnswer/2 {
		t.Fatalf("values after a push that ran out of time = %d, want %d", s.values, hub.ValuesPerAnswer/2)
	}
	now = s.next
	s.tick(ctx)
	if len(f.taken()) != 1 || s.values != hub.ValuesPerAnswer {
		t.Errorf("after a quick push: %d pushes, values %d; want 1 and back to %d", len(f.taken()), s.values, hub.ValuesPerAnswer)
	}

	// A hub that does not answer at all says nothing about the size.
	s.values = 0
	err := s.send(ctx, target{hub: testHubID, address: "127.0.0.1:1", pin: strings.Fields(told)[1], key: testKey})
	if err == nil || s.values != 0 {
		t.Errorf("send() to no hub = %v, values %d; want an error and the values as they were", err, s.values)
	}
}

func TestAPushTooLargeForTheHubSendsFewerValues(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, buffer := openSender(t, &now)
	f, told := startHub(t)
	addMinutes(t, buffer, now.Add(-time.Hour), 10)
	s.Linked(testHubID, told, true)
	f.mu.Lock()
	f.status = http.StatusRequestEntityTooLarge
	f.mu.Unlock()

	now = now.Add(quietFor)
	s.tick(ctx)
	if s.values != hub.ValuesPerAnswer/2 || s.failures != 1 {
		t.Errorf("after a push too large: values %d, %d failures; want %d and 1", s.values, s.failures, hub.ValuesPerAnswer/2)
	}
}

func TestAnUnreadableHeaderKeepsWhereToSend(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s, _ := openSender(t, &now)
	_, told := startHub(t)
	s.Linked(testHubID, told, true)
	want := s.target
	if got := s.Linked(testHubID, told+" newfield extra", true); got != "" || s.target != want {
		t.Errorf("Linked() with a header of a newer version = %q, %+v; want nothing changed", got, s.target)
	}
}

func TestAnUnprovenHeaderDoesNotCountAsTheHubAsking(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s, _ := openSender(t, &now)
	_, told := startHub(t)
	s.Linked(testHubID, told, true)
	asked := s.asked
	now = now.Add(quietFor)
	pin := base64.StdEncoding.EncodeToString(make([]byte, 32))
	s.Linked(testHubID, "evil.example:443 "+pin+" "+strings.Repeat("0", 64), true)
	if !s.asked.Equal(asked) {
		t.Errorf("asked = %v after an unproven header, want %v as before", s.asked, asked)
	}
}

func TestAnotherHubForAWhileKeepsSendingToTheFirst(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, buffer := openSender(t, &now)
	f, told := startHub(t)
	addMinutes(t, buffer, now.Add(-time.Hour), 10)
	s.Linked(testHubID, told, true)

	// At an office, another hub without an away port collects every minute.
	for range 15 {
		now = now.Add(time.Minute)
		s.Linked("fedcba9876543210fedcba9876543210", "", true)
	}
	s.tick(ctx)
	if len(f.taken()) != 1 || s.target.hub != testHubID {
		t.Errorf("sent %d pushes, target %+v; want the first hub sent to, as it does not reach the device", len(f.taken()), s.target)
	}
}

func TestTheTargetAskingWithoutTheLinkCountsAsAsking(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, buffer := openSender(t, &now)
	f, told := startHub(t)
	addMinutes(t, buffer, now.Add(-time.Hour), 10)
	s.Linked(testHubID, told, true)

	// Another hub took the link while the first was off; the first fetches
	// at home again, so nothing is sent from away.
	pin := base64.StdEncoding.EncodeToString(make([]byte, 32))
	for range 15 {
		now = now.Add(time.Minute)
		s.Asked(testHubID, told)
		// Neither another hub nor a header without the proof counts.
		s.Asked("fedcba9876543210fedcba9876543210", told)
		s.Asked(testHubID, "evil.example:443 "+pin+" "+strings.Repeat("0", 64))
	}
	s.tick(ctx)
	if len(f.taken()) != 0 || !s.asked.Equal(now) {
		t.Errorf("sent %d pushes, asked %v; want none, asked %v", len(f.taken()), s.asked, now)
	}
	// Without the proof it does not count.
	asked := s.asked
	if s.Asked(testHubID, ""); !s.asked.Equal(asked) {
		t.Errorf("asked %v after a request without an away port, want %v as before", s.asked, asked)
	}
	before := s.target
	s.Asked("fedcba9876543210fedcba9876543210", "")
	if s.target != before {
		t.Errorf("target %+v after Asked, want unchanged %+v", s.target, before)
	}
}

func TestNoAwayPortIsCountedAgainAfterAPause(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s, _ := openSender(t, &now)
	_, told := startHub(t)
	s.Linked(testHubID, told, true)

	// The hub told none once, then the device slept for days; told none
	// once again, as right after another restart, the port is kept.
	s.Linked(testHubID, "", true)
	now = now.Add(72 * time.Hour)
	s.Linked(testHubID, "", true)
	if s.target.address == "" {
		t.Error("the away port was forgotten as the hub told none once before and once after a pause")
	}
}

func TestTheKeyOfTheHubSentToIsNeverTrimmed(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, buffer := openSender(t, &now)
	_, told := startHub(t)
	s.Linked(testHubID, told, true)

	// Many hubs give a key later, as the device travels.
	for i := range maxKeys + 2 {
		now = now.Add(time.Hour)
		s.mu.Lock()
		s.keepKey(fmt.Sprintf("%032x", i+1), fmt.Sprintf("%064x", i+1))
		s.mu.Unlock()
	}
	again, err := Open(ctx, buffer.DB(), buffer, func() string { return "7KQM-X2RP" })
	if err != nil || again.keys[testHubID] != testKey || len(again.keys) != maxKeys+1 {
		t.Errorf("Open() after %d more keys = %d keys, the hub's %q, %v; want the hub's kept and %d", maxKeys+2, len(again.keys), again.keys[testHubID], err, maxKeys+1)
	}
}

func TestAPushHasTheScansAmongItsMinutes(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, buffer := openSender(t, &now)
	f, told := startHub(t)
	from := now.Add(-time.Hour)
	addMinutes(t, buffer, from, 10)
	buffer.AddWiFi("", from.Add(3*time.Minute), &metrics.NearbyWiFi{AccessPoints: []metrics.NearbyAccessPoint{{ID: "0123456789ab", Box: "0123456789ab", SSID: "Café"}}})
	s.Linked(testHubID, told, true)
	now = now.Add(quietFor)
	s.tick(ctx)
	pushes := f.taken()
	if len(pushes) != 1 || len(pushes[0].WiFi) != 1 || pushes[0].WiFi[0].Time != from.Add(3*time.Minute).Unix() || pushes[0].WiFi[0].AccessPoints[0].SSID != "Café" {
		t.Errorf("pushes %+v, want one with the scan at its time", pushes)
	}
}

func TestAwayItAsksHowTheHubsDevicesAreEveryFewMinutes(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, _ := openSender(t, &now)
	f, told := startHub(t)
	s.Linked(testHubID, told, true)
	now = now.Add(quietFor - time.Second)
	s.tick(ctx)
	if s.Status() != nil || f.asked != 0 {
		t.Fatalf("Status() at home = %v after %d requests, want none", s.Status(), f.asked)
	}

	now = now.Add(time.Second)
	s.tick(ctx)
	want := []hub.AwayDevice{{Name: "Pi", State: "online"}, {Name: "NAS", State: "offline", Alerts: 2}}
	if got := s.Status(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("Status() away = %v, want %v", got, want)
	}
	now = now.Add(statusEvery - time.Second)
	s.tick(ctx)
	if f.asked != 1 {
		t.Errorf("asked %d times within %v, want once", f.asked, statusEvery)
	}
	now = now.Add(time.Second)
	s.tick(ctx)
	if f.asked != 2 {
		t.Errorf("asked %d times after %v, want twice", f.asked, statusEvery)
	}

	// Back home, it is gone at once, before the next tick.
	s.Linked(testHubID, told, true)
	if s.Status() != nil {
		t.Error("Status() right after the hub asked again is not nil")
	}
}

func TestAStatusTheAwayPortRefusesIsNone(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	s, _ := openSender(t, &now)
	f, told := startHub(t)
	s.Linked(testHubID, strings.Replace(told, testKey, strings.Repeat("0", 63)+"e", 1), true)
	now = now.Add(quietFor)
	s.tick(ctx)
	if s.Status() != nil || f.asked != 0 {
		t.Errorf("Status() with a wrong key = %v, want none", s.Status())
	}
}
