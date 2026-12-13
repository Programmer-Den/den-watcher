package statuspage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/password"
)

// fakePassword answers at once, without the wait of the real one.
type fakePassword struct {
	mu   sync.Mutex
	word string
	// wrongDelay is how late a wrong password is answered, as the real one
	// does.
	wrongDelay time.Duration
}

func (f *fakePassword) IsSet(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.word != "", nil
}

func (f *fakePassword) Check(_ context.Context, _ netip.Addr, given string) error {
	f.mu.Lock()
	word, delay := f.word, f.wrongDelay
	f.mu.Unlock()
	switch {
	case word == "":
		return password.ErrNotSet
	case given != word:
		time.Sleep(delay)
		return password.ErrWrong
	}
	return nil
}

func (f *fakePassword) Change(_ context.Context, word string) error {
	if err := password.CheckNew(word); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.word = word
	return nil
}

var testDevices = []Device{
	{Name: "", State: Online, Alerts: 0},
	{Name: "NAS <b>", State: Offline, Alerts: 2},
	{Name: "Office PC", State: Off, Alerts: 1},
}

func newTestPage(t *testing.T, word string) (*Page, http.Handler) {
	t.Helper()
	page := New(func(context.Context) []Device { return testDevices }, &fakePassword{word: word})
	return page, page.Handler()
}

// send sends a request from the client at from, with the cookie when it is
// not empty.
func send(h http.Handler, method, target, from, cookie string, form url.Values) *httptest.ResponseRecorder {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	r := httptest.NewRequest(method, target, body)
	r.RemoteAddr = from + ":40000"
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie}) //nolint:gosec // a cookie the test sends, not one set
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func signIn(t *testing.T, h http.Handler, from, word string) string {
	t.Helper()
	w := send(h, http.MethodPost, "https://status.example/login", from, "", url.Values{"password": {word}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "./" {
		t.Fatalf("POST /login = %d to %q, want 303 to ./ (relative, for a page under a path); body %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie {
			if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Errorf("session cookie %+v, want Secure, HttpOnly and SameSite=Strict", c)
			}
			return c.Value
		}
	}
	t.Fatal("POST /login set no session cookie")
	return ""
}

func TestTheDevicesShowOnlyAfterSigningIn(t *testing.T) {
	_, h := newTestPage(t, "correct horse")

	w := send(h, http.MethodGet, "/", "203.0.113.5", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `name="password"`) {
		t.Fatalf("GET / signed out = %d, want the sign-in form; body %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "Office PC") {
		t.Fatal("GET / signed out shows a device")
	}

	w = send(h, http.MethodPost, "/login", "203.0.113.5", "", url.Values{"password": {"wrong one"}})
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "The password is wrong.") {
		t.Errorf("POST /login with a wrong password = %d, want 401 saying so; body %s", w.Code, w.Body)
	}

	cookie := signIn(t, h, "203.0.113.5", "correct horse")
	body := send(h, http.MethodGet, "/", "203.0.113.5", cookie, nil).Body.String()
	for _, want := range []string{"Host Hub", "NAS &lt;b&gt;", "Office PC", "1 of 3 online", "Offline", "Switched off", "2 alerts", "1 alert", "No alerts", `http-equiv="refresh"`} {
		if !strings.Contains(body, want) {
			t.Errorf("signed-in page lacks %q; body %s", want, body)
		}
	}

	if w := send(h, http.MethodPost, "/logout", "203.0.113.5", cookie, url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("POST /logout = %d, want 303", w.Code)
	}
	if body := send(h, http.MethodGet, "/", "203.0.113.5", cookie, nil).Body.String(); strings.Contains(body, "Office PC") {
		t.Error("the page still shows the devices after signing out")
	}
}

func TestWithoutAPasswordNobodyCanSignIn(t *testing.T) {
	_, h := newTestPage(t, "")
	w := send(h, http.MethodGet, "/", "203.0.113.5", "", nil)
	if strings.Contains(w.Body.String(), `name="password"`) || !strings.Contains(w.Body.String(), "No password is set yet") {
		t.Errorf("GET / without a password: body %s, want no form and why", w.Body)
	}
	w = send(h, http.MethodPost, "/login", "203.0.113.5", "", url.Values{"password": {""}})
	if w.Code != http.StatusForbidden {
		t.Errorf("POST /login without a password = %d, want 403", w.Code)
	}
}

func TestChangingThePasswordSignsEveryoneOut(t *testing.T) {
	page, h := newTestPage(t, "correct horse")
	cookie := signIn(t, h, "203.0.113.5", "correct horse")

	if err := page.ChangePassword(context.Background(), "battery staple"); err != nil {
		t.Fatalf("ChangePassword() error = %v", err)
	}
	if body := send(h, http.MethodGet, "/", "203.0.113.5", cookie, nil).Body.String(); strings.Contains(body, "Office PC") {
		t.Error("an old session still shows the devices after the password changed")
	}
	signIn(t, h, "203.0.113.5", "battery staple")
}

func TestASessionEnds(t *testing.T) {
	page, h := newTestPage(t, "correct horse")
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	page.now = func() time.Time { return now }
	cookie := signIn(t, h, "203.0.113.5", "correct horse")

	now = now.Add(sessionLife)
	if body := send(h, http.MethodGet, "/", "203.0.113.5", cookie, nil).Body.String(); strings.Contains(body, "Office PC") {
		t.Error("a session still shows the devices once it ended")
	}
}

func TestWrongPasswordsLockAClientOut(t *testing.T) {
	page, h := newTestPage(t, "correct horse")
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	page.now = func() time.Time { return now }

	for range maxWrong {
		send(h, http.MethodPost, "/login", "203.0.113.5", "", url.Values{"password": {"guess"}})
	}
	w := send(h, http.MethodPost, "/login", "203.0.113.5", "", url.Values{"password": {"correct horse"}})
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("POST /login after %d wrong passwords = %d, want 429", maxWrong, w.Code)
	}
	// Another client is not held up.
	signIn(t, h, "198.51.100.7", "correct horse")

	now = now.Add(lockout)
	signIn(t, h, "203.0.113.5", "correct horse")
}

