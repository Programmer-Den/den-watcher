package server

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

// hubLinkTakeover is how long the remembered hub must not have asked before
// a hub with another id replaces it. The hub asks every 5 seconds, so another
// program on the network that sends a made-up id cannot take the link over
// from a hub that is running, while a hub that replaced it still does.
const hubLinkTakeover = 10 * time.Minute

// hubLink remembers where the page of the hub that collects from this machine
// is: the address its requests come from, with the port it sends in the
// hub.PagePortHeader header. Only requests with a hub id count, and the hub
// keeps the link by its id when its address changes. The tray icon on
// Windows asks for it, to open the hub's page.
type hubLink struct {
	// now returns the time; nil means time.Now.
	now func() time.Time

	// internet takes the targets of the internet check the linked hub tells;
	// nil takes none.
	internet InternetFollower
	// away takes where the linked hub's away port is, from a request with
	// this device's pairing code, which code returns; nil takes none.
	away AwayFollower
	code func() string

	mu    sync.Mutex
	url   string
	id    string
	asked time.Time
}

// remember notes the hub's page from a request that carries the headers, then
// passes the request on.
func (l *hubLink) remember(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if url, ok := hubURL(r); ok {
			// Only the hub that collects is followed, so another one asking
			// cannot change what this device connects to.
			if id := hubAsking(r); id != "" && l.note(id, url) {
				if targets := pairing.Header(r.Header, hub.InternetTargetsHeader); targets != "" && l.internet != nil {
					l.internet.FollowHub(targets)
				}
			}
		}
		next(w, r)
	}
}

// followAway gives the away port the linked hub tells with a request for the
// minutes (see hub.AwayHeader) to away, and answers with whether the device
// keeps its key (hub.AwayKeptHeader). Only with the pairing code, not just a
// hub id that was paired, which is easier to come by: the device would send
// its usage, code and key wherever the header names.
func (l *hubLink) followAway(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if l.away != nil && l.code != nil && ownCode(r, l.code()) {
			id := hubAsking(r)
			l.mu.Lock()
			linked := id != "" && id == l.id
			l.mu.Unlock()
			switch {
			case linked:
				proved, _ := r.Context().Value(codeShown{}).(bool)
				proved = proved && r.Header.Get(pairing.ProofHeader) != ""
				if kept := l.away.Linked(id, r.Header.Get(hub.AwayHeader), proved); kept != "" {
					w.Header().Set(hub.AwayKeptHeader, kept)
				}
			case id != "":
				// A hub that lost the link to another while it was off still
				// fetches at home, so the device does not send to it from away.
				l.away.Asked(id, r.Header.Get(hub.AwayHeader))
			}
		}
		next(w, r)
	}
}

// note remembers url as the page of the hub with this id, unless another hub
// asked less than hubLinkTakeover ago, and reports whether it did.
func (l *hubLink) note(id, url string) bool {
	now := time.Now
	if l.now != nil {
		now = l.now
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if id != l.id && l.id != "" && now().Sub(l.asked) < hubLinkTakeover {
		return false
	}
	l.url, l.id, l.asked = url, id, now()
	return true
}

// InternetFollower checks the internet connection with the targets the hub
// that collects from this machine tells; see metrics.InternetCheck.
type InternetFollower interface {
	FollowHub(targets string)
}

// AwayFollower sends this machine's usage to the away port of the hub that
// collects from it while that hub cannot reach it; see awaysend.Sender.
type AwayFollower interface {
	// Linked takes the id of the hub that asked, its hub.AwayHeader, empty
	// when it has no away port, and whether it proved the pairing code
	// rather than sent it, and returns the hub.AwayKeptHeader to answer
	// with, or empty.
	Linked(hubID, away string, proved bool) string
	// Asked notes that a hub that does not hold the link asked with its
	// hub.AwayHeader; it changes nothing but when the hub last asked.
	Asked(hubID, away string)
	// Status is how the hub's devices are, as its away port last told while
	// this machine is away from home; nil at home.
	Status() []hub.AwayDevice
	// Address is the host:port of the hub's away port this machine sends to
	// from away; empty while it knows none.
	Address() string
	// SentAt is when the hub's away port last took this machine's usage;
	// zero while it has not since the service started.
	SentAt() time.Time
}

// ownCode reports whether a request showed the pairing code code: by a proof
// or the code itself, as pairedOnly checked, or the code itself.
func ownCode(r *http.Request, code string) bool {
	if shown, _ := r.Context().Value(codeShown{}).(bool); shown {
		return code != ""
	}
	given := pairing.Normalize(pairing.Header(r.Header, pairing.CodeHeader))
	return code != "" && subtle.ConstantTimeCompare([]byte(given), []byte(pairing.Normalize(code))) == 1
}

// hubURL builds the hub's page address from a request, if it is from a hub.
func hubURL(r *http.Request) (string, bool) {
	value := pairing.Header(r.Header, hub.PagePortHeader)
	if value == "" {
		return "", false
	}
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return "", false
	}
	sender, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return "", false
	}
	host := sender.Addr().Unmap().WithZone("").String()
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/", true
}

// hubLinkResponse is the body of GET /api/hub.
type hubLinkResponse struct {
	// URL is the hub's page, or empty when no hub has asked yet.
	URL string `json:"url"`
	// Away is how the hub's devices are, as its away port told while this
	// machine is away from home; null at home, and empty, not null, away
	// while the hub shows no devices.
	Away []hub.AwayDevice `json:"away"`
	// AwayAddress is the host:port of the hub's away port this machine sends
	// to from away; left out while it knows none.
	AwayAddress string `json:"awayAddress,omitempty"`
	// LastSent is when the hub last had this machine's usage, in Unix
	// seconds: when the linked hub last asked at home, or when its away port
	// last took a push; left out while neither happened since the service
	// started.
	LastSent int64 `json:"lastSent,omitempty"`
}

// handler serves GET /api/hub, only to programs on this machine: the tray
// icon, not the network.
func (l *hubLink) handler(w http.ResponseWriter, r *http.Request) {
	sender, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !sender.Addr().IsLoopback() {
		http.Error(w, "only answered on this machine", http.StatusForbidden)
		return
	}
	l.mu.Lock()
	response := hubLinkResponse{URL: l.url}
	last := l.asked
	l.mu.Unlock()
	if l.away != nil {
		response.Away = l.away.Status()
		response.AwayAddress = l.away.Address()
		if sent := l.away.SentAt(); sent.After(last) {
			last = sent
		}
	}
	if !last.IsZero() {
		response.LastSent = last.Unix()
	}
	writeJSON(w, http.StatusOK, response)
}
