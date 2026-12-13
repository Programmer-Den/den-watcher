// Package awaysend sends the usage a device without a website keeps for its
// hub to the hub's away port over the internet, while the hub does not reach
// it, as a laptop away from home.
package awaysend

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

const (
	// quietFor is how long the hub must not have asked before the device
	// sends to its away port. It asks for the minutes every minute, so a
	// device the hub reaches at home never sends; one switched on away from home sends
	// this long after it started.
	quietFor = 10 * time.Minute
	// every is how often the device sends while away, as phones do.
	every = time.Hour
	// retry is how long the device waits after sending failed the first
	// time; it doubles with every failure after it, up to every.
	retry = 5 * time.Minute
	// checkEvery is how often the device checks whether it is time to send.
	checkEvery = time.Minute
	// requestTimeout is how long one push may take, over a slow connection.
	requestTimeout = time.Minute
	// maxPushesPerSend is how many pushes, of up to two hours each, one send
	// makes at most; the rest follows with the next.
	maxPushesPerSend = 24
	// maxAnswerBytes is the largest answer of the hub that is read.
	maxAnswerBytes = 64 << 10
	// statusEvery is how often the device asks the away port how the hub's
	// devices are while away, for the tray icon; statusTimeout is how long
	// that may take.
	statusEvery   = 5 * time.Minute
	statusTimeout = 30 * time.Second
	// maxStatusBytes is the largest answer to it that is read: a hub with
	// some hundreds of devices.
	maxStatusBytes = 1 << 20
)

const schema = `
CREATE TABLE IF NOT EXISTS away_send (
	id      INTEGER PRIMARY KEY CHECK (id = 1),
	hub     TEXT NOT NULL,
	address TEXT NOT NULL,
	pin     TEXT NOT NULL,
	key     TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS away_keys (
	hub   TEXT PRIMARY KEY,
	key   TEXT NOT NULL,
	-- When the key was given, or last used, at most a day off.
	given INTEGER NOT NULL
);`

// missingFor is how long the hub must tell no away port before the device
// forgets it, as a hub that just started asks before it set it up.
const missingFor = 5 * time.Minute

// maxKeys is how many hubs' keys the device keeps: the ones given most
// recently, and always the one of the hub it sends to. More than any home
// network has collecting from one device.
const maxKeys = 16

// Source has the minutes the device keeps for its hub; see history.Buffer.
type Source interface {
	Since(ctx context.Context, hub string, after time.Time, minutes, values int) ([]history.Minute, bool, error)
	ExtraInfo(ctx context.Context) (map[string]history.ExtraInfo, error)
	Fetched(ctx context.Context, hub string) (time.Time, error)
	SinceWithScans(ctx context.Context, hub string, after time.Time, minutes, values int) ([]history.Minute, []history.NearbyScan, bool, error)
}

// target is the away port of the hub that collects from the device, as the
// hub told it with hub.AwayHeader.
type target struct {
	hub     string
	address string
	pin     string
	key     string
}

// Sender sends the device's minutes to the away port of the hub that
// collects from it, once an hour while that hub has not asked for quietFor.
type Sender struct {
	db     *sql.DB
	source Source
	// code returns the device's pairing code, which the hub knows it by.
	code func() string
	// now returns the time; nil means time.Now.
	now func() time.Time
	// timeout, when set, is how long one push may take instead of
	// requestTimeout, for tests.
	timeout time.Duration

	mu     sync.Mutex
	target target
	// asked is when the hub last asked, or the device started.
	asked time.Time
	// refused is set once the away port refused the device's key, until the
	// hub asks again.
	refused bool
	// keys has the key each hub gave, by its id, and touched when each was
	// last noted as in use.
	keys    map[string]string
	touched map[string]time.Time
	// missing is since when the hub tells no away port, while the device
	// still knows one; zero while it tells one.
	missing time.Time
	// unreadable is set once a header that cannot be read was logged,
	// unproven once one without the hub's proof was, and codeOnly once a
	// first key that came with the code itself instead of a proof was.
	unreadable, unproven, codeOnly bool
	// keepFailing is set while keeping what the hub told fails, so that is
	// logged once.
	keepFailing bool

	// sentAt is when the away port last took a push; zero while none since
	// the device started.
	sentAt time.Time

	// status is how the hub's devices were when the away port last told,
	// while away; nil at home, or when it did not answer the last time.
	status []hub.AwayDevice

	// The state of Run.
	// statusNext is when to ask the away port how the devices are next.
	statusNext time.Time
	next       time.Time
	failures   int
	// values is how many values one push has at most; zero is
	// hub.ValuesPerAnswer. It halves after a push ran out of time, as over a
	// slow connection, and doubles back after one that took less than half.
	values int
}

