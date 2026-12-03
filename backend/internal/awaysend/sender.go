// Package awaysend sends the usage a device without a website keeps for its
// hub to the hub's away port over the internet, while the hub does not reach
// it, as a laptop away from home.
package awaysend

import (
	"bytes"
	"cmp"
	"context"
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
)

const schema = `
CREATE TABLE IF NOT EXISTS away_send (
	id      INTEGER PRIMARY KEY CHECK (id = 1),
	hub     TEXT NOT NULL,
	address TEXT NOT NULL,
	pin     TEXT NOT NULL,
	key     TEXT NOT NULL
);`

// Source has the minutes the device keeps for its hub; see history.Buffer.
type Source interface {
	Since(ctx context.Context, hub string, after time.Time, minutes, values int) ([]history.Minute, bool, error)
	ExtraInfo(ctx context.Context) (map[string]history.ExtraInfo, error)
	Fetched(ctx context.Context, hub string) (time.Time, error)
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

	mu     sync.Mutex
	target target
	// asked is when the hub last asked, or the device started.
	asked time.Time

	// The state of Run.
	next     time.Time
	failures int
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
	s := &Sender{db: db, source: source, code: code}
	err := db.QueryRowContext(ctx, `SELECT hub, address, pin, key FROM away_send`).Scan(&s.target.hub, &s.target.address, &s.target.pin, &s.target.key)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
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
// request: its id and its hub.AwayHeader, empty when it has no away port.
func (s *Sender) Linked(hubID, away string) {
	t, ok := parse(away)
	if ok {
		t.hub = hubID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = s.clock()
	if t == s.target {
		return
	}
	s.target = t
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var err error
	if t.address == "" {
		_, err = s.db.ExecContext(ctx, `DELETE FROM away_send`)
		if away == "" {
			slog.Info("the hub has no away port, so this device sends nothing over the internet")
		} else {
			slog.Warn("the hub told its away port in a form this device does not read, so it sends nothing over the internet; update both to the same version", "told", away)
		}
	} else {
		_, err = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO away_send (id, hub, address, pin, key) VALUES (1, ?, ?, ?, ?)`, t.hub, t.address, t.pin, t.key)
		slog.Info("the hub has an away port; while the hub cannot reach this device, as away from home, it sends its usage there once an hour", "address", t.address)
	}
	if err != nil {
		slog.Error("keep where the hub's away port is; it is told again with the hub's next request", "error", err)
	}
}

// parse reads a hub.AwayHeader: "<host:port> <pin> <key>".
func parse(away string) (target, bool) {
	fields := strings.Fields(away)
	if len(fields) != 3 {
		return target{}, false
	}
	_, port, err := net.SplitHostPort(fields[0])
	if err != nil {
		return target{}, false
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return target{}, false
	}
	if pin, err := base64.StdEncoding.DecodeString(fields[1]); err != nil || len(pin) != sha256.Size {
		return target{}, false
	}
	if key, err := hex.DecodeString(fields[2]); err != nil || len(key) != sha256.Size {
		return target{}, false
	}
	return target{address: fields[0], pin: fields[1], key: fields[2]}, true
}

// Run sends whenever it is time, until ctx is done.
func (s *Sender) Run(ctx context.Context) {
	ticker := time.NewTicker(checkEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.tick(ctx)
		}
	}
}

// tick sends when the hub has an away port and has not asked for quietFor,
// once an hour, and sooner again after it failed.
func (s *Sender) tick(ctx context.Context) {
	s.mu.Lock()
	t, asked := s.target, s.asked
	s.mu.Unlock()
	now := s.clock()
	if t.address == "" || now.Sub(asked) < quietFor {
		// At home, the hub fetches the minutes itself; once it stops, the
		// device sends after quietFor.
		s.next, s.failures = time.Time{}, 0
		return
	}
	if now.Before(s.next) {
		return
	}
	err := s.send(ctx, t)
	if ctx.Err() != nil {
		return
	}
	if errors.Is(err, errWrongKey) {
		// The hub no longer collects from this device, as when it was
		// removed, or lost its database: it tells the away port again once
		// it reaches the device at home.
		s.forget(t)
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

// forget forgets t, unless the hub told another meanwhile.
func (s *Sender) forget(t target) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.target != t {
		return
	}
	s.target = target{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM away_send`); err != nil {
		slog.Error("forget the hub's away port", "error", err)
	}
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
	client := newClient(t.pin)
	defer client.CloseIdleConnections()
	for range maxPushesPerSend {
		// Asking after a time tells the buffer that the hub has everything up
		// to it, as when the hub asks itself.
		minutes, more, err := s.source.Since(ctx, t.hub, after, hub.MinutesPerAnswer, cmp.Or(s.values, hub.ValuesPerAnswer))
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
		answer, err := s.push(traced, client, t, code, hub.MinutesAnswer{Now: s.clock().Unix(), Minutes: minutes, More: more, Extras: extras})
		// Only a push that reached the hub and ran out of time while it was
		// sent is too large for the connection; one that found no hub, as
		// while it is off, says nothing about that.
		var netErr net.Error
		if connected.Load() && errors.As(err, &netErr) && netErr.Timeout() && ctx.Err() == nil {
			if values := cmp.Or(s.values, hub.ValuesPerAnswer); values > 1 {
				s.values = values / 2
				slog.Info("a push to the hub's away port ran out of time; sending fewer values per push", "values", s.values)
			}
		}
		if err != nil {
			return err
		}
		if s.values != 0 && time.Since(began) < requestTimeout/2 {
			s.values = min(hub.ValuesPerAnswer, 2*s.values)
		}
		next := time.Unix(answer.After, 0)
		if !more || !next.After(after) {
			after = next
			break
		}
		after = next
	}
	// Tells the buffer what the hub has, so it forgets it.
	_, _, err = s.source.Since(ctx, t.hub, after, 1, 1)
	return err
}

// errWrongKey is a push the hub refused for the device's pairing code or key.
var errWrongKey = errors.New("the hub does not know this device's pairing code and key; it tells the key again once it reaches the device at home")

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
func newClient(pin string) *http.Client {
	return &http.Client{
		Timeout: requestTimeout,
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
