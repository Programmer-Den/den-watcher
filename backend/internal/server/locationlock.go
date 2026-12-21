package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/changelog"
	"github.com/Programmer-Den/den-watcher/backend/internal/locationlock"
	"github.com/Programmer-Den/den-watcher/backend/internal/password"
)

// LocationLock keeps whether where the phones and laptops were is shown only
// to a browser that gave the password; see the locationlock package.
type LocationLock interface {
	Locked() bool
	Set(ctx context.Context, locked bool) error
	NewSession(ctx context.Context) (string, error)
	Session(token string) bool
}

// locationCookie holds a browser's session for the locked locations.
const locationCookie = "location_session"

// problemLocationLocked answers a request for locations while they are
// locked and the browser gave no password.
const problemLocationLocked = "locationLocked"

// locationOnly passes a request on while the locations are not locked, or
// it comes from a browser that gave the password; otherwise it answers 401.
// Without lock, every request passes.
func locationOnly(lock LocationLock, next http.HandlerFunc) http.HandlerFunc {
	if lock == nil {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if !locationsShown(lock, r) {
			writeJSON(w, http.StatusUnauthorized, problemResponse{problemLocationLocked, "where the phones and laptops were is shown only after the password is given; POST /api/location-lock/unlock"})
			return
		}
		next(w, r)
	}
}

// locationsShown reports whether the browser of r sees where the phones and
// laptops were: always without lock or while it is not locked, else only
// with a session.
func locationsShown(lock LocationLock, r *http.Request) bool {
	if lock == nil || !lock.Locked() {
		return true
	}
	cookie, err := r.Cookie(locationCookie)
	return err == nil && lock.Session(cookie.Value)
}

// locationLockResponse is the body of GET /api/location-lock.
type locationLockResponse struct {
	Locked bool `json:"locked"`
	// Unlocked tells whether this browser sees the locations while they are
	// locked.
	Unlocked bool `json:"unlocked"`
}

// locationLockHandler serves GET /api/location-lock.
func locationLockHandler(lock LocationLock) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(locationCookie)
		writeJSON(w, http.StatusOK, locationLockResponse{
			Locked:   lock.Locked(),
			Unlocked: err == nil && lock.Session(cookie.Value),
		})
	}
}

type locationLockRequest struct {
	Locked   bool   `json:"locked"`
	Password string `json:"password"`
}

// setLocationLock serves PUT /api/location-lock: locks or unlocks the
// locations once the password for changing devices is right. The browser
// that locks them keeps seeing them.
func (c *deviceChanges) setLocationLock(lock LocationLock) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request locationLockRequest
		if !readJSON(w, r, &request) {
			return
		}
		detail := "off"
		if request.Locked {
			detail = "on"
		}
		entry := changelog.Entry{Action: changelog.ActionLocationLock, Detail: detail}
		c.change(w, r, request.Password, true, entry, func() (any, error) {
			if err := lock.Set(r.Context(), request.Locked); err != nil {
				return nil, err
			}
			slog.Info("the lock on where the phones and laptops were has been changed", "locked", request.Locked)
			if request.Locked {
				if err := giveLocationSession(w, r, lock); err != nil {
					slog.Error("let the browser that locked the locations see them", "error", err)
				}
			}
			return nil, nil
		})
	}
}

// unlockLocations serves POST /api/location-lock/unlock: lets this browser
// see the locked locations once the password for changing devices is right.
// A wrong one is kept in the change log, as for a change.
func (c *deviceChanges) unlockLocations(lock LocationLock) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request passwordRequest
		if !readJSON(w, r, &request) {
			return
		}
		// localNetworkOnly has already read the sender's address.
		sender, _ := netip.ParseAddrPort(r.RemoteAddr)
		err := c.password.Check(r.Context(), sender.Addr(), request.Password)
		switch {
		case errors.Is(err, password.ErrNotSet):
			// Nothing to give: without a password there is no lock to open.
		case errors.Is(err, password.ErrWrong):
			if c.log != nil {
				c.log.Add(r.Context(), time.Now(), changelog.Entry{Address: sender.Addr().Unmap().String(), Action: changelog.ActionWrongPassword})
			}
			writeProblem(w, err)
			return
		case err != nil:
			writeProblem(w, err)
			return
		}
		if err := giveLocationSession(w, r, lock); err != nil {
			writeProblem(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// giveLocationSession starts a session for the browser of r and sets its
// cookie on w, sent only to the API and never by another site.
func giveLocationSession(w http.ResponseWriter, r *http.Request, lock LocationLock) error {
	token, err := lock.NewSession(r.Context())
	if err != nil {
		return err
	}
	// The page is plain HTTP on the local network, so Secure is set only
	// where the request came over TLS.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // see above
		Name:     locationCookie,
		Value:    token,
		Path:     "/api/",
		MaxAge:   int(locationlock.SessionLife / time.Second),
		Secure:   r.TLS != nil,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	return nil
}