// Open returns a Sender that keeps where it sends in db, with what the hub
// told before.
func Open(ctx context.Context, db *sql.DB, source Source, code func() string) (*Sender, error) {
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, err
	}
	s := &Sender{db: db, source: source, code: code, keys: map[string]string{}, touched: map[string]time.Time{}}
	err := db.QueryRowContext(ctx, `SELECT hub, address, pin, key FROM away_send`).Scan(&s.target.hub, &s.target.address, &s.target.pin, &s.target.key)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err := s.loadKeys(ctx); err != nil {
		return nil, err
	}
	s.asked = s.clock()
	return s, nil
}

func (s *Sender) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// Linked takes what the hub that collects from the device told with a
// request for the minutes: its id and its hub.AwayHeader, empty when it has
// no away port, and whether the request proved the pairing code rather than
// sent it itself. It returns the hub.AwayKeptHeader to answer with: the proof
// that the device keeps the key, "none" while it has none, or empty without
// an away port.
func (s *Sender) Linked(hubID, away string, proved bool) string {
	t, proof, withKey, ok := parse(away)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	// Only the hub that gave the key can prove where to send; anyone who saw
	// the pairing code and the hub's id could tell another address, which
	// the device would send its usage and key to. A hub gives the same key
	// again, as after its owner gave the pairing code again; another key
	// would be anyone's but the hub's. Without a key yet there is nothing to
	// check with, so the first one is taken only from a request that proved
	// the pairing code: the code itself may have been read off the network.
	held := s.keys[hubID]
	if ok && held == "" && withKey && !proved {
		if !s.codeOnly {
			s.codeOnly = true
			slog.Warn("a request with the hub's id gave an away key with the pairing code itself instead of a proof of it; ignored. Update the hub to this device's version", "address", t.address)
		}
		return ""
	}
	if ok && (held != "" || withKey) {
		with := cmp.Or(held, t.key)
		if withKey && t.key != with || !proves(with, proof, t) {
			if !s.unproven {
				s.unproven = true
				slog.Warn("a request with the hub's id told an away port without the proof of the key this device keeps for that hub; ignored. If the hub was set up anew under the same id, delete this device's database file and give its new pairing code on the hub", "address", t.address)
			}
			return ""
		}
		// In use, so it is not among the keys trimmed when more hubs give one.
		s.touchKey(hubID, now)
	}
	if ok {
		t.hub = hubID
		s.unreadable, s.unproven, s.missing = false, false, time.Time{}
		s.codeOnly = s.codeOnly && !proved
	} else if away != "" {
		// Kept as it was, as the hub may be on a newer version whose away
		// port still takes the pushes.
		if hubID == s.target.hub || s.target.address == "" {
			s.asked, s.refused = now, false
		}
		if !s.unreadable {
			s.unreadable = true
			slog.Warn("the hub told its away port in a form this device does not read; update this device to the hub's version", "address", strings.SplitN(strings.TrimSpace(away), " ", 2)[0])
		}
		return ""
	}
	// Each hub gives its key once, so it is kept apart per hub, also while
	// another hub collects for a while or the hub tells no away port, as
	// when it is turned off and on again.
	if withKey {
		s.keepKey(hubID, t.key)
	}
	if ok {
		t.key = s.keys[hubID]
	}
	// Another hub that collects for a while, as at an office, does not
	// replace one this device can send to, unless it can be sent to itself:
	// the first keeps getting the usage from away, as it does not reach the
	// device, while the other fetches it.
	if s.target.hub != hubID && s.target.address != "" && s.target.key != "" && t.key == "" {
		if ok {
			// So it hands over its key.
			return "none"
		}
		return ""
	}
	// A hub that just started may ask before it set up its away port: only
	// once it told none for a while is the away port forgotten.
	if away == "" && s.target.hub == hubID && s.target.address != "" {
		// Counted again after a pause, as when the device slept: told none
		// once before it and once after is not a while.
		if s.missing.IsZero() || now.Sub(s.asked) > missingFor {
			s.missing = now
		}
		if now.Sub(s.missing) < missingFor {
			s.asked, s.refused = now, false
			return ""
		}
	}
	// The hub asked at home, so a key it refused may work again.
	s.asked, s.refused = now, false
	if t != s.target {
		s.keep(t, away)
	}
	switch {
	case s.target.address == "" || s.target.hub != hubID:
		return ""
	case s.target.key == "":
		return "none"
	}
	key, _ := hex.DecodeString(s.target.key)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("den-watcher device key kept"))
	return hex.EncodeToString(mac.Sum(nil))
}

