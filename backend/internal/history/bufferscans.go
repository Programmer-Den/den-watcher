package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
)

// bufferScansSchema keeps the scans of the Wi-Fi networks nearby a device
// without a history of its own, one row per scan, until every hub has the
// minutes up to it, so a hub can tell where a laptop was, also while it was
// away; see Buffer.AddWiFi.
const bufferScansSchema = `
CREATE TABLE IF NOT EXISTS buffer_scans (
	time     INTEGER NOT NULL PRIMARY KEY, -- Unix time in seconds
	networks TEXT    NOT NULL  -- JSON array of metrics.NearbyAccessPoint
) WITHOUT ROWID;
`

const (
	// ScanEvery is how often a device without a history of its own keeps
	// what its Wi-Fi sees nearby: as often as the Wi-Fi add-on asks for a
	// scan, as the networks seldom change between.
	ScanEvery = 5 * time.Minute
	// ScansPerAnswer is how many scans one answer with minutes has at most,
	// as many as one push of a phone. The minutes of one answer cover two
	// hours at most, which have 25 scans.
	ScansPerAnswer = 30
)

// NearbyScan is one scan of the Wi-Fi networks nearby a device: Time in Unix
// seconds on its clock, and the access points it heard.
type NearbyScan struct {
	Time         int64                       `json:"time"`
	AccessPoints []metrics.NearbyAccessPoint `json:"accessPoints"`
	// Survey is set by the app on a scan of its survey for the coverage map.
	// Only those are matched to the map's points: its other ones may hold
	// networks heard up to 2 minutes before, at another spot.
	Survey bool `json:"survey,omitempty"`
}

// AddWiFi keeps what the device's Wi-Fi sees nearby at a reading, once every
// ScanEvery, for a hub to fetch with the minutes up to it. Nothing is kept
// without the Wi-Fi add-on or with none in range. The buffer holds only the
// machine's own, so device is not stored, as for Add.
func (b *Buffer) AddWiFi(_ string, at time.Time, nearby *metrics.NearbyWiFi) {
	if nearby == nil || len(nearby.AccessPoints) == 0 {
		return
	}
	b.scanMu.Lock()
	defer b.scanMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// After a restart, from the newest kept, so restarting often keeps no
	// more of them.
	if !b.scansRead {
		var newest sql.NullInt64
		if b.db.QueryRowContext(ctx, `SELECT MAX(time) FROM buffer_scans`).Scan(&newest) == nil {
			b.scansRead = true
			if newest.Valid {
				b.lastScan = time.Unix(newest.Int64, 0)
			}
		}
	}
	// A few seconds early still counts, as the readings are not exactly
	// RecentInterval apart; a clock that went back keeps one at once.
	if since := at.Sub(b.lastScan); !b.lastScan.IsZero() && since >= 0 && since < ScanEvery-RecentInterval/2 {
		return
	}
	nearby = metrics.CleanNearbyWiFi(nearby)
	if len(nearby.AccessPoints) == 0 {
		return
	}
	// Also after a failure, so a slow or locked database does not hold up
	// every reading.
	b.lastScan = at
	data, err := json.Marshal(nearby.AccessPoints)
	if err == nil {
		_, err = b.db.ExecContext(ctx, `INSERT OR REPLACE INTO buffer_scans (time, networks) VALUES (?, ?)`, at.Unix(), string(data))
	}
	if err != nil {
		if !b.scanFailing {
			b.scanFailing = true
			slog.Error("keep what the Wi-Fi sees nearby for the hub; trying again in 5 minutes", "error", err)
		}
		return
	}
	b.scanFailing = false
}

// scansAmong returns the scans kept from after up to the last of minutes, as
// Since read them for after, and the minutes they go with: a hub that has
// those minutes has the scans too, and Since deletes both. With more than
// ScansPerAnswer scans among them, the minutes end before the first scan
// left out, which follows with them in the next answer, so more is then set.
// The first minute the hub stores always stays, as it would ask for the same
// again: when more than ScansPerAnswer come before it, as when the device kept
// scans but no minutes for a while, ScansPerAnswer of them spread evenly
// over that time go. None without minutes, as a scan after the last of them
// follows with the next.
func (b *Buffer) scansAmong(ctx context.Context, after time.Time, minutes []Minute) ([]NearbyScan, []Minute, bool, error) {
	if len(minutes) == 0 {
		return nil, minutes, false, nil
	}
	scans, err := b.readScans(ctx, after.Unix(), minutes[len(minutes)-1].Time, ScansPerAnswer+1)
	if err != nil || len(scans) <= ScansPerAnswer {
		return scans, minutes, false, err
	}
	// The first minute the hub stores, as it skips one less than half a
	// minute after the time it asked after; the answer never ends before
	// it, or the hub would ask for the same again.
	first := 0
	for first < len(minutes)-1 && minutes[first].Time < after.Unix()+int64(SampleInterval/time.Second/2) {
		first++
	}
	cut := scans[ScansPerAnswer].Time
	if cut <= minutes[first].Time {
		all, err := b.readScans(ctx, after.Unix(), minutes[first].Time, -1)
		if err != nil {
			return nil, nil, false, err
		}
		// Fewer once the span deleted some meanwhile.
		if len(all) <= ScansPerAnswer {
			return all, minutes[:first+1], len(minutes) > first+1, nil
		}
		spread := make([]NearbyScan, 0, ScansPerAnswer)
		for i := range ScansPerAnswer {
			// Both ends among them, the newest closest to the minute.
			spread = append(spread, all[i*(len(all)-1)/(ScansPerAnswer-1)])
		}
		return spread, minutes[:first+1], len(minutes) > first+1, nil
	}
	kept := first + 1
	for kept < len(minutes) && minutes[kept].Time < cut {
		kept++
	}
	// Those after the last minute follow with it in the next answer.
	last := minutes[kept-1].Time
	scans = scans[:ScansPerAnswer]
	for len(scans) > 0 && scans[len(scans)-1].Time > last {
		scans = scans[:len(scans)-1]
	}
	return scans, minutes[:kept], true, nil
}

// readScans reads the scans after from up to to, the oldest first, at most
// limit of them, or all with a negative one. One that cannot be read, which
// only a damaged file has, is handed out without access points rather than
// keeping the minutes from the hub, which then leaves it out.
func (b *Buffer) readScans(ctx context.Context, from, to int64, limit int) ([]NearbyScan, error) {
	rows, err := b.db.QueryContext(ctx, `SELECT time, networks FROM buffer_scans WHERE time > ? AND time <= ? ORDER BY time LIMIT ?`, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var scans []NearbyScan
	for rows.Next() {
		var scan NearbyScan
		var networks string
		if err := rows.Scan(&scan.Time, &networks); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(networks), &scan.AccessPoints) != nil {
			scan.AccessPoints = nil
		}
		scans = append(scans, scan)
	}
	return scans, rows.Err()
}
