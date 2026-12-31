package hub

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
)

// availabilitySchema keeps when the hub started collecting from each device
// and every time it did not answer. Outages are kept for as long as the
// device is, not only for the retention, so the page can tell its
// availability since it was added.
const availabilitySchema = `
CREATE TABLE IF NOT EXISTS hub_watched (
	device TEXT    PRIMARY KEY,
	since  INTEGER NOT NULL -- Unix time in seconds
);
CREATE TABLE IF NOT EXISTS hub_outages (
	device  TEXT    NOT NULL,
	started INTEGER NOT NULL, -- Unix time in milliseconds
	ended   INTEGER NOT NULL, -- the same; the last failed reading while it lasts
	PRIMARY KEY (device, started)
);
`

// Availability tells how long a device was not answering since the hub
// started collecting from it.
type Availability struct {
	// Kind tells whether the times the device did not answer are outages of
	// a server or times a PC was not in use.
	Kind Kind `json:"kind"`
	// Since is when the device was added, or the start of its first outage
	// when that is earlier: the time the outages are counted since.
	Since time.Time `json:"since"`
	// CountedSince is when the device would have been added had it been
	// watched all the time: Since, moved on by the time it was removed with
	// its history kept (see continueKept). The share of time it answered is
	// worked out from it.
	CountedSince time.Time `json:"countedSince"`
	// OfflineSeconds adds up every outage. Time the hub itself was not
	// running is not known, so it is not counted.
	OfflineSeconds int64 `json:"offlineSeconds"`
	// Outages is how many times the device stopped answering.
	Outages int `json:"outages"`
	// LastOutage is the newest one; nil when there was none.
	LastOutage *Outage `json:"lastOutage,omitempty"`
}

// Outage is a time the device did not answer the hub.
type Outage struct {
	Start time.Time `json:"start"`
	// End is when it answered again, or the newest failed reading while the
	// outage lasts.
	End time.Time `json:"end"`
}

// watch notes that the hub collects from device from now on, unless it did
// before.
func watch(ctx context.Context, db *sql.DB, device string, since time.Time) error {
	_, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO hub_watched (device, since) VALUES (?, ?)`, device, since.Unix())
	return err
}

// forget deletes what is known about device's availability and its kind.
func forget(ctx context.Context, db *sql.DB, device string) error {
	for _, query := range []string{
		`DELETE FROM hub_outages WHERE device = ?`,
		`DELETE FROM hub_watched WHERE device = ?`,
		`DELETE FROM hub_device_kinds WHERE device = ?`,
		`DELETE FROM hub_pairing_codes WHERE device = ?`,
		`DELETE FROM hub_pairing_proven WHERE device = ?`,
		`DELETE FROM hub_kept WHERE device = ?`,
	} {
		if _, err := db.ExecContext(ctx, query, device); err != nil {
			return err
		}
	}
	return nil
}

// forgetOthers forgets every device but the kept ones: the devices dropped
// from HUB_DEVICES without being added on the page, the ones removed on the
// page without keeping their history whose forgetting did not finish, and
// phones forgotten before their route and Wi-Fi were unlinked (see unlink),
// whose data is still under their names.
func (h *Hub) forgetOthers(ctx context.Context, kept []string) error {
	devices, err := h.selectDevices(ctx, `SELECT device FROM hub_watched UNION SELECT device FROM hub_outages UNION SELECT device FROM hub_device_kinds UNION SELECT device FROM hub_pairing_codes`)
	if err != nil {
		return err
	}
	phones, err := h.store.PhoneDataDevices(ctx)
	if err != nil {
		return err
	}
	pending, err := h.store.PendingUnlinks(ctx)
	if err != nil {
		return err
	}
	for _, device := range phones {
		// One noted is forgotten already; unlinkPending moves its data.
		if !slices.Contains(devices, device) && !slices.Contains(pending, device) {
			devices = append(devices, device)
		}
	}
	for _, device := range slices.DeleteFunc(devices, func(d string) bool { return slices.Contains(kept, d) }) {
		if err := h.forgetDevice(ctx, device); err != nil {
			return err
		}
		slog.Info("forgot a device no longer collected from", "device", device)
	}
	return nil
}

// readAvailability adds up the outages of device.
func readAvailability(ctx context.Context, db *sql.DB, device string) (Availability, error) {
	var since int64
	err := db.QueryRowContext(ctx, `SELECT since FROM hub_watched WHERE device = ?`, device).Scan(&since)
	if errors.Is(err, sql.ErrNoRows) {
		now := time.Now().UTC()
		return Availability{Since: now, CountedSince: now}, nil
	}
	if err != nil {
		return Availability{}, err
	}
	availability := Availability{Since: time.Unix(since, 0).UTC(), CountedSince: time.Unix(since, 0).UTC()}

	var first int64
	err = db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(ended - started), 0) / 1000, COALESCE(MIN(started), 0) FROM hub_outages WHERE device = ?`, device).
		Scan(&availability.Outages, &availability.OfflineSeconds, &first)
	if err != nil || availability.Outages == 0 {
		return availability, err
	}
	// A device added again continues its outages from before it was removed,
	// while since moved on: the page counts them since the first one.
	if start := time.UnixMilli(first).UTC().Truncate(time.Second); start.Before(availability.Since) {
		availability.Since = start
	}
	var started, ended int64
	err = db.QueryRowContext(ctx, `SELECT started, ended FROM hub_outages WHERE device = ? ORDER BY started DESC LIMIT 1`, device).
		Scan(&started, &ended)
	if err != nil {
		return Availability{}, err
	}
	availability.LastOutage = &Outage{Start: time.UnixMilli(started).UTC(), End: time.UnixMilli(ended).UTC()}
	return availability, nil
}

