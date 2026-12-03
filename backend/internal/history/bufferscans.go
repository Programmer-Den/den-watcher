package history

import (
	"context"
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
	// A few seconds early still counts, as the readings are not exactly
	// RecentInterval apart; a clock that went back keeps one at once.
	if since := at.Sub(b.lastScan); !b.lastScan.IsZero() && since >= 0 && since < ScanEvery-RecentInterval/2 {
		return
	}
	data, err := json.Marshal(nearby.AccessPoints)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err = b.db.ExecContext(ctx, `INSERT OR REPLACE INTO buffer_scans (time, networks) VALUES (?, ?)`, at.Unix(), string(data))
	}
	if err != nil {
		if !b.scanFailing {
			b.scanFailing = true
			slog.Error("keep what the Wi-Fi sees nearby for the hub; trying again with the next reading", "error", err)
		}
		return
	}
	b.scanFailing = false
	b.lastScan = at
}

// ScansAmong returns the scans kept from after up to the last of minutes, as
// Since returned them for after: a hub that has those minutes has the scans
// too, and Since deletes both. At most ScansPerAnswer, the oldest; none
// without minutes, as a scan after the last of them follows with the next.
func (b *Buffer) ScansAmong(ctx context.Context, after time.Time, minutes []Minute) ([]NearbyScan, error) {
	if len(minutes) == 0 {
		return nil, nil
	}
	rows, err := b.db.QueryContext(ctx, `SELECT time, networks FROM buffer_scans WHERE time > ? AND time <= ? ORDER BY time LIMIT ?`,
		after.Unix(), minutes[len(minutes)-1].Time, ScansPerAnswer)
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
		// One that cannot be read, which only a damaged file has, is left
		// out rather than keeping the minutes from the hub.
		if json.Unmarshal([]byte(networks), &scan.AccessPoints) != nil {
			continue
		}
		scans = append(scans, scan)
	}
	return scans, rows.Err()
}
