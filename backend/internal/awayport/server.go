package awayport

import (
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/exposed"
	"github.com/Programmer-Den/den-watcher/backend/internal/password"
)

const (
	// requestsPerMinute is how many requests each client may send a minute:
	// a phone back after a long time away sends what it kept in up to 100
	// pushes in a row.
	requestsPerMinute = 120
	// maxClients is how many clients are kept track of; past it, a new one
	// takes the place of another, so a full table keeps nobody out.
	maxClients = 10_000
)

// Listen listens on addr for the away port, over TLS with cert, with as many
// connections open at once as exposed.Listen allows.
func Listen(addr string, cert *Certificate) (net.Listener, error) {
	return exposed.Listen(addr, &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{*cert.tls},
	})
}

// NewServer returns the server for the away port, answering with handler
// at most requestsPerMinute requests of each client a minute, with short
// time limits, as anyone on the internet can connect. The errors of
// connections that fail, such as from scanners that do not speak TLS, are
// not logged: they would fill the log.
func NewServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           limit(handler, newLimiter(), time.Now),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
}

// limit answers 429 to a client that sent more than requestsPerMinute
// requests this minute, and passes the others to next.
func limit(next http.Handler, l *limiter, now func() time.Time) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.allow(clientOf(r), now()) {
			w.Header().Set("Retry-After", strconv.Itoa(60))
			http.Error(w, "too many requests; try again in a minute", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientOf is the client the request came from, as password.Client counts
// them; the zero address when it cannot be told.
func clientOf(r *http.Request) netip.Addr {
	addrPort, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return password.Client(addrPort.Addr())
}

// limiter counts the requests of each client in its current minute.
type limiter struct {
	mu      sync.Mutex
	clients map[netip.Addr]*minute
}

type minute struct {
	start    time.Time
	requests int
}

func newLimiter() *limiter {
	return &limiter{clients: map[netip.Addr]*minute{}}
}

// allow reports whether client may send another request at now, and counts
// it.
func (l *limiter) allow(client netip.Addr, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	m := l.clients[client]
	if m == nil {
		if len(l.clients) >= maxClients {
			l.sweep(now)
		}
		m = &minute{start: now}
		l.clients[client] = m
	}
	if now.Sub(m.start) >= time.Minute {
		m.start, m.requests = now, 0
	}
	m.requests++
	return m.requests <= requestsPerMinute
}

// sweep forgets the clients whose minute is over, and when none is, one of
// them, as Go walks the table from a random place.
func (l *limiter) sweep(now time.Time) {
	for client, m := range l.clients {
		if now.Sub(m.start) >= time.Minute {
			delete(l.clients, client)
		}
	}
	for client := range l.clients {
		if len(l.clients) < maxClients {
			return
		}
		delete(l.clients, client)
	}
}