// outagesLimit is how many outages readOutages returns at most.
const outagesLimit = 500

// readOutages returns the outages of device that lasted at some time from
// from to to, oldest first: the newest outagesLimit of them.
func readOutages(ctx context.Context, db *sql.DB, device string, from, to time.Time) ([]Outage, error) {
	rows, err := db.QueryContext(ctx, `SELECT started, ended FROM hub_outages WHERE device = ? AND started <= ? AND ended >= ? ORDER BY started DESC LIMIT ?`,
		device, to.UnixMilli(), from.UnixMilli(), outagesLimit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	outages := []Outage{}
	for rows.Next() {
		var started, ended int64
		if err := rows.Scan(&started, &ended); err != nil {
			return nil, err
		}
		outages = append(outages, Outage{Start: time.UnixMilli(started).UTC(), End: time.UnixMilli(ended).UTC()})
	}
	slices.Reverse(outages)
	return outages, rows.Err()
}

// noteInterval is how often an outage is written to the database while it
// lasts, so a crash of the hub loses at most that much of it. In between, the
// page gets its current end from memory, not from every failed reading.
const noteInterval = 5 * time.Minute

// watchedAgent asks the device for its usage like its Agent, and keeps track
// of the times it does not answer. Only the device's recorder calls Collect.
type watchedAgent struct {
	agent  *Agent
	db     *sql.DB
	device string
	// clock tells the time; nil for time.Now, replaced in tests.
	clock func() time.Time

	// mu guards the outage, which Collect changes and ongoing reads.
	mu sync.Mutex
	// firstFailed is when the newest reading failed, while the one before it
	// answered: a single failed reading is not an outage yet.
	firstFailed time.Time
	// outageStart is when the device stopped answering; zero while it answers.
	outageStart time.Time
	// lastFailed is the newest failed reading of the outage.
	lastFailed time.Time
	// noted is the end the database has for the outage.
	noted time.Time
	// lastEnd is when the previous outage ended. A new one starts after it,
	// so the two never share the start that keys them in the database.
	lastEnd time.Time
	// read is when Collect was called last, with the monotonic reading
	// clockJump needs.
	read time.Time
	// refusedLogged is set once the log said that the hub refuses the
	// device's address as its own.
	refusedLogged bool
	// refused is set while the newest reading was refused, as the device's
	// address is the hub's own.
	refused bool
	// pairing is why the newest reading was refused by the device, as the
	// hub has no pairing code or a wrong one for it (see pairingProblem);
	// empty when it was not. pairingLogged is the one the log said last.
	pairing       string
	pairingLogged string
	// loginRefused is set while the device is a router that answers, but
	// that the hub cannot log in to. Like an outage, one failed reading in
	// between does not end it.
	loginRefused bool
}

// Collect asks the device for its usage and notes an outage when it does not
// answer: in the database when it starts, every noteInterval while it lasts
// and when it ends, and in memory at every failed reading. A single failed
// reading, as on a flaky Wi-Fi, is no outage: one starts at the second failed
// reading in a row, and then counts from the first. A reading the hub
// refuses, as the device's address is the hub's own, is no outage either:
// the device shows as not answering, but the time is not counted, and an
// outage that lasts ends at its last failed reading. A reading the device
// refuses, as the hub has no pairing code or a wrong one for it, counts as an
// answer: the device is there, it only keeps its usage from this hub, so the
// hub keeps its availability and nothing else. So does a router the hub
// cannot log in to.
//
// A refusal can hide or split a real outage. A host name that resolves to the
// hub's own address first and to another, down, address next is refused, as
// the first refusal is the error the connection returns, so no outage is
// counted although the device is down. An outage followed by refused
// readings and then failed ones again counts as two outages, without the
// time in between.
func (w *watchedAgent) Collect(ctx context.Context) (metrics.Snapshot, error) {
	snapshot, err := w.agent.Collect(ctx)
	if ctx.Err() != nil {
		// The hub is stopping or the device was removed; the device is not to blame.
		return snapshot, err
	}
	read := w.now()
	// The outage is kept in the time the clock shows, as in the database.
	now := read.Round(0)
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.read.IsZero() && clockJump(w.read, read) {
		w.split(ctx)
	}
	w.read = read
	w.refused = errors.Is(err, errOwnAddress)
	w.pairing = pairingProblem(err)
	if w.refused && !w.refusedLogged {
		w.refusedLogged = true
		slog.Warn("a device added on the page is at an address of the hub itself, which the hub does not connect to; remove it on the page with its history kept and list it in HUB_DEVICES under the same name", "device", w.device)
	}
	if w.pairing != "" && w.pairing != w.pairingLogged {
		w.pairingLogged = w.pairing
		slog.Warn("a device does not answer this hub until it is given the device's pairing code; enter the code the device shows in the Devices dialog", "device", w.device, "problem", w.pairing)
	}
	// A device that refuses the hub its usage answered all the same.
	loginRefused := errors.Is(err, metrics.ErrLoginRefused)
	failed := err != nil && w.pairing == "" && !loginRefused
	if !failed || !w.firstFailed.IsZero() {
		w.loginRefused = loginRefused
	}
	if w.refused {
		w.firstFailed = time.Time{}
		if !w.outageStart.IsZero() {
			w.note(ctx, w.lastFailed)
			w.outageStart, w.lastEnd = time.Time{}, w.lastFailed
		}
		return snapshot, err
	}
	switch {
	case !failed:
		w.firstFailed = time.Time{}
	case w.outageStart.IsZero() && w.firstFailed.IsZero():
		w.firstFailed = now
		return snapshot, err
	}
	switch {
	case failed && w.outageStart.IsZero():
		w.outageStart = w.firstFailed
		if earliest := w.lastEnd.Truncate(time.Millisecond).Add(time.Millisecond); w.outageStart.Before(earliest) {
			w.outageStart = earliest
		}
		w.lastFailed = now
		// Until the first write succeeds, the database has none of it.
		w.noted = w.outageStart
		w.note(ctx, now)
	case failed:
		w.lastFailed = now
		if now.Sub(w.noted) >= noteInterval {
			w.note(ctx, now)
		}
	case !w.outageStart.IsZero():
		w.note(ctx, now)
		w.outageStart, w.lastEnd = time.Time{}, now
	}
	return snapshot, err
}

// clockJump reports whether the clock was set between the readings at prev
// and now, as when NTP sets the clock of a Raspberry Pi that started from a
// saved time, or the machine was suspended in between: whether the time the
// clock shows passed differs from the time the program ran by over a minute.
// Times without a monotonic reading, as in tests, never jump.
func clockJump(prev, now time.Time) bool {
	jump := now.Round(0).Sub(prev.Round(0)) - now.Sub(prev)
	return jump <= -time.Minute || jump >= time.Minute
}

// split ends the outage that lasts at its newest failed reading, after the
// clock jumped, so the jump is not counted as time offline: the clock may
// have been wrong before, or the hub was not running. A device that still
// does not answer starts a new outage as at any other time. The caller holds
// mu.
func (w *watchedAgent) split(ctx context.Context) {
	if !w.outageStart.IsZero() {
		w.note(ctx, w.lastFailed)
	}
	// Times before the jump say nothing about the times after it.
	w.firstFailed, w.outageStart, w.lastEnd = time.Time{}, time.Time{}, time.Time{}
}

// stop writes the outage that lasts up to its newest failed reading, as the
// hub stops collecting from the device: when it stops, or the device is
// removed. Only the device's recorder calls it, after its last Collect.
func (w *watchedAgent) stop(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.outageStart.IsZero() && w.noted.Before(w.lastFailed) {
		w.note(context.WithoutCancel(ctx), w.lastFailed)
	}
}

// isRefused reports whether the newest reading was refused, as the device's
// address is the hub's own.
func (w *watchedAgent) isRefused() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.refused
}

