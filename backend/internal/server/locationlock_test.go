package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeLocationLock struct {
	locked   bool
	sessions map[string]bool
}

func (f *fakeLocationLock) Locked() bool { return f.locked }

func (f *fakeLocationLock) Set(_ context.Context, locked bool) error {
	f.locked = locked
	if locked {
		f.sessions = nil
	}
	return nil
}

func (f *fakeLocationLock) NewSession(context.Context) (string, error) {
	token := "token" + strings.Repeat("x", len(f.sessions))
	if f.sessions == nil {
		f.sessions = map[string]bool{}
	}
	f.sessions[token] = true
	return token, nil
}

func (f *fakeLocationLock) Session(token string) bool { return f.sessions[token] }

func newLocationHandler(lock LocationLock) http.Handler {
	return New(Site{
		Devices:      DeviceList(device(fakeCollector{}, nil)),
		Hub:          &fakeHub{},
		Password:     &fakePassword{password: "hub password"},
		Files:        site,
		Positions:    &fakePositions{},
		LocationLock: lock,
		// The local device stands in for a phone; the lock is checked first.
		WiFiConnections: &fakeWiFiConnections{},
	})
}

// sendWithCookie is send with the cookie of a session, if any.
func sendWithCookie(handler http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "192.168.1.20:5000"
	req.Host = "192.168.1.9:9393"
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func sessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == locationCookie {
			return c
		}
	}
	return nil
}

func TestLockedLocationsNeedThePasswordOnceInEachBrowser(t *testing.T) {
	lock := &fakeLocationLock{}
	handler := newLocationHandler(lock)
	const positions = "/api/wifi/positions?from=0&to=100"

	if rec := send(handler, http.MethodGet, positions, ""); rec.Code != http.StatusOK {
		t.Fatalf("GET positions while unlocked = %d, want 200", rec.Code)
	}
	if rec := send(handler, http.MethodPut, "/api/location-lock", `{"locked":true,"password":"wrong"}`); rec.Code != http.StatusForbidden || lock.locked {
		t.Fatalf("locking with a wrong password = %d, locked %v; want 403, not locked", rec.Code, lock.locked)
	}
	rec := send(handler, http.MethodPut, "/api/location-lock", `{"locked":true,"password":"hub password"}`)
	locker := sessionCookie(rec)
	if rec.Code != http.StatusNoContent || !lock.locked || locker == nil || !locker.HttpOnly || locker.SameSite != http.SameSiteStrictMode {
		t.Fatalf("locking = %d, locked %v, cookie %+v; want 204, locked, a strict HttpOnly cookie", rec.Code, lock.locked, locker)
	}
	// The browser that locked them keeps seeing them; any other gets 401.
	if rec := sendWithCookie(handler, http.MethodGet, positions, "", locker); rec.Code != http.StatusOK {
		t.Errorf("GET positions from the browser that locked = %d, want 200", rec.Code)
	}
	rec = send(handler, http.MethodGet, positions, "")
	var problem problemResponse
	if _ = json.Unmarshal(rec.Body.Bytes(), &problem); rec.Code != http.StatusUnauthorized || problem.Problem != problemLocationLocked {
		t.Fatalf("GET positions while locked = %d %s, want 401 locationLocked", rec.Code, rec.Body)
	}
	for _, path := range []string{"/api/wifi/town?from=0&to=100", "/api/device/way?from=0&to=100", "/api/phone/wifi?from=0&to=100"} {
		if rec := send(handler, http.MethodGet, path, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s while locked = %d, want 401", path, rec.Code)
		}
	}
	if rec := send(handler, http.MethodPut, "/api/wifi/positions/1/name", `{"name":"Home"}`); rec.Code != http.StatusUnauthorized {
		t.Errorf("renaming a place while locked = %d, want 401", rec.Code)
	}

	if rec := send(handler, http.MethodPost, "/api/location-lock/unlock", `{"password":"wrong"}`); rec.Code != http.StatusForbidden || sessionCookie(rec) != nil {
		t.Fatalf("unlocking with a wrong password = %d, want 403 and no cookie", rec.Code)
	}
	rec = send(handler, http.MethodPost, "/api/location-lock/unlock", `{"password":"hub password"}`)
	browser := sessionCookie(rec)
	if rec.Code != http.StatusNoContent || browser == nil {
		t.Fatalf("unlocking = %d, want 204 and a cookie", rec.Code)
	}
	if rec := sendWithCookie(handler, http.MethodGet, positions, "", browser); rec.Code != http.StatusOK {
		t.Errorf("GET positions after unlocking = %d, want 200", rec.Code)
	}
	var state locationLockResponse
	_ = json.Unmarshal(sendWithCookie(handler, http.MethodGet, "/api/location-lock", "", browser).Body.Bytes(), &state)
	if !state.Locked || !state.Unlocked {
		t.Errorf("GET /api/location-lock = %+v, want locked and unlocked here", state)
	}

	if rec := send(handler, http.MethodPut, "/api/location-lock", `{"locked":false,"password":"hub password"}`); rec.Code != http.StatusNoContent || lock.locked {
		t.Fatalf("unlocking for everyone = %d, locked %v; want 204, unlocked", rec.Code, lock.locked)
	}
	if rec := send(handler, http.MethodGet, positions, ""); rec.Code != http.StatusOK {
		t.Errorf("GET positions after unlocking for everyone = %d, want 200", rec.Code)
	}
}
