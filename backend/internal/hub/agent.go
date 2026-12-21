package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/lan"
	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

const (
	// requestTimeout is how long a device has to answer.
	requestTimeout = 4 * time.Second
	// maxResponseBytes is the largest answer that is read. A snapshot is a
	// few kilobytes, and some 150 KB on a host with 64 disks, sensors and
	// network cards and 500 values of extras with three translations each.
	// Even every group and value of extras CleanExtras keeps, with labels of
	// the most characters, fits, as long as they are not all translated too:
	// a device that answers more counts as not answering, and the log says
	// why.
	maxResponseBytes = 1 << 20
	// drainBytes is how much of an answer is read after its JSON, so the
	// connection can be used again: a chunked answer, one larger than the
	// device's write buffer, ends after the JSON, which the decoder does not
	// read. More than that, the connection is closed instead.
	drainBytes = 4 << 10
	// staleAfter is how old the newest reading may be before the device
	// counts as unreachable: a few missed readings.
	staleAfter = 20 * time.Second
)

// PagePortHeader is sent with every request a hub makes, with the port its
// page is reachable on. The device combines it with the address the request
// came from, so its tray icon can link to the hub's page.
const PagePortHeader = "Den-Watcher-Hub-Port"

// InternetTargetsHeader is sent with every request a hub makes, with the
// targets of the internet check, comma-separated, such as
// "github.com:443,9.9.9.9:443": the device checks its internet connection
// with them unless it has targets of its own (see
// metrics.InternetCheck.FollowHub).
const InternetTargetsHeader = "Den-Watcher-Internet-Targets"

// ErrUnreachable is returned when a device has not answered recently.
var ErrUnreachable = errors.New("the device has not answered recently")

// errPairingNeeded and errPairingWrong are a device that does not answer the
// hub until it is given the device's pairing code: one that was given none,
// and one that was given another.
var (
	errPairingNeeded = errors.New("the device asks for its pairing code")
	errPairingWrong  = errors.New("the device's pairing code is wrong")
)

// pairingProblem tells why a device does not answer the hub, as far as its
// pairing code is concerned: "needed" when the hub has none for it, "wrong"
// when the one it has is not the device's, or empty.
func pairingProblem(err error) string {
	switch {
	case errors.Is(err, errPairingNeeded):
		return "needed"
	case errors.Is(err, errPairingWrong):
		return "wrong"
	}
	return ""
}

// Agent reads the usage of a device from the den-watcher running on it.
// The recorder calls Collect regularly; the page is served the newest reading
// from Latest, so the device is not asked once more for every open page.
type Agent struct {
	url string
	// minutesURL is where the device's minutes are fetched; see MinutesPath.
	minutesURL string
	client     *http.Client
	// pagePort is sent as PagePortHeader; empty sends none.
	pagePort string
	// hubID is sent as HubIDHeader; empty sends none.
	hubID string
	// internetTargets returns what is sent as InternetTargetsHeader; nil, or
	// an empty answer, sends none.
	internetTargets func() string
	// away returns what is sent as AwayHeader for the device's pairing code
	// with the requests for its minutes; nil, or an empty answer, sends none.
	away func(code string, ready bool) string
	// awayKept takes the AwayKeptHeader of an answer for the minutes, with
	// the pairing code sent; nil takes none.
	awayKept func(code, proof string)
	// awayReady is set while the device answered the last request for its
	// minutes with AwayKeptHeader, so it takes its key (see Hub.awayHeader).
	awayReady atomic.Bool
	// code is the device's pairing code, proven with every request (see
	// pairing.ProofHeader), and sent itself only to a device that asks for
	// it, of a version before proofs; empty sends neither. Guarded by mu, as
	// the page can change it.
	code string
	// provesCode is set once the device took a proof of code. From then on
	// the code itself is never sent: only a version before proofs, or
	// whatever took the device's address since, asks for it. Guarded by mu,
	// and cleared when the code is given again on the page.
	provesCode bool
	// proven, when set, is called with the code once the device first took
	// a proof of it, to keep that it did.
	proven func(code string)
	// proofSkew is how far the device's clock is ahead of the hub's, in
	// nanoseconds, as the Date of its last answer that refused a proof
	// told; a proof is made with the device's time.
	proofSkew atomic.Int64
	// maxEntries is how many groups of extras, and values in each, are kept
	// of an answer.
	maxEntries int
	// ownGeneration, when set, reads the hub's own addresses and returns how
	// often they gained one; see checkOwnGeneration and get. Set for a
	// device added on the page.
	ownGeneration func() uint64
	// reader, when set, reads the usage in place of asking a den-watcher,
	// for a router; see Device.Source.
	reader Usage

	mu       sync.Mutex
	latest   metrics.Snapshot
	latestAt time.Time
	// offset is how far the hub's clock is ahead of the device's, as of the
	// newest reading.
	offset time.Duration
	// seenGeneration is the newest ownGeneration the connections kept idle
	// from before were closed for.
	seenGeneration uint64
}

