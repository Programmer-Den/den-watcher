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
}

// AddWiFi keeps what the device's Wi-Fi sees nearby at a reading, once every
// ScanEvery, for a hub to fetch with the minutes up to it. Nothing is kept
// without the Wi-Fi add-on or with none in range. The buffer holds only the
// machine's own, so device is not stored, as for Add.
func (b *Buffer) AddWiFi(_ string, at time.Time, nearby *metrics.NearbyWiFi) {
	nearby = metrics.CleanNearbyWiFi(nearby)
	if nearby == nil || len(nearby.AccessPoints) == 0 {
		return
	}
	b.scanMu.Lock()
	defer b.scanMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// After a restart, from the newest kept, so restarting often keeps no
	// more of them.
	if b.lastScan.IsZero() {
		var newest sql.NullInt64
		if b.db.QueryRowContext(ctx, `SELECT MAX(time) FROM buffer_scans`).Scan(&newest) == nil && newest.Valid {
			b.lastScan = time.Unix(newest.Int64, 0)
		}
	}
	// A few seconds early still counts, as the readings are not exactly
	// RecentInterval apart; a clock that went back keeps one at once.
	if since := at.Sub(b.lastScan); !b.lastScan.IsZero() && since >= 0 && since < ScanEvery-RecentInterval/2 {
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

// ScansAmong returns the scans kept from after up to the last of minutes, as
// Since returned them for after, and the minutes they go with: a hub that has
// those minutes has the scans too, and Since deletes both. With more than
// ScansPerAnswer scans among them, the minutes end before the first scan
// left out, which follows with them in the next answer, so more is then set;
// the first minute always stays, as the hub would ask for the same again.
// None without minutes, as a scan after the last of them follows with the
// next.
func (b *Buffer) ScansAmong(ctx context.Context, after time.Time, minutes []Minute) ([]NearbyScan, []Minute, bool, error) {
	if len(minutes) == 0 {
		return nil, minutes, false, nil
	}
	rows, err := b.db.QueryContext(ctx, `SELECT time, networks FROM buffer_scans WHERE time > ? AND time <= ? ORDER BY time LIMIT ?`,
		after.Unix(), minutes[len(minutes)-1].Time, ScansPerAnswer+1)
	if err != nil {
		return nil, nil, false, err
	}
	defer func() { _ = rows.Close() }()
	var scans []NearbyScan
	var cut int64
	for rows.Next() {
		var scan NearbyScan
		var networks string
		if err := rows.Scan(&scan.Time, &networks); err != nil {
			return nil, nil, false, err
		}
		if len(scans) == ScansPerAnswer {
			cut = scan.Time
			break
		}
		// One that cannot be read, which only a damaged file has, is left
		// out rather than keeping the minutes from the hub.
		if json.Unmarshal([]byte(networks), &scan.AccessPoints) != nil {
			continue
		}
		scans = append(scans, scan)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, false, err
	}
	if cut == 0 {
		return scans, minutes, false, nil
	}
	kept := 1
	for kept < len(minutes) && minutes[kept].Time < cut {
		kept++
	}
	last := minutes[kept-1].Time
	for len(scans) > 0 && scans[len(scans)-1].Time > last {
		scans = scans[:len(scans)-1]
	}
	return scans, minutes[:kept], true, nil
}
