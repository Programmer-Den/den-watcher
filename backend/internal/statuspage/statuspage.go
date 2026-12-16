// Package statuspage serves the remote status page: a minimal page, on a
// port of its own, that tells whether each device is online and how many
// alerts it has, and nothing else. It is meant to be reachable from the
// internet, so it answers only over HTTPS, shows the devices only after the
// password is given, and limits how often each client may ask and guess.
package statuspage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/password"
)

// State tells whether a device answers.
type State string

const (
	// Online is a device that answers, and the hub itself.
	Online State = "online"
	// Offline is a server that does not answer: an outage.
	Offline State = "offline"
	// Off is a PC or phone that does not answer, as it is switched off,
	// asleep or away: not in use, no outage.
	Off State = "off"
)

// Device is what the page shows of a device: its name, whether it answers,
// how many alerts it has and when the hub last had its usage, and nothing
// more.
type Device struct {
	Name   string
	State  State
	Alerts int
	// LastSent is when the hub last had the device's usage; zero for the hub
	// itself and a device it has none of yet.
	LastSent time.Time
}

// Password guards the page. It is set and changed on the hub's own page.
type Password interface {
	IsSet(ctx context.Context) (bool, error)
	// Check checks the password sent from the client at from; each client
	// checks one at a time, and a wrong one is answered late.
	Check(ctx context.Context, from netip.Addr, password string) error
	Change(ctx context.Context, password string) error
}

const (
	// sessionCookie names the cookie that keeps a visitor signed in.
	sessionCookie = "status_session"
	// sessionLife is how long a visitor stays signed in.
	sessionLife = 30 * 24 * time.Hour
	// knownCookie names the cookie that marks a known browser, one that
	// signed in before, which wrong passwords from other clients do not
	// keep from signing in again.
	knownCookie = "status_known"
	// knownLife is how long a browser stays known after it last signed in.
	knownLife = 365 * 24 * time.Hour
	// maxKnown is how many browsers are known at most; a new one past it
	// takes the place of the one that would be forgotten first.
	maxKnown = 100
	// maxSessions is how many visitors may be signed in at once; signing in
	// past it ends the session that would end first.
	maxSessions = 100
	// maxFormBytes is the largest sign-in form.
	maxFormBytes = 4096
)

// Page is the remote status page.
type Page struct {
	devices  func(context.Context) []Device
	password Password
	limits   *limiter
	// proxies are the addresses of the proxies trusted to name the client
	// in X-Forwarded-For.
	proxies []netip.Prefix
	// now is time.Now, but for the tests.
	now func() time.Time

	// mu guards sessions and known.
	mu sync.Mutex
	// sessions are the signed-in visitors: when each session ends, by the
	// SHA-256 of its cookie, so the cookies themselves are not kept.
	sessions map[[sha256.Size]byte]time.Time
	// known are the known browsers, when each is forgotten, by the SHA-256
	// of its cookie. They are kept until the program stops, as the
	// sessions are.
	known map[[sha256.Size]byte]time.Time
}

// New returns the page, which shows devices once password is given. A
// request from one of proxies, such as an HTTPS gateway that serves the page
// under a path of its own, is from the client its X-Forwarded-For names.
func New(devices func(context.Context) []Device, password Password, proxies ...netip.Prefix) *Page {
	return &Page{
		devices:  devices,
		password: password,
		limits:   newLimiter(),
		proxies:  proxies,
		now:      time.Now,
		sessions: map[[sha256.Size]byte]time.Time{},
		known:    map[[sha256.Size]byte]time.Time{},
	}
}

// PasswordSet reports whether the password has been chosen; until it is, the
// page shows no devices.
func (p *Page) PasswordSet(ctx context.Context) (bool, error) {
	return p.password.IsSet(ctx)
}

// ChangePassword sets the password, and signs out every visitor, so only
// the new one opens the page.
func (p *Page) ChangePassword(ctx context.Context, newPassword string) error {
	if err := p.password.Change(ctx, newPassword); err != nil {
		return err
	}
	p.mu.Lock()
	clear(p.sessions)
	p.mu.Unlock()
	return nil
}

// Handler returns the page's handler: GET / shows the devices to a signed-in
// visitor and asks everyone else for the password, POST /login signs in and
// POST /logout signs out. Every other path is not found.
func (p *Page) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", p.show)
	mux.HandleFunc("POST /login", p.login)
	mux.HandleFunc("POST /logout", p.logout)
	return withHeaders(p.limited(mux))
}