// Asked takes what a hub that does not hold the device's hub link told
// with a request for the minutes, as when another hub took the link over
// while it was off. It changes nothing but, when it is the target and proves
// the key, notes that it asked, so the device does not send to it from away
// while it fetches at home.
func (s *Sender) Asked(hubID, away string) {
	t, proof, _, ok := parse(away)
	s.mu.Lock()
	defer s.mu.Unlock()
	// Only with the proof, as anyone who saw the pairing code and the hub's
	// id could otherwise keep the device from sending.
	if !ok || hubID != s.target.hub || s.target.key == "" || !proves(s.target.key, proof, t) {
		return
	}
	s.asked, s.refused = s.clock(), false
}

// loadKeys reads the keys the hubs gave. The caller holds mu, or Open runs.
func (s *Sender) loadKeys(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT hub, key FROM away_keys`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	keys := map[string]string{}
	for rows.Next() {
		var hubID, key string
		if err := rows.Scan(&hubID, &key); err != nil {
			return err
		}
		keys[hubID] = key
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.keys = keys
	return nil
}

// touchKey notes that the hub's key is in use at now, at most once a day, so
// the keys of hubs in use are not the ones trimmed. The caller holds mu.
func (s *Sender) touchKey(hubID string, now time.Time) {
	if now.Sub(s.touched[hubID]) < 24*time.Hour {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := s.db.ExecContext(ctx, `UPDATE away_keys SET given = ? WHERE hub = ?`, now.Unix(), hubID); err != nil {
		slog.Error("note that the hub's key is in use", "error", err)
		return
	}
	s.touched[hubID] = now
}

// keepKey keeps the key the hub with the id gave, in the database too. The
// caller holds mu.
func (s *Sender) keepKey(hubID, key string) {
	if s.keys[hubID] == key {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO away_keys (hub, key, given) VALUES (?, ?, ?)`, hubID, key, s.clock().Unix())
	if err == nil {
		_, err = s.db.ExecContext(ctx, `DELETE FROM away_keys WHERE hub NOT IN (SELECT hub FROM away_send) AND hub NOT IN (SELECT hub FROM away_keys ORDER BY given DESC LIMIT ?)`, maxKeys)
	}
	if err != nil {
		// Kept as it was, so the proof says none and the hub gives it again.
		slog.Error("keep the key the hub gave for its away port; it is given again", "error", err)
		return
	}
	// Read back, as the hub given a key longest ago may be gone.
	if err := s.loadKeys(ctx); err != nil {
		slog.Error("read the keys the hubs gave", "error", err)
		s.keys[hubID] = key
	}
}