func TestGuessesSentAtOnceCountBeforeTheyAreAnswered(t *testing.T) {
	page := New(func(context.Context) []Device { return testDevices }, &fakePassword{word: "correct horse", wrongDelay: 50 * time.Millisecond})
	h := page.Handler()

	const sent = 20
	codes := make(chan int, sent)
	var wg sync.WaitGroup
	for range sent {
		wg.Go(func() {
			codes <- send(h, http.MethodPost, "/login", "203.0.113.5", "", url.Values{"password": {"guess"}}).Code
		})
	}
	wg.Wait()
	close(codes)
	checked := 0
	for code := range codes {
		if code == http.StatusUnauthorized {
			checked++
		}
	}
	if checked != maxWrong {
		t.Errorf("%d of %d guesses sent at once were checked, want %d", checked, sent, maxWrong)
	}
}

func TestARightPasswordOrNoneDoesNotUseUpGuesses(t *testing.T) {
	page, h := newTestPage(t, "")
	for range maxWrong + 1 {
		send(h, http.MethodPost, "/login", "203.0.113.5", "", url.Values{"password": {"guess"}})
	}
	if err := page.ChangePassword(context.Background(), "correct horse"); err != nil {
		t.Fatalf("ChangePassword() error = %v", err)
	}
	for range maxWrongAll + 1 {
		signIn(t, h, "198.51.100.7", "correct horse")
	}
	signIn(t, h, "203.0.113.5", "correct horse")
}

func TestWrongPasswordsFromManyClientsStopAllGuesses(t *testing.T) {
	page, h := newTestPage(t, "correct horse")
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	page.now = func() time.Time { return now }

	for i := range maxWrongAll {
		from := netip.AddrFrom4([4]byte{203, 0, 113, byte(i)}).String()
		send(h, http.MethodPost, "/login", from, "", url.Values{"password": {"guess"}})
	}
	if w := send(h, http.MethodPost, "/login", "198.51.100.7", "", url.Values{"password": {"correct horse"}}); w.Code != http.StatusTooManyRequests {
		t.Fatalf("POST /login after %d wrong passwords from many clients = %d, want 429", maxWrongAll, w.Code)
	}
	now = now.Add(allWindow)
	signIn(t, h, "198.51.100.7", "correct horse")
}

