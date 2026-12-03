package hub

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
)

// MinutesPath is where a device serves the averages it keeps of its own
// usage, one per minute, for the hub to fetch: GET /api/minutes?after=<unix
// seconds>[&values=<n>][&wifi=1], answered with a MinutesAnswer; wifi=1
// asks for the scans of the Wi-Fi nearby among the minutes too.
const MinutesPath = "/api/minutes"

// MinutesPerAnswer is how many minutes a device sends at most per answer:
// two hours, some hundred kilobytes.
const MinutesPerAnswer = 120

// ValuesPerAnswer is how many values a device sends at most per answer, in
// all its minutes, but always one minute at least: a few seconds of storing
// on a Raspberry Pi, and well within maxMinutesBytes with the longest metric
// names stored. A device with many disks or network cards sends fewer minutes
// per answer, so its answers neither run out of time nor get too long. A hub
// may ask for fewer with values.
const ValuesPerAnswer = 10_000

// MinutesAnswer is the body of GET /api/minutes. Times are Unix seconds on
// the device's clock.
type MinutesAnswer struct {
	// Now is the device's time when it answered.
	Now     int64            `json:"now"`
	Minutes []history.Minute `json:"minutes"`
	// More tells that more minutes follow the last one.
	More bool `json:"more"`
	// Extras describes the extras among the minutes, by the metric they are
	// stored under, so the hub can draw them though it could not reach the
	// device while they were measured.
	Extras map[string]history.ExtraInfo `json:"extras,omitempty"`
	// WiFi are the scans of the Wi-Fi networks nearby the device kept among
	// the minutes, after the time asked for up to the last of them, oldest
	// first, at most history.ScansPerAnswer, so the hub can tell where a
	// laptop was; only a device without a website of its own keeps them.
	WiFi []history.NearbyScan `json:"wifi,omitempty"`
}

const (
	// maxMinutesBytes is the largest answer to GET /api/minutes that is read.
	maxMinutesBytes = 8 << 20
	// maxAnswersPerFetch is how many answers one fetch reads at most. Ten
	// answers are 20 hours.
	maxAnswersPerFetch = 10
	// fetchFor is how long one fetch takes at most. The recorder waits for
	// it, so it misses two of its readings at most, too few to make a gap in
	// them (see history.Recent.Covers); the rest follows a minute later.
	fetchFor = 10 * time.Second
	// recheckAfter is how long a device too old to keep its minutes is
	// stored the hub's way before it is asked again, as it may be updated.
	recheckAfter = time.Hour
	// maxClockJitter is how far the difference between the hub's clock and the
	// device's may move before the minutes are moved by the new one. Measured
	// with each reading, it varies by a second or two, which would now and
	// then put a minute in the place of the one before or after it.
	maxClockJitter = 10 * time.Second
	// keptWithin is how far behind its time the newest minute a device kept
	// may be: a device keeps each minute within the next one, so up to two
	// minutes, and up to about five when its program just restarted; more
	// means it keeps none now.
	keptWithin = 5 * time.Minute
)

// fetcher fetches the minutes a device keeps of its own usage into the hub's
// history: every minute the newest one, and after the hub could not reach the
// device, or was not running, the ones it missed meanwhile. Times are moved
// from the device's clock to the hub's, as for the readings, and put on whole
// minutes, where the recorder stores its own.
type fetcher struct {
	agent  *Agent
	store  *history.Store
	device string
	// maxEntries is how many disks, sensors, network cards and GPUs each, and
	// groups of extras and values in each, the history keeps of the device,
	// as the recorder keeps of its readings.
	maxEntries int
	// retention is how long the hub keeps its history: older minutes are not
	// fetched. Zero fetches any.
	retention time.Duration
	// budget, when set, is how long one fetch takes at most instead of
	// fetchFor, for tests.
	budget time.Duration
	// scans, when set, tells whether the scans of the Wi-Fi nearby among the
	// minutes are kept, as for a PC or laptop, and scanRetention how long:
	// where the phones were is kept as long (PHONE_RETENTION_DAYS).
	scans         func() bool
	scanRetention time.Duration
	// scansFailing is set while storing the scans fails, so that is logged
	// once; newestScan is the hub's time of the newest scan it has, zero
	// until read from the database.
	scansFailing bool
	newestScan   time.Time

	// after is the time, on the device's clock, of the newest minute fetched
	// from the device; zero until a fetch works it out from the database, as
	// at the start, once an older device was updated, and after the device
	// refused it or its clock went back.
	after int64
	// offset is how many seconds the hub's clock is ahead of the device's, as
	// the minutes are moved by; see maxClockJitter.
	offset int64
	// values is how many values one answer has at most; zero is
	// ValuesPerAnswer. It halves after a fetch could not store one answer in
	// time, and doubles back after one that took less than half its time, so
	// it does not go back to a size that only just fits.
	values int
	// tooOld is when the device was found to keep no minutes.
	tooOld time.Time
	// back is when the device last began to answer, as after it was switched
	// off: it keeps its first minute only a minute or two later.
	back time.Time
	// failing is set while fetching fails, so that is logged once.
	failing bool
	// dropped is set once a minute had more entries than are kept, and
	// tooLong once one had names too long, so each is logged once too.
	dropped, tooLong bool
}

