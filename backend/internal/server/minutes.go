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

// ScanSource has the scans of the Wi-Fi networks nearby among the minutes of
// a MinuteSource: a buffer's (see history.Buffer.ScansAmong).
type ScanSource interface {
	ScansAmong(ctx context.Context, after time.Time, minutes []history.Minute) ([]history.NearbyScan, []history.Minute, bool, error)
}

// valuesWithoutHub is how many values a request without a hub id gets at
// most per answer, so a client that is not a hub cannot have the machine
// read many thousands of values for each request. No release fetches
// the minutes without an id: both arrive in the first release after
// 1.1.4d. Only :main images built between the two changes do, and they
// just ask more often.
const valuesWithoutHub = 1_000

// minutesHandler serves GET /api/minutes?after=<unix seconds>[&values=<n>]:
// the oldest minutes after that time, hub.MinutesPerAnswer at most and
// hub.ValuesPerAnswer values in all, or fewer when the hub asks for fewer,
// on this machine's clock, with how the extras among them are described.
// Asking with after tells that the hub has stored everything up to it, so
// after may not be later than this machine's time: there are no minutes
// after it yet. A hub sends its id as hub.HubIDHeader with every request,
// which tells it apart from other hubs. A request without a valid id is not
// from a hub, so it reads the minutes but deletes none, and the buffer keeps
// them for its span; it gets valuesWithoutHub values at most per answer.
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
		minutes, more, err := source.Since(r.Context(), hubID, time.Unix(after, 0), hub.MinutesPerAnswer, values)
		if err != nil {
			slog.Error("read the minutes for a hub", "error", err)
			http.Error(w, "could not read the minutes", http.StatusInternalServerError)
			return
		}
		// Only a hub gets where the device was, by the Wi-Fi it heard.
		var scans []history.NearbyScan
		if source, ok := source.(ScanSource); ok && hubID != "" {
			var cut bool
			if scans, minutes, cut, err = source.ScansAmong(r.Context(), time.Unix(after, 0), minutes); err != nil {
				slog.Error("read the scans of the Wi-Fi nearby for a hub", "error", err)
				http.Error(w, "could not read the minutes", http.StatusInternalServerError)
				return
			}
			more = more || cut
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