func TestAClientThatAsksTooOftenWaits(t *testing.T) {
	page, h := newTestPage(t, "correct horse")
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	page.now = func() time.Time { return now }

	for i := range requestsPerMinute {
		if w := send(h, http.MethodGet, "/", "2001:db8::1", "", nil); w.Code != http.StatusOK {
			t.Fatalf("request %d = %d, want 200", i+1, w.Code)
		}
	}
	if w := send(h, http.MethodGet, "/", "2001:db8::2", "", nil); w.Code != http.StatusTooManyRequests {
		t.Errorf("request %d from the same /64 = %d, want 429", requestsPerMinute+1, w.Code)
	}
	now = now.Add(time.Minute)
	if w := send(h, http.MethodGet, "/", "2001:db8::1", "", nil); w.Code != http.StatusOK {
		t.Errorf("request a minute later = %d, want 200", w.Code)
	}
}

func TestOnlyThePageIsServed(t *testing.T) {
	_, h := newTestPage(t, "correct horse")
	for _, target := range []string{"/api/devices", "/index.html", "/login", "/favicon.ico"} {
		if w := send(h, http.MethodGet, target, "203.0.113.5", "", nil); w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s = %d, want 404 or 405", target, w.Code)
		}
	}
}

func TestAFormFromAnotherSiteIsRefused(t *testing.T) {
	_, h := newTestPage(t, "correct horse")
	for _, tt := range []struct {
		headers map[string]string
		want    int
	}{
		{map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, http.StatusForbidden},
		{map[string]string{"Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
		{map[string]string{"Origin": "https://status.example"}, http.StatusSeeOther},
		// Browsers send Origin: null with a strict Referrer-Policy.
		{map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "null"}, http.StatusSeeOther},
	} {
		r := httptest.NewRequest(http.MethodPost, "https://status.example/login", strings.NewReader("password=correct+horse"))
		r.RemoteAddr = "203.0.113.5:40000"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for name, value := range tt.headers {
			r.Header.Set(name, value)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tt.want {
			t.Errorf("POST /login with %v = %d, want %d", tt.headers, w.Code, tt.want)
		}
	}
}

func TestTheHeadersAllowOnlyThePagesOwnStyle(t *testing.T) {
	_, h := newTestPage(t, "correct horse")
	w := send(h, http.MethodGet, "/", "203.0.113.5", "", nil)
	for name, want := range map[string]string{
		"X-Frame-Options": "DENY",
		"Referrer-Policy": "same-origin",
		"X-Robots-Tag":    "noindex, nofollow",
		"Cache-Control":   "no-store",
	} {
		if got := w.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	match := regexp.MustCompile(`(?s)<style>(.*)</style>`).FindStringSubmatch(w.Body.String())
	if match == nil {
		t.Fatal("the page has no style")
	}
	sum := sha256.Sum256([]byte(match[1]))
	want := "style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	if policy := w.Header().Get("Content-Security-Policy"); !strings.Contains(policy, want) || !strings.Contains(policy, "default-src 'none'") {
		t.Errorf("Content-Security-Policy = %q, want default-src 'none' and %s", policy, want)
	}
}

func TestTheBrowsersLanguageIsPicked(t *testing.T) {
	for header, want := range map[string]string{
		"":                        "en",
		"de-DE,de;q=0.9,en;q=0.8": "de",
		"nl,fr;q=0.5,es;q=0.7":    "es",
		"es;q=0,fr-CA":            "fr",
		"en-US,en;q=0.9":          "en",
		"zh-CN, x;q=bad":          "en",
	} {
		if got := messagesFor(header).Lang; got != want {
			t.Errorf("messagesFor(%q) = %s, want %s", header, got, want)
		}
	}
}

func TestAKnownBrowserSignsInWhileManyClientsGuess(t *testing.T) {
	page, h := newTestPage(t, "correct horse")
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	page.now = func() time.Time { return now }

	w := send(h, http.MethodPost, "https://status.example/login", "198.51.100.7", "", url.Values{"password": {"correct horse"}})
	var known string
	for _, c := range w.Result().Cookies() {
		if c.Name == knownCookie {
			if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Errorf("known cookie %+v, want Secure, HttpOnly and SameSite=Strict", c)
			}
			known = c.Value
		}
	}
	if known == "" {
		t.Fatal("POST /login set no known cookie")
	}

	for i := range maxWrongAll {
		from := netip.AddrFrom4([4]byte{203, 0, 113, byte(i)}).String()
		send(h, http.MethodPost, "/login", from, "", url.Values{"password": {"guess"}})
	}
	// From another network, as a phone away from home.
	login := func(cookie string) int {
		r := httptest.NewRequest(http.MethodPost, "https://status.example/login", strings.NewReader(url.Values{"password": {"correct horse"}}.Encode()))
		r.RemoteAddr = "192.0.2.44:40000"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: knownCookie, Value: cookie}) //nolint:gosec // a cookie the test sends, not one set
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if code := login(""); code != http.StatusTooManyRequests {
		t.Errorf("POST /login of an unknown browser after %d wrong passwords from many clients = %d, want 429", maxWrongAll, code)
	}
	if code := login("made-up"); code != http.StatusTooManyRequests {
		t.Errorf("POST /login with a made-up known cookie = %d, want 429", code)
	}
	if code := login(known); code != http.StatusSeeOther {
		t.Errorf("POST /login of the known browser = %d, want 303", code)
	}
}