// keep makes t where the device sends, in the database too, from what the
// hub told. The caller holds mu.
func (s *Sender) keep(t target, away string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var err error
	if t.address == "" {
		t = target{}
		_, err = s.db.ExecContext(ctx, `DELETE FROM away_send`)
	} else {
		_, err = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO away_send (id, hub, address, pin, key) VALUES (1, ?, ?, ?, ?)`, t.hub, t.address, t.pin, t.key)
	}
	if err != nil {
		// Kept as it was, so the next request tries again.
		if !s.keepFailing {
			s.keepFailing = true
			slog.Error("keep where the hub's away port is; trying again with the hub's next requests", "error", err)
		}
		return
	}
	s.keepFailing = false
	before := s.target
	s.target = t
	switch {
	case t.address != "" && t.key != "" && (t.address != before.address || before.key == ""):
		slog.Info("the hub has an away port; while the hub cannot reach this device, as away from home, it sends its usage there once an hour", "address", t.address)
	case t.address != "":
	case away == "" && before.address != "":
		slog.Info("the hub has no away port, or this device is not a PC or laptop there, so it sends nothing over the internet")
	}
}

// parse reads a hub.AwayHeader: "<host:port> <pin> <proof> [<key>]", and
// tells whether it has the key.
func parse(away string) (target, string, bool, bool) {
	fields := strings.Fields(away)
	if len(fields) != 3 && len(fields) != 4 {
		return target{}, "", false, false
	}
	_, port, err := net.SplitHostPort(fields[0])
	if err != nil {
		return target{}, "", false, false
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return target{}, "", false, false
	}
	if pin, err := base64.StdEncoding.DecodeString(fields[1]); err != nil || len(pin) != sha256.Size {
		return target{}, "", false, false
	}
	if proof, err := hex.DecodeString(fields[2]); err != nil || len(proof) != sha256.Size {
		return target{}, "", false, false
	}
	t := target{address: fields[0], pin: fields[1]}
	if len(fields) == 3 {
		return t, fields[2], false, true
	}
	if key, err := hex.DecodeString(fields[3]); err != nil || len(key) != sha256.Size {
		return target{}, "", false, false
	}
	t.key = fields[3]
	return t, fields[2], true, true
}

// proves reports whether proof is the hub's proof of t's address and pin
// with key, both in hex: the HMAC-SHA256 of "den-watcher away <address>
// <pin>", as for phones.
func proves(key, proof string, t target) bool {
	k, err := hex.DecodeString(key)
	got, err2 := hex.DecodeString(proof)
	if err != nil || err2 != nil || len(k) == 0 {
		return false
	}
	mac := hmac.New(sha256.New, k)
	mac.Write(fmt.Appendf(nil, "den-watcher away %s %s", t.address, t.pin))
	return hmac.Equal(got, mac.Sum(nil))
}

// Run sends whenever it is time, until ctx is done.
func (s *Sender) Run(ctx context.Context) {
	ticker := time.NewTicker(checkEvery)
	defer ticker.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// After a sleep, as of a laptop's lid closed at home, the hub
			// has had no chance to ask yet: it counts as asked now, as at
			// the start.
			// The wall clock, as the monotonic one stops during a sleep on
			// Linux.
			if now := time.Now(); now.Round(0).Sub(last.Round(0)) > 3*checkEvery {
				s.mu.Lock()
				// "No away port" is counted anew too.
				s.asked, s.missing = s.clock(), time.Time{}
				s.mu.Unlock()
			}
			s.tick(ctx)
			// After the tick, as a send can take minutes.
			last = time.Now()
		}
	}
}

// tick sends when the hub has an away port and has not asked for quietFor,
// once an hour, and sooner again after it failed.
func (s *Sender) tick(ctx context.Context) {
	s.mu.Lock()
	t, asked, refused := s.target, s.asked, s.refused
	s.mu.Unlock()
	now := s.clock()
	if t.address == "" || t.key == "" || refused || now.Sub(asked) < quietFor {
		// At home, the hub fetches the minutes itself; once it stops, the
		// device sends after quietFor.
		s.next, s.failures, s.statusNext = time.Time{}, 0, time.Time{}
		s.setStatus(nil)
		return
	}
	if !now.Before(s.statusNext) {
		// Before sending, which can take minutes.
		s.statusNext = now.Add(statusEvery)
		status, err := s.askStatus(ctx, t)
		if err != nil && ctx.Err() == nil {
			slog.Debug("could not ask the hub's away port how its devices are", "address", t.address, "error", err)
		}
		s.setStatus(status)
	}
	if now.Before(s.next) {
		return
	}
	err := s.send(ctx, t)
	if ctx.Err() != nil {
		return
	}
	if errors.Is(err, errWrongKey) {
		// The hub no longer takes this device, as when it was removed there
		// or is no PC or laptop there any more: nothing is sent until the
		// hub reaches it at home again.
		s.mu.Lock()
		s.refused = true
		s.mu.Unlock()
		slog.Warn("the hub's away port refused this device; it sends nothing more until the hub reaches it at home", "address", t.address)
		s.failures, s.next = 0, time.Time{}
		return
	}
	if err != nil {
		s.failures++
		wait := min(every, retry<<min(s.failures-1, 8))
		s.next = now.Add(wait)
		if s.failures == 1 {
			slog.Warn("could not send this device's usage to the hub's away port; trying again later", "address", t.address, "in", wait, "error", err)
		}
		return
	}
	if s.failures > 0 {
		slog.Info("sending this device's usage to the hub's away port works again", "address", t.address)
	}
	s.failures, s.next = 0, now.Add(every)
}

// send pushes the minutes the hub does not have yet to its away port, two
// hours at a time.
func (s *Sender) send(ctx context.Context, t target) error {
	code := s.code()
	if code == "" {
		return errors.New("this device has no pairing code, which the hub knows it by")
	}
	after, err := s.source.Fetched(ctx, t.hub)
	if err != nil {
		return err
	}
	timeout := cmp.Or(s.timeout, requestTimeout)
	client := newClient(t.pin, timeout)
	defer client.CloseIdleConnections()
	// quick tells whether every push took less than half its time, after
	// which the values double back, once per send, so a push size that just
	// failed is not tried again right away.
	quick, pushed := true, false
	for range maxPushesPerSend {
		// Back home, the hub fetches the rest itself.
		if s.hubAsked() {
			break
		}
		// Asking after a time tells the buffer that the hub has everything up
		// to it, as when the hub asks itself.
		// With the Wi-Fi heard meanwhile, so the hub can tell where it was.
		minutes, scans, more, err := s.source.SinceWithScans(ctx, t.hub, after, hub.MinutesPerAnswer, cmp.Or(s.values, hub.ValuesPerAnswer))
		if err != nil {
			return err
		}
		extras, err := history.ExtrasAmong(ctx, s.source.ExtraInfo, minutes)
		if err != nil {
			return err
		}
		began := time.Now()
		var connected atomic.Bool
		traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})
		answer, err := s.push(traced, client, t, code, hub.MinutesAnswer{Now: s.clock().Unix(), Minutes: minutes, More: more, Extras: extras, WiFi: scans})
		// Only a push that reached the hub and ran out of time while it was
		// sent is too large for the connection; one that found no hub, as
		// while it is off, says nothing about that.
		var netErr net.Error
		if errors.Is(err, errTooLarge) || connected.Load() && errors.As(err, &netErr) && netErr.Timeout() && ctx.Err() == nil {
			if values := cmp.Or(s.values, hub.ValuesPerAnswer); values > 1 {
				s.values = values / 2
				slog.Info("a push to the hub's away port ran out of time or was too large; sending fewer values per push", "values", s.values)
			}
		}
		if err != nil {
			return err
		}
		quick, pushed = quick && time.Since(began) < timeout/2, true
		s.mu.Lock()
		s.sentAt = s.clock()
		s.mu.Unlock()
		next := time.Unix(answer.After, 0)
		if !more || !next.After(after) {
			after = next
			break
		}
		after = next
	}
	if quick && pushed && s.values != 0 {
		s.values = min(hub.ValuesPerAnswer, 2*s.values)
	}
	// Tells the buffer what the hub has, so it forgets it, reading no
	// minute, so none counts as handed out that was not.
	_, _, err = s.source.Since(ctx, t.hub, after, 0, 1)
	return err
}

// Status is how the hub's devices are, as its remote status page shows them,
// the last time its away port told, while the device is away from home and
// sends there; nil at home, or while the away port does not answer. The tray
// icon on Windows shows it.
func (s *Sender) Status() []hub.AwayDevice {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Back home, before the next tick, or refused by the away port.
	if s.clock().Sub(s.asked) < quietFor || s.refused {
		return nil
	}
	return s.status
}

// Address is the host:port of the hub's away port the device sends to from
// away, empty while the hub has told none or no key for it yet. The tray icon
// on Windows shows it.
func (s *Sender) Address() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.target.key == "" {
		return ""
	}
	return s.target.address
}

// SentAt is when the hub's away port last took a push from this device;
// zero while it has not since the device started. The tray icon on Windows
// shows it.
func (s *Sender) SentAt() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sentAt
}

func (s *Sender) setStatus(status []hub.AwayDevice) {
	s.mu.Lock()
	s.status = status
	s.mu.Unlock()
}

// askStatus asks the away port how the hub's devices are, with the device's
// pairing code and key.
func (s *Sender) askStatus(ctx context.Context, t target) ([]hub.AwayDevice, error) {
	code := s.code()
	if code == "" {
		return nil, errors.New("this device has no pairing code, which the hub knows it by")
	}
	client := newClient(t.pin, cmp.Or(s.timeout, statusTimeout))
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+t.address+hub.AwayStatusPath, http.NoBody)
	if err != nil {
		return nil, err
	}
	pairing.SetHeader(request.Header, pairing.CodeHeader, code)
	request.Header.Set(hub.DeviceKeyHeader, t.key)
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		// A hub before this one answers 404; one that removed the device 403.
		return nil, fmt.Errorf("the away port answered %s", response.Status)
	}
	var status hub.AwayStatus
	if err := json.NewDecoder(io.LimitReader(response.Body, maxStatusBytes)).Decode(&status); err != nil {
		return nil, fmt.Errorf("read the answer of the away port: %w", err)
	}
	if status.Devices == nil {
		status.Devices = []hub.AwayDevice{}
	}
	return status.Devices, nil
}

// hubAsked reports whether the hub asked within quietFor.
func (s *Sender) hubAsked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.clock().Sub(s.asked) < quietFor
}

// errTooLarge is a push with more than the hub takes at once.
var errTooLarge = errors.New("the push is larger than the hub takes at once")

// errWrongKey is a push the hub refused for the device's pairing code or key.
var errWrongKey = errors.New("the hub has no PC or laptop with this device's pairing code and key; add it on the hub, or give its pairing code again in the Devices dialog")

// push sends one push to the away port and returns the hub's answer.
func (s *Sender) push(ctx context.Context, client *http.Client, t target, code string, minutes hub.MinutesAnswer) (hub.DevicePushAnswer, error) {
	body, err := json.Marshal(minutes)
	if err != nil {
		return hub.DevicePushAnswer{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+t.address+hub.DeviceMinutesPath, bytes.NewReader(body))
	if err != nil {
		return hub.DevicePushAnswer{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	pairing.SetHeader(request.Header, pairing.CodeHeader, code)
	request.Header.Set(hub.DeviceKeyHeader, t.key)
	response, err := client.Do(request)
	if err != nil {
		return hub.DevicePushAnswer{}, err
	}
	defer func() { _ = response.Body.Close() }()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden:
		return hub.DevicePushAnswer{}, errWrongKey
	case http.StatusRequestEntityTooLarge:
		return hub.DevicePushAnswer{}, errTooLarge
	default:
		return hub.DevicePushAnswer{}, fmt.Errorf("the away port answered %s", response.Status)
	}
	var answer hub.DevicePushAnswer
	if err := json.NewDecoder(io.LimitReader(response.Body, maxAnswerBytes)).Decode(&answer); err != nil {
		return hub.DevicePushAnswer{}, fmt.Errorf("read the answer of the away port: %w", err)
	}
	return answer, nil
}

// errNotTheHub is an away port whose certificate does not have the hub's
// key, the one it told at home.
var errNotTheHub = errors.New("the certificate of the away port is not the hub's own; check that AWAY_PUBLIC_HOST and the port forwarding lead to the hub")

// newClient returns a client that trusts only a certificate whose public key
// has the pin, the hub's own, which no certificate authority signed.
func newClient(pin string, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:             http.ProxyFromEnvironment,
			ForceAttemptHTTP2: true,
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS12,
				// The hub's certificate is its own, checked against the pin
				// in VerifyConnection instead.
				InsecureSkipVerify: true, //nolint:gosec // see VerifyConnection
				VerifyConnection: func(state tls.ConnectionState) error {
					if len(state.PeerCertificates) == 0 {
						return errNotTheHub
					}
					sum := sha256.Sum256(state.PeerCertificates[0].RawSubjectPublicKeyInfo)
					if base64.StdEncoding.EncodeToString(sum[:]) != pin {
						return errNotTheHub
					}
					return nil
				},
			},
		},
	}
}