// isLoginRefused reports whether the device is a router that answers, but
// that the hub cannot log in to.
func (w *watchedAgent) isLoginRefused() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.loginRefused
}

// pairingRefused returns why the device refused the newest reading, as the
// hub has no pairing code or a wrong one for it, or empty.
func (w *watchedAgent) pairingRefused() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pairing
}

// ongoing returns the outage that lasts, ending at the newest failed reading,
// and how much of it the database does not have yet.
func (w *watchedAgent) ongoing() (outage Outage, unwritten time.Duration, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.outageStart.IsZero() {
		return Outage{}, 0, false
	}
	return Outage{Start: w.outageStart.UTC(), End: w.lastFailed.UTC()}, max(0, w.lastFailed.Sub(w.noted)), true
}

// note stores the current outage as lasting until end. The caller holds mu.
func (w *watchedAgent) note(ctx context.Context, end time.Time) {
	if end.Before(w.outageStart) {
		end = w.outageStart
	}
	_, err := w.db.ExecContext(ctx, `
		INSERT INTO hub_outages (device, started, ended) VALUES (?, ?, ?)
		ON CONFLICT (device, started) DO UPDATE SET ended = excluded.ended`,
		w.device, w.outageStart.UnixMilli(), end.UnixMilli())
	if err != nil {
		slog.Error("store that a device does not answer", "device", w.device, "error", err)
		return
	}
	w.noted = end
}

func (w *watchedAgent) now() time.Time {
	if w.clock == nil {
		return time.Now()
	}
	return w.clock()
}