func TestAFullTableOfClientsMakesRoomForANewOne(t *testing.T) {
	l := newLimiter()
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	for i := range maxClients {
		l.allow(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}), now)
	}
	// Many clients guessed wrong meanwhile, so only a known browser may.
	l.allStart, l.allWrong = now, maxWrongAll
	owner := netip.MustParseAddr("198.51.100.7")
	if !l.guess(owner, now, true) {
		t.Error("guess() of a known browser from a new address while the table is full = false, want true")
	}
	if l.guess(netip.MustParseAddr("198.51.100.8"), now, false) {
		t.Error("guess() of an unknown browser after the wrong passwords of all clients = true, want false")
	}
	if len(l.clients) != maxClients {
		t.Errorf("the table keeps %d clients, want %d", len(l.clients), maxClients)
	}
	// A client that asks too often is still told so while the table is full.
	for range requestsPerMinute {
		l.allow(owner, now)
	}
	if l.clients[owner] == nil || l.allow(owner, now) {
		t.Error("allow() past the requests a minute while the table is full = true, want false")
	}
}

func TestEvictForgetsTheClientSeenLongestAgo(t *testing.T) {
	l := newLimiter()
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	// Fewer clients than evict looks at, so it looks at all of them.
	idle := netip.MustParseAddr("10.0.0.1")
	guessed := netip.MustParseAddr("10.0.0.2")
	busy := netip.MustParseAddr("10.0.0.3")
	l.allow(idle, now.Add(-10*time.Minute))
	l.allow(guessed, now.Add(-20*time.Minute))
	l.guess(guessed, now.Add(-5*time.Minute), false)
	l.allow(busy, now)

	l.evict()
	if l.clients[idle] != nil || l.clients[guessed] == nil || l.clients[busy] == nil {
		t.Errorf("evict() kept %v, want the one that guessed 5 minutes ago and the one that asked now", slices.Collect(maps.Keys(l.clients)))
	}
}

func TestAFullTableOfClientsIsSweptNowAndThen(t *testing.T) {
	l := newLimiter()
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	for i := range maxClients {
		l.allow(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}), now)
	}
	// The table was swept a moment ago, so it is not swept again yet, even
	// though its clients need not be kept any more: the new one takes the
	// place of one of them.
	now = now.Add(lockout)
	l.swept = now.Add(-sweepEvery / 2)
	l.allow(netip.MustParseAddr("198.51.100.7"), now)
	if len(l.clients) != maxClients {
		t.Fatalf("the table keeps %d clients right after a sweep, want %d", len(l.clients), maxClients)
	}
	now = now.Add(sweepEvery)
	l.allow(netip.MustParseAddr("198.51.100.8"), now)
	if len(l.clients) != 1 {
		t.Fatalf("the table keeps %d clients once it may be swept again, want only the new one", len(l.clients))
	}
}

func TestOnlyATrustedProxyNamesTheClient(t *testing.T) {
	page := New(func(context.Context) []Device { return testDevices }, &fakePassword{}, netip.MustParsePrefix("172.16.0.0/12"))
	tests := []struct {
		remote, forwarded, want string
	}{
		{"172.18.0.1:40000", "198.51.100.7", "198.51.100.7"},
		{"172.18.0.1:40000", "10.0.0.1, 198.51.100.8", "198.51.100.8"},
		{"172.18.0.1:40000", "", "172.18.0.1"},
		{"172.18.0.1:40000", "not an address", "172.18.0.1"},
		{"203.0.113.5:40000", "198.51.100.7", "203.0.113.5"},
	}
	for _, tt := range tests {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = tt.remote
		if tt.forwarded != "" {
			r.Header.Set("X-Forwarded-For", tt.forwarded)
		}
		if got := page.clientOf(r).String(); got != tt.want {
			t.Errorf("from %s with X-Forwarded-For %q: client %s, want %s", tt.remote, tt.forwarded, got, tt.want)
		}
	}
}