// fetch stores the minutes the device has after the newest one fetched, or,
// when it starts again, from a few minutes before the newest one the hub has.
// It returns false when the device does not answer now, is too old to keep
// its minutes, answers but its minutes cannot be fetched, or has not kept
// minute yet, the one the recorder is due to store, so the recorder stores
// the average of its own readings instead; a device minute for the same
// minute is then not stored again.
func (f *fetcher) fetch(ctx context.Context, minute time.Time) bool {
	if !f.tooOld.IsZero() && time.Since(f.tooOld) < recheckAfter {
		return false
	}
	// A device that does not answer has nothing to fetch now. The recorder
	// stores the readings it has of this minute, as when the device was
	// switched off during it, and keeps none of its own; once the device
	// answers again, the minutes it kept meanwhile follow.
	measured, ok := f.agent.clockOffset()
	if !ok {
		f.back = time.Time{}
		return false
	}
	if f.back.IsZero() {
		f.back = time.Now()
	}
	if moved := measured - time.Duration(f.offset)*time.Second; moved > maxClockJitter || moved < -maxClockJitter {
		f.offset = int64(measured / time.Second)
	}
	// The device's time as of its newest reading. A clock that went back has
	// its new minutes before the ones the hub has, so those would never be
	// fetched: the hub starts again from shortly before its newest minute, at
	// the new time.
	deviceNow := time.Now().Add(-measured).Unix()
	if f.after > deviceNow {
		slog.Info("the clock of the device went back; fetching its minutes again from shortly before the newest one the hub has, at the device's new time", "device", f.device)
		f.after = 0
	}

	stopping, began, budget := ctx, time.Now(), cmp.Or(f.budget, fetchFor)
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	if f.after == 0 {
		newest, ok, err := f.store.Newest(ctx, f.device)
		if err != nil {
			return f.failed(stopping, ctx, err, false)
		}
		if ok {
			// A few minutes before the hub's newest, which may be one the hub
			// stored itself while the device did not answer, before it fetched
			// the one the device kept just before; minutes the hub has are not
			// stored again.
			newest = newest.Add(-keptWithin)
		} else {
			// A device new to the hub brings what it kept before the hub
			// first reached it, from its oldest minute on, as far as the
			// retention below keeps them.
			newest = time.Unix(0, 0)
		}
		// Not later than the device's time, which it refuses, with room for
		// the difference of the clocks to vary, and after the first second,
		// as zero means not worked out yet.
		f.after = max(1, min(newest.Unix()-f.offset, deviceNow-int64(maxClockJitter/time.Second)))
	}
	// Minutes older than the retention, as after the hub was off for longer,
	// would only be deleted again, and counted in their hour until then.
	if f.retention > 0 {
		f.after = max(f.after, time.Now().Add(-f.retention).Unix()-f.offset)
	}
	start := f.after

	var answer MinutesAnswer
	for range maxAnswersPerFetch {
		answer = MinutesAnswer{}
		url := fmt.Sprintf("%s?after=%d&values=%d", f.agent.minutesURL, f.after, f.pageValues())
		if f.scans != nil && f.scans() {
			// The scans of the Wi-Fi nearby too, which only a PC or laptop's
			// are kept of; see keepScans.
			url += "&wifi=1"
		}
		_, err := f.agent.get(ctx, url, maxMinutesBytes, &answer)
		var status *statusError
		if errors.As(err, &status) && status.Code == http.StatusNotFound {
			if f.tooOld.IsZero() {
				slog.Info("the device runs an older version that keeps no minutes for the hub; update it so the hub's history has no gaps when it cannot reach it", "device", f.device)
			}
			f.tooOld = time.Now()
			f.after = 0
			return false
		}
		f.tooOld = time.Time{}
		if pairingProblem(err) != "" {
			// The device keeps its minutes from the hub until it is given
			// its pairing code, which the readings tell already; they are
			// fetched from here once it is.
			return false
		}
		previous := f.after
		if err == nil {
			minutes, after := f.clean(answer)
			err = f.describe(ctx, answer.Extras, minutes)
			if err == nil {
				err = f.store.AddMinutes(ctx, f.device, minutes)
			}
			if err == nil {
				// Only with the minutes, so a retry does not store them twice.
				f.keepScans(ctx, answer, after, time.Now())
				f.after = after
			}
		}
		if err != nil {
			return f.failed(stopping, ctx, err, f.after != start)
		}
		// Asking again when nothing was new would get the same answer.
		if !answer.More || f.after == previous {
			break
		}
	}
	if f.values != 0 && time.Since(began) < budget/2 {
		f.values = min(ValuesPerAnswer, 2*f.values)
	}
	// A device that answers but has kept no minute for a while, as when it
	// cannot write to its disk, would leave a gap: the recorder stores the
	// average of its own readings instead. A device that just began to answer,
	// as after it was switched on, keeps its first minute a minute or two
	// later, so that is only logged once it had the time to.
	if !answer.More && answer.Now-f.after > int64(keptWithin/time.Second) {
		if time.Since(f.back) <= keptWithin {
			return false
		}
		return f.failed(stopping, ctx, errors.New("the device has kept no minute of its usage for a while"), true)
	}
	if f.failing {
		f.failing = false
		slog.Info("fetching the minutes of the device works again", "device", f.device)
	}
	// The hub fetches a few seconds after the device keeps its minute, which
	// a device whose clock is further behind has not done yet. The minute is
	// missing too while more minutes follow, and when the device's clock is
	// ahead, which puts its minutes a minute earlier on the hub's. Should the
	// device then stop, the minute would be lost: the recorder stores its
	// own, and the device's, fetched later, is not stored again.
	return !time.Unix(f.after+f.offset, 0).Truncate(history.SampleInterval).Before(minute)
}

