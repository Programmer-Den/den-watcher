package server

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

// MinuteSource has the averages a machine keeps of its own usage, one per
// minute, for a hub to fetch, and how the extras among them are described:
// its history, or the buffer of a machine without one, which forgets the
// minutes every hub has fetched.
type MinuteSource interface {
	Since(ctx context.Context, hub string, after time.Time, minutes, values int) ([]history.Minute, bool, error)
	ExtraInfo(ctx context.Context) (map[string]history.ExtraInfo, error)
}

// ScanSource hands out the minutes of a MinuteSource with the scans of the
// Wi-Fi networks nearby among them: a buffer (see history.Buffer.SinceWithScans).
type ScanSource interface {
	SinceWithScans(ctx context.Context, hub string, after time.Time, minutes, values int) ([]history.Minute, []history.NearbyScan, bool, error)
}

// valuesWithoutHub is how many values a request without a hub id gets at
// most per answer, so a client that is not a hub cannot have the machine
// read many thousands of values for each request. No release fetches
// the minutes without an id: both arrive in the first release after
// 1.1.4d. Only :main images built between the two changes do, and they
// just ask more often.
const valuesWithoutHub = 1_000

// minutesHandler serves GET /api/minutes?after=<unix seconds>[&values=<n>][&wifi=1]:
// the oldest minutes after that time, hub.MinutesPerAnswer at most and
// hub.ValuesPerAnswer values in all, or fewer when the hub asks for fewer,
// on this machine's clock, with how the extras among them are described.
// Asking with after tells that the hub has stored everything up to it, so
// after may not be later than this machine's time: there are no minutes
// after it yet. A hub sends its id as hub.HubIDHeader with every request,
// which tells it apart from other hubs. A request without a valid id is not
// from a hub, so it reads the minutes but deletes none, and the buffer keeps
// them for its span; it gets valuesWithoutHub values at most per answer.
// With wifi=1, a hub also gets the scans of the Wi-Fi nearby among the
// minutes, from a source that keeps them (ScanSource), which may end the
// minutes earlier.
func minutesHandler(source MinuteSource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		now := time.Now().Unix()
		after, err := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		if err != nil || after < 0 || after > now {
			http.Error(w, "after must be a Unix time in seconds, not later than this device's time", http.StatusBadRequest)
			return
		}
		hubID := hubAsking(r)
		values := hub.ValuesPerAnswer
		if hubID == "" {
			values = valuesWithoutHub
		}
		if asked := r.URL.Query().Get("values"); asked != "" {
			n, err := strconv.Atoi(asked)
			if err != nil || n < 1 {
				http.Error(w, "values must be a whole number of at least 1", http.StatusBadRequest)
				return
			}
			values = min(values, n)
		}
		// Only a hub that asks for them gets where the device was, by the
		// Wi-Fi it heard: one that keeps them, for a PC or laptop.
		var minutes []history.Minute
		var scans []history.NearbyScan
		var more bool
		if withScans, ok := source.(ScanSource); ok && hubID != "" && r.URL.Query().Get("wifi") == "1" {
			minutes, scans, more, err = withScans.SinceWithScans(r.Context(), hubID, time.Unix(after, 0), hub.MinutesPerAnswer, values)
		} else {
			minutes, more, err = source.Since(r.Context(), hubID, time.Unix(after, 0), hub.MinutesPerAnswer, values)
		}
		if err != nil {
			slog.Error("read the minutes for a hub", "error", err)
			http.Error(w, "could not read the minutes", http.StatusInternalServerError)
			return
		}
		extras, err := history.ExtrasAmong(r.Context(), source.ExtraInfo, minutes)
		if err != nil {
			slog.Error("read how the extras are described for a hub", "error", err)
			http.Error(w, "could not read the minutes", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, hub.MinutesAnswer{Now: time.Now().Unix(), Minutes: minutes, More: more, Extras: extras, WiFi: scans})
	}
}

// hubAsking returns the id of the hub a request is from, or empty for a
// request that is not from a hub.
func hubAsking(r *http.Request) string {
	if id := pairing.Header(r.Header, hub.HubIDHeader); hub.ValidHubID(id) {
		return id
	}
	return ""
}
