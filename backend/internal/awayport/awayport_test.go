package awayport

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestTheCertificateKeepsItsPin(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	first, err := OpenCertificate(ctx, db, now)
	if err != nil {
		t.Fatalf("OpenCertificate() error = %v", err)
	}
	later := now.Add(24 * time.Hour)
	again, err := OpenCertificate(ctx, db, later)
	if err != nil {
		t.Fatalf("OpenCertificate() again error = %v", err)
	}
	if first.Pin == "" || again.Pin != first.Pin {
		t.Errorf("pin = %q, then %q; want the same, as the key is kept", first.Pin, again.Pin)
	}
	sum := sha256.Sum256(again.tls.Leaf.RawSubjectPublicKeyInfo)
	if want := base64.StdEncoding.EncodeToString(sum[:]); again.Pin != want {
		t.Errorf("pin = %q, want the SHA-256 of the public key %q", again.Pin, want)
	}
	if leaf := again.tls.Leaf; !leaf.NotBefore.Before(later) || leaf.NotAfter.Before(later.AddDate(50, 0, 0)) {
		t.Errorf("valid from %v to %v, want from before now for decades", leaf.NotBefore, leaf.NotAfter)
	}
	if other, err := OpenCertificate(ctx, openDB(t), now); err != nil || other.Pin == first.Pin {
		t.Errorf("another hub's pin = %q, %v; want its own", other.Pin, err)
	}
}

func TestTheAwayPortServesOverTLS(t *testing.T) {
	cert, err := OpenCertificate(context.Background(), openDB(t), time.Now())
	if err != nil {
		t.Fatalf("OpenCertificate() error = %v", err)
	}
	listener, err := Listen("127.0.0.1:0", cert)
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	server := NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	var seen string
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		// As the app does: only a certificate with the pinned key, checked in
		// VerifyConnection instead of by a certificate authority.
		InsecureSkipVerify: true, //nolint:gosec // The key is pinned in VerifyConnection.
		VerifyConnection: func(state tls.ConnectionState) error {
			sum := sha256.Sum256(state.PeerCertificates[0].RawSubjectPublicKeyInfo)
			seen = base64.StdEncoding.EncodeToString(sum[:])
			if seen != cert.Pin {
				return errors.New("not the pinned key")
			}
			return nil
		},
	}}}
	resp, err := client.Get("https://" + listener.Addr().String() + "/")
	if err != nil {
		t.Fatalf("GET error = %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || seen != cert.Pin {
		t.Errorf("GET = %d with pin %q, want 200 with %q", resp.StatusCode, seen, cert.Pin)
	}
}

func TestAClientMaySendSoManyRequestsAMinute(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	handler := limit(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), newLimiter(), func() time.Time { return now })
	send := func(from string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/phone/minutes", nil)
		req.RemoteAddr = from
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	for i := range requestsPerMinute {
		if code := send("203.0.113.5:4000"); code != http.StatusOK {
			t.Fatalf("request %d = %d, want 200", i+1, code)
		}
	}
	if code := send("203.0.113.5:4001"); code != http.StatusTooManyRequests {
		t.Errorf("request %d = %d, want 429", requestsPerMinute+1, code)
	}
	if code := send("198.51.100.7:4000"); code != http.StatusOK {
		t.Errorf("another client's request = %d, want 200", code)
	}
	now = now.Add(time.Minute)
	if code := send("203.0.113.5:4000"); code != http.StatusOK {
		t.Errorf("request a minute later = %d, want 200", code)
	}
}

func TestAFullTableOfClientsKeepsNobodyOut(t *testing.T) {
	l := newLimiter()
	now := time.Now()
	for i := range maxClients {
		l.allow(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}), now)
	}
	if !l.allow(netip.MustParseAddr("203.0.113.5"), now) {
		t.Error("a new client was refused while the table was full")
	}
	if len(l.clients) > maxClients {
		t.Errorf("%d clients kept, want at most %d", len(l.clients), maxClients)
	}
	// A minute later the full table is swept of the clients whose minute is over.
	if !l.allow(netip.MustParseAddr("203.0.113.6"), now.Add(time.Minute)) || len(l.clients) > 2 {
		t.Errorf("%d clients kept a minute later, want the 2 of this minute", len(l.clients))
	}
}