// NewAgent returns an Agent for the device at address (host:port).
func NewAgent(address string) *Agent {
	return newAgent(address, lan.Control)
}

// newAgent returns an Agent that checks every address it connects to with
// control, which refuses one by returning an error.
func newAgent(address string, control func(network, address string, c syscall.RawConn) error) *Agent {
	return &Agent{
		url:        "http://" + address + "/api/metrics",
		minutesURL: "http://" + address + MinutesPath,
		maxEntries: history.DefaultMaxEntries,
		client:     lan.NewClient(control, requestTimeout),
	}
}

// newReaderAgent returns an Agent that reads the usage with reader, for a
// router, which runs no den-watcher to ask.
func newReaderAgent(reader Usage) *Agent {
	return &Agent{reader: reader, maxEntries: history.DefaultMaxEntries}
}

// nonNil returns list, or an empty list for nil, which is sent as [] rather
// than null.
func nonNil[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// askOnce asks the device at address for its usage a single time and closes
// the connection, which would otherwise stay open unused.
func askOnce(ctx context.Context, address string) (metrics.Snapshot, error) {
	return askOnceWith(ctx, NewAgent(address))
}

func askOnceWith(ctx context.Context, agent *Agent) (metrics.Snapshot, error) {
	defer agent.client.CloseIdleConnections()
	return agent.ask(ctx)
}

// Collect asks the device for its current usage. The time of the snapshot is
// set to when it arrived, so a device whose clock is off is still recorded at
// the right time.
func (a *Agent) Collect(ctx context.Context) (metrics.Snapshot, error) {
	snapshot, err := a.ask(ctx)
	if err != nil {
		return snapshot, err
	}
	now := time.Now().UTC()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.offset = 0
	if !snapshot.Time.IsZero() {
		a.offset = now.Sub(snapshot.Time).Round(time.Second)
		if a.reader == nil {
			ahead := snapshot.Time.Sub(now).Round(time.Second).Seconds()
			snapshot.ClockOffsetSeconds = &ahead
		}
	}
	snapshot.Time = now
	a.latest, a.latestAt = snapshot, now
	return snapshot, nil
}

// answers reports whether the device has answered recently, as
// LatestCollector serves it.
func (a *Agent) answers() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.fresh()
}

// fresh reports whether the newest reading is young enough to serve. The
// caller holds mu.
func (a *Agent) fresh() bool {
	return !a.latestAt.IsZero() && time.Since(a.latestAt) <= staleAfter
}

// ask asks the device for its current usage.
func (a *Agent) ask(ctx context.Context) (metrics.Snapshot, error) {
	var snapshot metrics.Snapshot
	if a.reader != nil {
		var err error
		if snapshot, err = a.reader.Collect(ctx); err != nil {
			return metrics.Snapshot{}, err
		}
		// A router has no disks or GPUs, and may tell no temperatures; the
		// page takes empty lists for them, as a device sends.
		snapshot.Temperatures = nonNil(snapshot.Temperatures)
		snapshot.Disks = nonNil(snapshot.Disks)
		snapshot.Network = nonNil(snapshot.Network)
		snapshot.GPUs = nonNil(snapshot.GPUs)
	} else {
		took, err := a.get(ctx, a.url, maxResponseBytes, &snapshot)
		if err != nil {
			return metrics.Snapshot{}, err
		}
		// How long the device took to answer, which the hub measures itself
		// over whatever the device sent.
		ms := float64(took.Microseconds()) / 1000
		snapshot.ResponseMilliseconds = &ms
	}
	clean(&snapshot, a.maxEntries)
	// The hub measures the clock itself over whatever the device sent.
	snapshot.ClockOffsetSeconds = nil
	return snapshot, nil
}

// clean cuts what a device sent down to what is safe to show and store:
// its extras, which are shown and stored as the device describes them, at
// most maxEntries of them, the Wi-Fi nearby, its system and its version,
// which the events log keeps, and the names of its stopped add-ons.
func clean(snapshot *metrics.Snapshot, maxEntries int) {
	snapshot.Extras = metrics.CleanExtras(snapshot.Extras, maxEntries)
	snapshot.WiFiNearby = metrics.CleanNearbyWiFi(snapshot.WiFiNearby)
	snapshot.System = metrics.CleanSystem(snapshot.System)
	snapshot.Version = metrics.CleanText(snapshot.Version)
	snapshot.AddOnsStopped = metrics.CleanAddOnNames(snapshot.AddOnsStopped)
}

