package server

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/changelog"
	"github.com/Programmer-Den/den-watcher/backend/internal/quiethours"
)

// QuietHours keeps the time of day in which nobody is told about alerts; see
// the quiethours package.
type QuietHours interface {
	Hours() quiethours.Hours
	Quiet(now time.Time) bool
	Set(ctx context.Context, hours quiethours.Hours) error
}

// quietHoursResponse is the body of GET /api/quiet-hours.
type quietHoursResponse struct {
	quiethours.Hours
	// Clock is the time of day on the hub, whose clock the hours are on: it
	// can differ from the browser's, as in a container without a time zone.
	Clock string `json:"clock"`
}

// quietHoursHandler serves GET /api/quiet-hours.
func quietHoursHandler(quiet QuietHours) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, quietHoursResponse{Hours: quiet.Hours(), Clock: time.Now().Format("15:04")})
	}
}

type quietHoursRequest struct {
	quiethours.Hours
	// Password is the one for changing devices, which guards this change:
	// it can keep everyone from hearing of an alert.
	Password string `json:"password"`
}

// setQuietHours serves PUT /api/quiet-hours: sets the quiet hours, or turns
// them off with empty ones, once the password for changing devices is right.
func (c *deviceChanges) setQuietHours(quiet QuietHours) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request quietHoursRequest
		if !readJSON(w, r, &request) {
			return
		}
		if err := request.Check(); err != nil {
			writeJSON(w, http.StatusBadRequest, problemResponse{problemRequest, err.Error()})
			return
		}
		detail := ""
		if request.From != "" {
			detail = request.From + "-" + request.To
		}
		entry := changelog.Entry{Action: changelog.ActionQuietHours, Detail: detail}
		c.change(w, r, request.Password, true, entry, func() (any, error) {
			if err := quiet.Set(r.Context(), request.Hours); err != nil {
				return nil, err
			}
			slog.Info("the quiet hours for alerts have been changed", "from", request.From, "to", request.To)
			return nil, nil
		})
	}
}