// limited answers 429 Too Many Requests to a client that asks too often.
func (p *Page) limited(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !p.limits.allow(p.clientOf(r), p.now()) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "too many requests; try again in a minute", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// show serves GET /: the devices, or the sign-in form.
func (p *Page) show(w http.ResponseWriter, r *http.Request) {
	text := messagesFor(r.Header.Get("Accept-Language"))
	if p.signedIn(r) {
		p.render(w, r, http.StatusOK, statusView(text, p.devices(r.Context()), p.now()))
		return
	}
	set, err := p.password.IsSet(r.Context())
	if err != nil {
		slog.Error("read whether the status page password is set", "error", err)
		p.render(w, r, http.StatusInternalServerError, loginView(text, text.Failed, false))
		return
	}
	if !set {
		p.render(w, r, http.StatusOK, loginView(text, text.NotSet, false))
		return
	}
	p.render(w, r, http.StatusOK, loginView(text, "", true))
}

// login serves POST /login: signs in with the password from the form.
func (p *Page) login(w http.ResponseWriter, r *http.Request) {
	text := messagesFor(r.Header.Get("Accept-Language"))
	if !p.sameOrigin(r) {
		http.Error(w, "sign in from the status page itself", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		p.render(w, r, http.StatusBadRequest, loginView(text, text.Failed, true))
		return
	}
	client := p.clientOf(r)
	now := p.now()
	if !p.limits.guess(client, now, p.knownBrowser(r)) {
		w.Header().Set("Retry-After", retryAfter(lockout))
		p.render(w, r, http.StatusTooManyRequests, loginView(text, text.TooMany, true))
		return
	}
	err := p.password.Check(r.Context(), client, r.PostForm.Get("password"))
	switch {
	case errors.Is(err, password.ErrNotSet):
		p.limits.refund(client)
		p.render(w, r, http.StatusForbidden, loginView(text, text.NotSet, false))
		return
	case errors.Is(err, password.ErrWrong):
		p.render(w, r, http.StatusUnauthorized, loginView(text, text.Wrong, true))
		return
	case err != nil:
		p.limits.refund(client)
		slog.Error("check the status page password", "error", err)
		p.render(w, r, http.StatusInternalServerError, loginView(text, text.Failed, true))
		return
	}
	p.limits.succeeded(client)

	token, err := p.startSession(now)
	if err != nil {
		slog.Error("start a session on the status page", "error", err)
		p.render(w, r, http.StatusInternalServerError, loginView(text, text.Failed, true))
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		MaxAge:   int(sessionLife / time.Second),
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	if known, err := p.rememberBrowser(r, now); err != nil {
		slog.Error("remember a browser on the status page", "error", err)
	} else {
		http.SetCookie(w, &http.Cookie{
			Name:     knownCookie,
			Value:    known,
			MaxAge:   int(knownLife / time.Second),
			Secure:   true,
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
	}
	p.seeOther(w, r)
}

// logout serves POST /logout: ends the visitor's session.
func (p *Page) logout(w http.ResponseWriter, r *http.Request) {
	if !p.sameOrigin(r) {
		http.Error(w, "sign out from the status page itself", http.StatusForbidden)
		return
	}
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		p.mu.Lock()
		delete(p.sessions, sha256.Sum256([]byte(cookie.Value)))
		p.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		MaxAge:   -1,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	p.seeOther(w, r)
}

// startSession returns the cookie of a new session that ends sessionLife
// after now.
func (p *Page) startSession(now time.Time) (string, error) {
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(random)

	p.mu.Lock()
	defer p.mu.Unlock()
	for key, ends := range p.sessions {
		if !now.Before(ends) {
			delete(p.sessions, key)
		}
	}
	if len(p.sessions) >= maxSessions {
		var first [sha256.Size]byte
		var firstEnds time.Time
		for key, ends := range p.sessions {
			if firstEnds.IsZero() || ends.Before(firstEnds) {
				first, firstEnds = key, ends
			}
		}
		delete(p.sessions, first)
	}
	p.sessions[sha256.Sum256([]byte(token))] = now.Add(sessionLife)
	return token, nil
}

// signedIn reports whether the request carries the cookie of a session that
// has not ended.
func (p *Page) signedIn(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	key := sha256.Sum256([]byte(cookie.Value))
	p.mu.Lock()
	defer p.mu.Unlock()
	ends, ok := p.sessions[key]
	if ok && !p.now().Before(ends) {
		delete(p.sessions, key)
		return false
	}
	return ok
}

// knownBrowser reports whether the request carries the cookie of a known
// browser that has not been forgotten.
func (p *Page) knownBrowser(r *http.Request) bool {
	cookie, err := r.Cookie(knownCookie)
	if err != nil {
		return false
	}
	key := sha256.Sum256([]byte(cookie.Value))
	p.mu.Lock()
	defer p.mu.Unlock()
	forgotten, ok := p.known[key]
	return ok && p.now().Before(forgotten)
}

// rememberBrowser keeps the browser that sent r, which just signed in, known
// for knownLife after now, and returns the cookie that marks it: the one it
// sent when it is known already, or a new one.
func (p *Page) rememberBrowser(r *http.Request, now time.Time) (string, error) {
	token := ""
	if cookie, err := r.Cookie(knownCookie); err == nil {
		p.mu.Lock()
		_, ok := p.known[sha256.Sum256([]byte(cookie.Value))]
		p.mu.Unlock()
		if ok {
			token = cookie.Value
		}
	}
	if token == "" {
		random := make([]byte, 32)
		if _, err := rand.Read(random); err != nil {
			return "", err
		}
		token = base64.RawURLEncoding.EncodeToString(random)
	}
	key := sha256.Sum256([]byte(token))

	p.mu.Lock()
	defer p.mu.Unlock()
	for k, forgotten := range p.known {
		if !now.Before(forgotten) {
			delete(p.known, k)
		}
	}
	if _, ok := p.known[key]; !ok && len(p.known) >= maxKnown {
		var first [sha256.Size]byte
		var firstForgotten time.Time
		for k, forgotten := range p.known {
			if firstForgotten.IsZero() || forgotten.Before(firstForgotten) {
				first, firstForgotten = k, forgotten
			}
		}
		delete(p.known, first)
	}
	p.known[key] = now.Add(knownLife)
	return token, nil
}

// render writes the page from view.
func (p *Page) render(w http.ResponseWriter, r *http.Request, status int, v view) {
	v.Base = p.base(r)
	var body bytes.Buffer
	if err := pageTemplate.Execute(&body, v); err != nil {
		slog.Error("render the status page", "error", err)
		http.Error(w, "could not show the page", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}

// sameOrigin reports whether a form was sent from this page rather than from
// another site. Browsers tell where a form was sent from in Sec-Fetch-Site,
// and older ones in Origin; a request with neither, from a program, has no
// cookie of a visitor to misuse.
func (p *Page) sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin"
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	// A gateway may send the page's own name for the host it was asked
	// for, and its public one in X-Forwarded-Host.
	return u.Host == r.Host || p.fromProxy(r) && u.Host == lastValue(r.Header.Values("X-Forwarded-Host"))
}

// fromProxy reports whether the request came on a connection from one of
// the trusted proxies.
func (p *Page) fromProxy(r *http.Request) bool {
	addrPort, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	addr := addrPort.Addr().Unmap()
	for _, proxy := range p.proxies {
		if proxy.Contains(addr) {
			return true
		}
	}
	return false
}

// lastValue is the last entry of a header's comma-separated values: the
// one the nearest proxy added.
func lastValue(values []string) string {
	if len(values) == 0 {
		return ""
	}
	last := values[len(values)-1]
	return strings.TrimSpace(last[strings.LastIndex(last, ",")+1:])
}

// safePrefix is a path a gateway may serve the page under: slash-separated
// letters, digits and -._~ only, so it cannot break out of the page's
// links.
var safePrefix = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)+$`)

// base is what the page's links start with: empty, so they are relative,
// or the path a trusted gateway names in X-Forwarded-Prefix and a slash,
// so the page also works when the gateway is asked for that path without
// its trailing slash.
func (p *Page) base(r *http.Request) string {
	if !p.fromProxy(r) {
		return ""
	}
	prefix := strings.TrimSuffix(lastValue(r.Header.Values("X-Forwarded-Prefix")), "/")
	if !safePrefix.MatchString(prefix) {
		return ""
	}
	return prefix + "/"
}

// clientOf returns the address of the TCP connection the request came on,
// not one from a header a client could fake; only when that is a trusted
// proxy, the last address in X-Forwarded-For, the one the proxy added.
func (p *Page) clientOf(r *http.Request) netip.Addr {
	addrPort, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	addr := addrPort.Addr().Unmap()
	if p.fromProxy(r) {
		if client, err := netip.ParseAddr(lastValue(r.Header.Values("X-Forwarded-For"))); err == nil {
			return client.Unmap()
		}
	}
	return addr
}

// seeOther sends the browser back to the page with a relative address, or
// the gateway's path, so it stays under the path a gateway serves it at.
func (p *Page) seeOther(w http.ResponseWriter, r *http.Request) {
	location := p.base(r)
	if location == "" {
		location = "./"
	}
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusSeeOther)
}

// withHeaders adds the headers every answer carries. The page loads nothing
// but its own style, is never shown in a frame, never kept in a cache, never
// listed by a search engine and never tells another site where a visitor
// came from. Within the page, browsers still name it as the origin of its
// forms, which sameOrigin checks.
func withHeaders(next http.Handler) http.Handler {
	policy := "default-src 'none'; style-src '" + styleHash + "'; img-src data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", policy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