// get asks the device at url and reads its JSON answer, of at most limit
// bytes, into answer, and returns how long that took from sending the
// request on, without reading the hub's own addresses before. An answer
// other than 200 OK is a *statusError.
func (a *Agent) get(ctx context.Context, url string, limit int64, answer any) (time.Duration, error) {
	ready := a.awayReady.Load()
	took, err := a.getOnce(ctx, url, limit, answer, false)
	// Asked once more: with the code itself, by a device of a version before
	// proofs, or with a proof made with the device's time. It is the same
	// request, so it goes as ready for the device's key as the first one.
	if again := (*proofRefused)(nil); errors.As(err, &again) {
		a.awayReady.Store(ready)
		took, err = a.getOnce(ctx, url, limit, answer, again.plain)
	}
	return took, err
}

// proofRefused is a request whose pairing proof the device did not take:
// plain when it asked for the code, as a device of a version before proofs
// does, and otherwise as made too far off its clock.
type proofRefused struct {
	url   string
	plain bool
}

func (e *proofRefused) Error() string {
	if e.plain {
		return fmt.Sprintf("ask %s: %v", e.url, errPairingNeeded)
	}
	return fmt.Sprintf("ask %s: the device did not take the pairing proof, as its clock is far off the hub's", e.url)
}

func (e *proofRefused) Unwrap() error {
	if e.plain {
		return errPairingNeeded
	}
	return nil
}

// getOnce is get with one request, which proves the pairing code (see
// pairing.ProofHeader), and with plain also sends it itself.
func (a *Agent) getOnce(ctx context.Context, url string, limit int64, answer any, plain bool) (time.Duration, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	if a.pagePort != "" {
		pairing.SetHeader(request.Header, PagePortHeader, a.pagePort)
	}
	if a.hubID != "" {
		pairing.SetHeader(request.Header, HubIDHeader, a.hubID)
	}
	if a.internetTargets != nil {
		if targets := a.internetTargets(); targets != "" {
			pairing.SetHeader(request.Header, InternetTargetsHeader, targets)
		}
	}
	code := a.pairingCode()
	if code != "" {
		// The device's time, as a proof holds only within some minutes of it.
		at := time.Now().Add(time.Duration(a.proofSkew.Load()))
		request.Header.Set(pairing.ProofHeader, pairing.Prove(code, a.hubID, request.Method, request.URL.RequestURI(), at))
		if plain {
			pairing.SetHeader(request.Header, pairing.CodeHeader, code)
		}
		// Only when fetching the minutes, which the hub does only while the
		// device answers, once a minute. The key goes along only until the
		// device proved it keeps it (see Hub.awayHeader), so once that
		// happened, whatever takes the device's address after it left does
		// not get it; before, it could, as it could the pairing code.
		if a.away != nil && url != a.url {
			if away := a.away(code, a.awayReady.Load()); away != "" {
				request.Header.Set(AwayHeader, away)
			}
		}
	}
	if a.ownGeneration != nil {
		// A connection kept open is checked against the hub's own addresses
		// only when it was opened. Once they gained one, the connections
		// kept idle from before are closed before a request, so it connects
		// anew and is checked. One that was in use meanwhile and is kept
		// again is closed when it would be used again, before anything is
		// sent over it, and the request is sent over a new one.
		a.closeKeptBefore(a.ownGeneration())
		request = request.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				// Only a reused connection is closed. A new one was just
				// checked when it was opened, even when its generation is
				// already behind, and closing it would fail the request:
				// the transport sends it again over another connection only
				// when a reused one fails, so the reading would count as an
				// outage.
				if conn, ok := info.Conn.(*generationConn); ok && info.Reused && conn.generation < a.ownGeneration() {
					_ = conn.Close()
				}
			},
		}))
	}
	start := time.Now()
	response, err := a.client.Do(request)
	if a.awayKept != nil && url != a.url {
		// Ready again only with the next answer that tells it, so the key
		// does not go to whatever answers at the address after a failure.
		a.awayReady.Store(false)
	}
	if err != nil {
		return 0, fmt.Errorf("ask %s: %w", url, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, drainBytes))
		_ = response.Body.Close()
	}()
	if response.StatusCode == http.StatusForbidden {
		switch pairing.Header(response.Header, pairing.ProblemHeader) {
		case "needed":
			if code != "" && !plain && !a.provingCode() {
				return 0, &proofRefused{url: url, plain: true}
			}
			return 0, fmt.Errorf("ask %s: %w", url, errPairingNeeded)
		case "stale":
			if date, err := http.ParseTime(response.Header.Get("Date")); err == nil {
				a.proofSkew.Store(int64(time.Until(date)))
			}
			return 0, &proofRefused{url: url, plain: plain}
		case "wrong":
			return 0, fmt.Errorf("ask %s: %w", url, errPairingWrong)
		}
	}
	if response.StatusCode != http.StatusOK {
		return 0, &statusError{URL: url, Status: response.Status, Code: response.StatusCode}
	}
	if code != "" && !plain && response.Header.Get(pairing.ProvenHeader) == "1" {
		a.noteProven(code)
	}
	if a.awayKept != nil && url != a.url {
		if proof := response.Header.Get(AwayKeptHeader); proof != "" {
			a.awayReady.Store(true)
			a.awayKept(code, proof)
		}
	}
	body := &io.LimitedReader{R: response.Body, N: limit}
	if err := json.NewDecoder(body).Decode(answer); err != nil {
		if body.N == 0 {
			return 0, fmt.Errorf("read the answer of %s: it is larger than the %d KiB that are read", url, limit>>10)
		}
		return 0, fmt.Errorf("read the answer of %s: %w", url, err)
	}
	return time.Since(start), nil
}