// keepScans stores the scans of the Wi-Fi nearby of an answer from after
// the minutes the hub has up to after, the device's time of the last minute
// it stores of the answer, at their time on the hub's clock, as the minutes
// are moved, for a device whose scans are kept. One older than
// scanRetention or in the future is left out. Ones that cannot be stored
// are lost, logged once, rather than keeping the minutes from the history.
func (f *fetcher) keepScans(ctx context.Context, answer MinutesAnswer, after int64, now time.Time) {
	if f.scans == nil || len(answer.WiFi) == 0 || !f.scans() {
		return
	}
	// A scan the hub has already comes again after a restart, when the hub
	// asks from a few minutes before its newest minute, and may be moved by
	// a newly measured offset: scans are minutes apart, so one within the
	// jitter of the newest stored is that one.
	if f.newestScan.IsZero() {
		newest, err := f.store.NewestDeviceScan(ctx, f.device)
		if err != nil {
			f.scanFailed(err)
			return
		}
		f.newestScan = newest
	}
	var found []history.FoundScan
	for _, scan := range answer.WiFi {
		if scan.Time <= f.after || scan.Time > after {
			continue
		}
		at := time.Unix(scan.Time+f.offset, 0)
		if at.After(now.Add(maxClockJitter)) || !at.After(f.newestScan.Add(maxClockJitter)) || f.scanRetention > 0 && at.Before(now.Add(-f.scanRetention)) {
			continue
		}
		if cleaned := metrics.CleanNearbyWiFi(&metrics.NearbyWiFi{AccessPoints: scan.AccessPoints}); len(cleaned.AccessPoints) > 0 {
			found = append(found, history.FoundScan{At: at, Found: cleaned.AccessPoints})
		}
	}
	if err := f.store.AddDeviceScans(ctx, f.device, found); err != nil {
		f.scanFailed(err)
		return
	}
	if len(found) > 0 {
		f.newestScan = found[len(found)-1].At
	}
	f.scansFailing = false
}

// scanFailed logs that storing the scans failed, once until it works again.
func (f *fetcher) scanFailed(err error) {
	if !f.scansFailing {
		f.scansFailing = true
		slog.Error("store the scans of the Wi-Fi nearby the device; they are left out", "device", f.device, "error", err)
	}
}

// pageValues returns how many values the device is asked to send at most
// per answer.
func (f *fetcher) pageValues() int {
	return cmp.Or(f.values, ValuesPerAnswer)
}

