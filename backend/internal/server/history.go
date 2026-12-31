package server

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
)

// HistoryReader reads the machine's usage over time, averaged over steps so
// a range has a few hundred points at most, and returns the step. Newest
// tells when the newest reading is from, false when there is none.
type HistoryReader interface {
	Range(ctx context.Context, from, to time.Time) ([]history.Series, time.Duration, error)
	Newest(ctx context.Context) (time.Time, bool, error)
	ExtraInfo(ctx context.Context) (map[string]history.ExtraInfo, error)
}

// historyResponse is the body of GET /api/history. Times are Unix seconds.
type historyResponse struct {
	From          int64            `json:"from"`
	To            int64            `json:"to"`
	StepSeconds   int64            `json:"stepSeconds"`
	RetentionDays int              `json:"retentionDays"`
	Series        []history.Series `json:"series"`
	// LastReading is set for a device that is not answering: when its newest
	// reading is from. The range then ends there instead of now.
	LastReading int64 `json:"lastReading,omitempty"`
	// Extras describes the series of extras, by metric.
	Extras map[string]history.ExtraInfo `json:"extras,omitempty"`
}

// historyHandler serves GET /api/history?from=<unix seconds>&to=<unix seconds>[&prefix=<metric prefix>]:
// the machine's usage in that range, averaged over steps. The range ends now
// at the latest; a range that reaches back past the retention period is read
// in whole days, from the daily averages kept for good. For a device that is not answering, a range
// that ends after its newest reading is moved back to end there, keeping its
// length, so the page shows the last data there is instead of nothing.
func historyHandler(d Device, retention time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		response, ok := readHistory(w, r, d, retention)
		if ok {
			writeJSON(w, http.StatusOK, response)
		}
	}
}

// readHistory reads the history GET /api/history and GET /api/history.csv
// answer with. When it cannot, it answers the request with the error and
// returns false.
func readHistory(w http.ResponseWriter, r *http.Request, d Device, retention time.Duration) (historyResponse, bool) {
	reader := d.History
	from, fromErr := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	to, toErr := strconv.ParseInt(r.URL.Query().Get("to"), 10, 64)
	if fromErr != nil || toErr != nil || from >= to {
		http.Error(w, "from and to must be Unix times in seconds, with from before to", http.StatusBadRequest)
		return historyResponse{}, false
	}
	now := time.Now()
	// A range may reach back past the retention: it is then read in whole
	// days from the daily averages, which are kept for good.
	from = min(max(from, 0), now.Unix())
	to = min(max(to, from+1), now.Unix()+1)

	var lastReading int64
	if d.Unreachable || d.LoginRefused {
		newest, ok, err := reader.Newest(r.Context())
		if err != nil {
			slog.Error("read the newest reading", "device", d.ID, "error", err)
			http.Error(w, "could not read the history", http.StatusInternalServerError)
			return historyResponse{}, false
		}
		if ok {
			lastReading = newest.Unix()
			if lastReading+1 < to {
				span := to - from
				to = lastReading + 1
				from = min(max(to-span, 0), to-1)
			}
		}
	}

	series, step, err := reader.Range(r.Context(), time.Unix(from, 0), time.Unix(to, 0))
	if err != nil {
		slog.Error("read history", "error", err)
		http.Error(w, "could not read the history", http.StatusInternalServerError)
		return historyResponse{}, false
	}

	// ?prefix= keeps only the metrics that start with it, such as
	// extra:power/ for the energy a device used, so a page that needs a few
	// series does not download every one. A new slice, as series may be
	// shared with a cache.
	if prefix := r.URL.Query().Get("prefix"); prefix != "" {
		series = slices.DeleteFunc(slices.Clone(series), func(s history.Series) bool {
			return !strings.HasPrefix(s.Metric, prefix)
		})
	}

	series, extras, err := extrasOf(r.Context(), reader, series)
	if err != nil {
		slog.Error("read how the extras are described", "device", d.ID, "error", err)
		http.Error(w, "could not read the history", http.StatusInternalServerError)
		return historyResponse{}, false
	}

	return historyResponse{
		From:          from,
		To:            to,
		StepSeconds:   int64(step / time.Second),
		RetentionDays: int(retention / (24 * time.Hour)),
		Series:        series,
		LastReading:   lastReading,
		Extras:        extras,
	}, true
}

// extrasOf returns the descriptions of the extras among series, or nil when
// there are none, so devices without extras need no lookup. Series of extras
// whose description is missing are left out, as the page could not tell what
// they are.
func extrasOf(ctx context.Context, reader HistoryReader, series []history.Series) ([]history.Series, map[string]history.ExtraInfo, error) {
	if !slices.ContainsFunc(series, isExtra) {
		return series, nil, nil
	}
	info, err := reader.ExtraInfo(ctx)
	if err != nil {
		return nil, nil, err
	}
	// A new slice, as series may be shared with a cache.
	shown := make([]history.Series, 0, len(series))
	extras := map[string]history.ExtraInfo{}
	for _, s := range series {
		if isExtra(s) {
			description, ok := info[s.Metric]
			if !ok {
				continue
			}
			extras[s.Metric] = description
		}
		shown = append(shown, s)
	}
	return shown, extras, nil
}

func isExtra(s history.Series) bool {
	return strings.HasPrefix(s.Metric, history.MetricExtra+":")
}