func TestATrustedGatewayNamesThePathAndHost(t *testing.T) {
	page := New(func(context.Context) []Device { return testDevices }, &fakePassword{word: "pw"}, netip.MustParsePrefix("172.16.0.0/12"))
	h := page.Handler()
	tests := []struct {
		remote, prefix, want string
	}{
		{"172.18.0.1", "/status", "/status/"},
		{"172.18.0.1", "/status/", "/status/"},
		{"172.18.0.1", "/a/b", "/a/b/"},
		{"172.18.0.1", `/x"><script>`, ""},
		{"172.18.0.1", "//evil.example", ""},
		{"172.18.0.1", "", ""},
		{"203.0.113.5", "/status", ""},
	}
	for _, tt := range tests {
		r := httptest.NewRequest(http.MethodGet, "https://status.example/", nil)
		r.RemoteAddr = tt.remote + ":40000"
		r.Header.Set("X-Forwarded-Prefix", tt.prefix)
		if got := page.base(r); got != tt.want {
			t.Errorf("from %s with X-Forwarded-Prefix %q: base %q, want %q", tt.remote, tt.prefix, got, tt.want)
		}
	}

	// Signing in through the gateway goes back to its path, and the form
	// posts there, so /status without the slash works too.
	r := httptest.NewRequest(http.MethodPost, "https://den-watcher:9443/login", strings.NewReader("password=pw"))
	r.RemoteAddr = "172.18.0.1:40000"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://home.example.org")
	r.Header.Set("X-Forwarded-Host", "home.example.org")
	r.Header.Set("X-Forwarded-Prefix", "/status")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/status/" {
		t.Fatalf("POST /login through the gateway = %d to %q, want 303 to /status/; body %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Path != "" {
			t.Errorf("cookie %s has Path %q, want none, so it stays under the gateway's path", cookie.Name, cookie.Path)
		}
	}
	r = httptest.NewRequest(http.MethodGet, "https://den-watcher:9443/", nil)
	r.RemoteAddr = "172.18.0.1:40000"
	r.Header.Set("X-Forwarded-Prefix", "/status")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `action="/status/login"`) {
		t.Errorf("the sign-in form does not post to /status/login: %s", w.Body)
	}

	// The forwarded host counts only from the gateway.
	r = httptest.NewRequest(http.MethodPost, "https://den-watcher:9443/login", strings.NewReader("password=pw"))
	r.RemoteAddr = "203.0.113.5:40000"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://home.example.org")
	r.Header.Set("X-Forwarded-Host", "home.example.org")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("POST /login from another site naming its host in X-Forwarded-Host = %d, want 403", w.Code)
	}
}

func TestEachDeviceTellsWhenItLastSent(t *testing.T) {
	now := time.Date(2026, 12, 13, 19, 30, 0, 0, time.UTC)
	view := statusView(languages[1], []Device{
		{Name: "Hub", State: Online},
		{Name: "Phone", State: Off, LastSent: now.Add(-time.Hour)},
		{Name: "NAS", State: Offline, LastSent: time.Date(2026, 12, 11, 7, 5, 0, 0, time.UTC)},
	}, now)
	got := []string{view.Devices[0].LastSent, view.Devices[1].LastSent, view.Devices[2].LastSent}
	want := []string{"", "Zuletzt gesendet: 18:30", "Zuletzt gesendet: 11.12.2026 07:05"}
	if !slices.Equal(got, want) {
		t.Errorf("last sent = %q, want %q", got, want)
	}
	var body bytes.Buffer
	if err := pageTemplate.Execute(&body, view); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body.String(), `<span class="last">Zuletzt gesendet: 18:30</span>`) || strings.Count(body.String(), `class="last"`) != 2 {
		t.Errorf("the page shows the times as %s", body.String())
	}
}
