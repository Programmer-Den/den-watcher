package server

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Programmer-Den/den-watcher/backend/internal/changelog"
	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
)

// InternetTargets are the targets of the internet check chosen on the hub's
// page, which the hub checks its own connection with and tells every device
// it collects from.
type InternetTargets interface {
	// Read returns the targets checked now, and whether they were chosen on
	// the page rather than being the defaults.
	Read(ctx context.Context) (targets []string, chosen bool, err error)
	// Defaults returns the targets checked without a choice.
	Defaults() []string
	// Write chooses the targets, which were checked before; none goes back
	// to the defaults.
	Write(ctx context.Context, targets []string) error
}

// internetCheckResponse is the body of GET /api/internet-check.
type internetCheckResponse struct {
	// Targets are the ones checked now, host:port each, in turn.
	Targets []string `json:"targets"`
	// Chosen is set when they were chosen on the page.
	Chosen bool `json:"chosen"`
	// Defaults are the targets without a choice.
	Defaults []string `json:"defaults"`
	// Max is the most targets that can be chosen.
	Max int `json:"max"`
}

// internetCheckHandler serves GET /api/internet-check: the targets of the
// internet check.
func internetCheckHandler(targets InternetTargets) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, chosen, err := targets.Read(r.Context())
		if err != nil {
			slog.Error("read the targets of the internet check", "error", err)
			http.Error(w, "could not read the targets of the internet check", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, internetCheckResponse{
			Targets: list, Chosen: chosen, Defaults: targets.Defaults(), Max: metrics.MaxInternetTargets,
		})
	}
}

type internetCheckRequest struct {
	// Targets are host:port each; none goes back to the defaults.
	Targets []string `json:"targets"`
	// Password is the one for changing devices, which guards this change:
	// the targets are what every device connects to.
	Password string `json:"password"`
}

// setInternetCheck serves PUT /api/internet-check: chooses the targets of
// the internet check, once the password for changing devices is right.
func (c *deviceChanges) setInternetCheck(targets InternetTargets) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request internetCheckRequest
		if !readJSON(w, r, &request) {
			return
		}
		var list []string
		if len(request.Targets) > 0 {
			var err error
			list, err = metrics.ParseInternetTargets(strings.Join(request.Targets, ","))
			if err != nil {
				writeJSON(w, http.StatusBadRequest, problemResponse{problemTargets, err.Error()})
				return
			}
		}
		entry := changelog.Entry{Action: changelog.ActionInternetCheck, Detail: strings.Join(list, ", ")}
		c.change(w, r, request.Password, true, entry, func() (any, error) {
			if err := targets.Write(r.Context(), list); err != nil {
				return nil, err
			}
			slog.Info("the targets of the internet check have been changed", "targets", list)
			return nil, nil
		})
	}
}