// pairingCode returns the device's pairing code, empty when the hub has none.
func (a *Agent) pairingCode() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.code
}

// setPairingCode changes the device's pairing code the agent sends, which
// it may send itself again to a device that asks for it.
func (a *Agent) setPairingCode(code string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.code = code
	a.provesCode = false
}

// provingCode tells whether the device took a proof of its code, so the code
// itself is not sent to it.
func (a *Agent) provingCode() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.provesCode
}

// noteProven notes that the device took a proof of code, unless the code
// changed meanwhile, and calls proven the first time.
func (a *Agent) noteProven(code string) {
	a.mu.Lock()
	first := a.code == code && !a.provesCode
	if first {
		a.provesCode = true
	}
	a.mu.Unlock()
	if first && a.proven != nil {
		a.proven(code)
	}
}

// closeKeptBefore closes the connections kept idle from before generation
// of the hub's own addresses, unless they were already. The generation is
// recorded only once they are closed, so a request that starts meanwhile
// closes them too instead of using one.
func (a *Agent) closeKeptBefore(generation uint64) {
	a.mu.Lock()
	newer := generation > a.seenGeneration
	a.mu.Unlock()
	if !newer {
		return
	}
	a.client.CloseIdleConnections()
	a.mu.Lock()
	a.seenGeneration = max(a.seenGeneration, generation)
	a.mu.Unlock()
}

// checkOwnGeneration makes the agent stop using a connection it kept open
// once the hub's own addresses gained one since it was opened, with
// ownGeneration returning how often they did; see get.
func (a *Agent) checkOwnGeneration(ownGeneration func() uint64) {
	a.ownGeneration = ownGeneration
	transport := a.client.Transport.(*http.Transport)
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		// Read before connecting, so the addresses the connection is
		// checked against are at least as new.
		generation := ownGeneration()
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &generationConn{Conn: conn, generation: generation}, nil
	}
}

// generationConn is a connection of an agent of a device added on the
// page, opened when the hub's own addresses had gained one generation
// times.
type generationConn struct {
	net.Conn
	generation uint64
}

// statusError is a device's answer other than 200 OK.
type statusError struct {
	URL    string
	Status string
	Code   int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("ask %s: answered %s", e.URL, e.Status)
}

// Latest returns a collector that answers with the newest snapshot Collect
// read, or ErrUnreachable when it is older than staleAfter.
func (a *Agent) Latest() LatestCollector {
	return LatestCollector{agent: a}
}

// LatestCollector serves the newest snapshot of an Agent without asking the
// device again.
type LatestCollector struct {
	agent *Agent
}

// Collect returns the newest snapshot of the device.
func (l LatestCollector) Collect(context.Context) (metrics.Snapshot, error) {
	l.agent.mu.Lock()
	defer l.agent.mu.Unlock()
	if !l.agent.fresh() {
		return metrics.Snapshot{}, ErrUnreachable
	}
	return l.agent.latest, nil
}

// clockOffset returns how far the hub's clock is ahead of the device's, or
// false when the device has not answered recently.
func (a *Agent) clockOffset() (time.Duration, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.offset, a.fresh()
}