// clean returns the minutes of an answer that are new to the hub, at the
// hub's time on whole minutes, with the values the history keeps, and the
// device's time of the last of them, which after becomes once they are
// stored. The device is not trusted to keep to its side: minutes must be in
// order, a good part of a minute apart and not in its future. A minute in the
// hub's future, where a clock a few seconds ahead of the hub's or set forward
// since its last reading puts it, waits for a later fetch with the ones after
// it.
func (f *fetcher) clean(answer MinutesAnswer) ([]history.Minute, int64) {
	minGap := int64(history.SampleInterval / time.Second / 2)
	after := f.after
	var minutes []history.Minute
	for _, minute := range answer.Minutes {
		if minute.Time < after+minGap || minute.Time > answer.Now {
			continue
		}
		at := time.Unix(minute.Time+f.offset, 0).Truncate(history.SampleInterval)
		if at.After(time.Now()) {
			break
		}
		after = minute.Time
		values, dropped, tooLong := history.Keep(minute.Values, f.maxEntries)
		if dropped && !f.dropped {
			f.dropped = true
			slog.Warn("the device kept more disks, sensors, network cards, GPUs or extras than the history keeps; raise HISTORY_MAX_ENTRIES to keep them all",
				"device", f.device, "kept", f.maxEntries)
		}
		if tooLong && !f.tooLong {
			f.tooLong = true
			slog.Warn("the device kept disks, sensors, network cards or GPUs with names too long for the history; they are left out",
				"device", f.device, "maxMetricLength", history.MaxMetricLength)
		}
		if len(values) > 0 {
			minutes = append(minutes, history.Minute{Time: at.Unix(), Values: values})
		}
	}
	return minutes, after
}

// describe stores how the extras among minutes are described, as far as the
// hub has no description of them yet, as when they existed only while it
// could not reach the device. They are cut down as the extras of a reading
// are.
func (f *fetcher) describe(ctx context.Context, extras map[string]history.ExtraInfo, minutes []history.Minute) error {
	if len(extras) == 0 {
		return nil
	}
	known, err := f.store.ExtraInfo(ctx, f.device)
	if err != nil {
		return err
	}
	var groups []metrics.Extra
	for _, metric := range slices.Sorted(maps.Keys(extras)) {
		group, item, ok := strings.Cut(strings.TrimPrefix(metric, history.MetricExtra+":"), "/")
		_, isKnown := known[metric]
		if !ok || !strings.HasPrefix(metric, history.MetricExtra+":") || isKnown ||
			!slices.ContainsFunc(minutes, func(m history.Minute) bool { _, ok := m.Values[metric]; return ok }) {
			continue
		}
		info := extras[metric]
		if len(groups) == 0 || groups[len(groups)-1].ID != group {
			groups = append(groups, metrics.Extra{ID: group, Title: info.Title, Titles: info.Titles})
		}
		value := 0.0
		groups[len(groups)-1].Items = append(groups[len(groups)-1].Items, metrics.ExtraItem{
			ID: item, Label: info.Label, Labels: info.Labels, Unit: info.Unit, Value: &value, History: true,
		})
	}
	described := history.DescribeExtras(metrics.CleanExtras(groups, f.maxEntries), f.maxEntries)
	if len(described) == 0 {
		return nil
	}
	return f.store.SetExtraInfo(ctx, f.device, described, time.Now())
}

// failed ends a fetch that failed; stopping is done when the program is
// stopping, and progressed tells whether it stored minutes before it failed.
// When the program is stopping, or the fetch ran out of time after it stored
// some, the rest follows next time. Otherwise it logs the failure, unless the
// previous fetch failed too, and returns false, so the recorder stores the
// average of its own readings for this minute. A fetch that ran out of time
// before it stored one answer asks for half as many values next time, so
// one answer can be stored in time even on a slow disk; that is logged as
// information, and only as a failure once a single minute is too many. The
// next fetch goes on from where this one stopped, so the minutes the device
// kept meanwhile are not lost; one it kept for a minute the recorder stored
// is not stored again. Only when the device refuses where the hub goes on
// from, after its clock went back further than the hub measured, does the
// next fetch start again from shortly before the newest minute the hub has.
func (f *fetcher) failed(stopping, ctx context.Context, err error, progressed bool) bool {
	if stopping.Err() != nil {
		return true
	}
	// A device that takes longer than requestTimeout for an answer ran out
	// of time too, before the fetch did.
	var netErr net.Error
	if ctx.Err() != nil || errors.As(err, &netErr) && netErr.Timeout() {
		if progressed {
			return true
		}
		if values := f.pageValues(); values > 1 {
			f.values = values / 2
			slog.Info("could not fetch and store one answer of the device's minutes in time; asking for fewer values per answer, storing the average of the hub's own readings for this minute",
				"device", f.device, "values", f.values)
			return false
		}
		err = fmt.Errorf("could not fetch and store one minute in time: %w", err)
	}
	if !f.failing {
		f.failing = true
		slog.Error("fetch the minutes of the device; storing the average of the hub's own readings meanwhile", "device", f.device, "error", err)
	}
	var status *statusError
	if errors.As(err, &status) && status.Code == http.StatusBadRequest {
		f.after = 0
	}
	return false
}
