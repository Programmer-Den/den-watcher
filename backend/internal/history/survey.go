package history

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
)

// surveySchema keeps the floors drawn for the Wi-Fi coverage map and the
// points the user measured on them. A point has the networks of its scan
// itself, so the map does not empty as the phones' scans age out. IDs are
// never given twice, so a page still showing a deleted one changes no other.
const surveySchema = `
CREATE TABLE IF NOT EXISTS survey_floors (
	id    INTEGER PRIMARY KEY AUTOINCREMENT,
	name  TEXT NOT NULL,
	rooms TEXT NOT NULL -- JSON array of SurveyRoom
);
CREATE TABLE IF NOT EXISTS survey_points (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	floor     INTEGER NOT NULL, -- the survey_floors.id it is on
	x         REAL    NOT NULL, -- meters, as the rooms
	y         REAL    NOT NULL,
	device    TEXT    NOT NULL, -- the phone that scans
	time      INTEGER NOT NULL, -- when the user tapped, Unix milliseconds on the hub's clock
	scan_time INTEGER,          -- when the matched scan was made, the same; NULL until one was
	networks  TEXT              -- JSON array of SurveyNetwork; NULL until a scan was matched
);
CREATE INDEX IF NOT EXISTS survey_points_by_floor ON survey_points (floor);
CREATE INDEX IF NOT EXISTS survey_points_by_device ON survey_points (device, time);
`

const (
	// SurveyScanWithin is how long after the tap the phone's scan may be made.
	SurveyScanWithin = time.Minute
	// surveyLate is how much longer a point waits, for a scan made in time that
	// comes only with the app's next push, 30 seconds later, as over weak Wi-Fi.
	surveyLate = 30 * time.Second

	// The limits of what the page may send: more than any home has.
	maxSurveyFloors    = 10
	maxSurveyRooms     = 50
	maxSurveyPoints    = 500 // on each floor
	maxSurveyNameBytes = 100
	minSurveySide      = 0.5 // meters
	maxSurveySide      = 100
	maxSurveyMeters    = 200 // how far a room or point may be from the origin, each way
)

// ErrNoSurveyItem is returned for a floor or point the hub does not keep.
var ErrNoSurveyItem = errors.New("no such floor or point")

// SurveyInputError tells what is wrong with a floor or point.
type SurveyInputError struct{ Message string }

func (e *SurveyInputError) Error() string { return e.Message }

// SurveyRoom is a room as a rectangle: its corner closest to the origin and
// its sides, along x and along y, all in meters.
type SurveyRoom struct {
	Name   string  `json:"name"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Length float64 `json:"length"`
}

// SurveyFloor is a floor with its rooms and the points measured on it, the
// oldest first.
type SurveyFloor struct {
	ID     int64         `json:"id"`
	Name   string        `json:"name"`
	Rooms  []SurveyRoom  `json:"rooms"`
	Points []SurveyPoint `json:"points"`
}

// What became of a point's scan.
const (
	SurveyWaiting = "waiting" // none yet, but one can still come
	SurveyFailed  = "failed"  // none within SurveyScanWithin that came by surveyLate after
	SurveyDone    = "done"
)

// SurveyPoint is where the user stood with a phone, and what it heard there.
// Times are Unix seconds on the hub's clock.
type SurveyPoint struct {
	ID       int64   `json:"id"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Phone    string  `json:"phone"`
	Time     int64   `json:"time"`
	State    string  `json:"state"`
	ScanTime int64   `json:"scanTime,omitempty"`
	// Networks are the ones its scan found, the strongest first.
	Networks []SurveyNetwork `json:"networks,omitempty"`
}

// SurveyNetwork is an access point heard at a point; see
// metrics.NearbyAccessPoint.
type SurveyNetwork struct {
	ID           string  `json:"id"`
	Box          string  `json:"box"`
	SSID         string  `json:"ssid,omitempty"`
	SignalDBm    float64 `json:"signalDBm"`
	FrequencyMHz int     `json:"frequencyMHz,omitempty"`
}

// Survey returns the floors with their rooms and points, as of now.
func (s *Store) Survey(ctx context.Context, now time.Time) ([]SurveyFloor, error) {
	floors := []SurveyFloor{}
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, rooms FROM survey_floors ORDER BY id`)
	if err != nil {
		return nil, err
	}
	index := map[int64]int{}
	err = scanRows(rows, func() error {
		floor := SurveyFloor{Points: []SurveyPoint{}}
		var rooms string
		if err := rows.Scan(&floor.ID, &floor.Name, &rooms); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(rooms), &floor.Rooms); err != nil {
			return fmt.Errorf("read the rooms of floor %d: %w", floor.ID, err)
		}
		index[floor.ID] = len(floors)
		floors = append(floors, floor)
		return nil
	})
	if err != nil {
		return nil, err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT id, floor, x, y, device, time, scan_time, networks FROM survey_points ORDER BY id`)
	if err != nil {
		return nil, err
	}
	err = scanRows(rows, func() error {
		var p SurveyPoint
		var floor, tapped int64
		var scanned sql.NullInt64
		var networks sql.NullString
		if err := rows.Scan(&p.ID, &floor, &p.X, &p.Y, &p.Phone, &tapped, &scanned, &networks); err != nil {
			return err
		}
		p.Time = tapped / 1000
		switch {
		case scanned.Valid:
			p.State, p.ScanTime = SurveyDone, scanned.Int64/1000
			if err := json.Unmarshal([]byte(networks.String), &p.Networks); err != nil {
				return fmt.Errorf("read the networks of point %d: %w", p.ID, err)
			}
		case now.UnixMilli() <= tapped+(SurveyScanWithin+surveyLate).Milliseconds():
			p.State = SurveyWaiting
		default:
			p.State = SurveyFailed
		}
		// A floor added since the floors were read comes with the next read.
		if i, ok := index[floor]; ok {
			floors[i].Points = append(floors[i].Points, p)
		}
		return nil
	})
	return floors, err
}

// checkSurveyFloor returns the name and the rooms, as JSON, as they are
// stored, or a *SurveyInputError.
func checkSurveyFloor(name string, rooms []SurveyRoom) (string, string, error) {
	name, ok := surveyName(name)
	if !ok {
		return "", "", &SurveyInputError{fmt.Sprintf("a floor's name must be printable text of 1 to %d bytes", maxSurveyNameBytes)}
	}
	if len(rooms) > maxSurveyRooms {
		return "", "", &SurveyInputError{fmt.Sprintf("a floor may have at most %d rooms", maxSurveyRooms)}
	}
	stored := make([]SurveyRoom, 0, len(rooms))
	for _, room := range rooms {
		if room.Name, ok = surveyName(room.Name); !ok {
			return "", "", &SurveyInputError{fmt.Sprintf("a room's name must be printable text of 1 to %d bytes", maxSurveyNameBytes)}
		}
		if !within(room.Width, minSurveySide, maxSurveySide) || !within(room.Length, minSurveySide, maxSurveySide) {
			return "", "", &SurveyInputError{fmt.Sprintf("the sides of the room %q must be from %g to %d meters", room.Name, minSurveySide, maxSurveySide)}
		}
		if !onSurveyMap(room.X, room.Y) || !onSurveyMap(room.X+room.Width, room.Y+room.Length) {
			return "", "", &SurveyInputError{fmt.Sprintf("the room %q must be within %d meters of the origin", room.Name, maxSurveyMeters)}
		}
		stored = append(stored, room)
	}
	data, err := json.Marshal(stored)
	return name, string(data), err
}

func surveyName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	return name, name != "" && len(name) <= maxSurveyNameBytes && utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl)
}

// within is false for NaN too.
func within(v, least, most float64) bool { return v >= least && v <= most }

func onSurveyMap(x, y float64) bool {
	return within(x, -maxSurveyMeters, maxSurveyMeters) && within(y, -maxSurveyMeters, maxSurveyMeters)
}

// AddSurveyFloor stores a new floor and returns its ID.
func (s *Store) AddSurveyFloor(ctx context.Context, name string, rooms []SurveyRoom) (int64, error) {
	name, stored, err := checkSurveyFloor(name, rooms)
	if err != nil {
		return 0, err
	}
	// Counted in the same statement, so two browsers cannot pass the limit.
	var id int64
	err = s.db.QueryRowContext(ctx, `
		INSERT INTO survey_floors (name, rooms) SELECT ?, ?
		WHERE (SELECT COUNT(*) FROM survey_floors) < ? RETURNING id`, name, stored, maxSurveyFloors).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, &SurveyInputError{fmt.Sprintf("there are %d floors already, the most there can be", maxSurveyFloors)}
	}
	return id, err
}

// SetSurveyFloor changes the name and rooms of a floor; its points stay.
func (s *Store) SetSurveyFloor(ctx context.Context, id int64, name string, rooms []SurveyRoom) error {
	name, stored, err := checkSurveyFloor(name, rooms)
	if err != nil {
		return err
	}
	return foundSurveyItem(s.db.ExecContext(ctx, `UPDATE survey_floors SET name = ?, rooms = ? WHERE id = ?`, name, stored, id))
}

// DeleteSurveyFloor deletes a floor with its points.
func (s *Store) DeleteSurveyFloor(ctx context.Context, id int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM survey_points WHERE floor = ?`, id); err != nil {
			return err
		}
		return foundSurveyItem(tx.ExecContext(ctx, `DELETE FROM survey_floors WHERE id = ?`, id))
	})
}

// AddSurveyPoint stores a point the user tapped at the time at, where the
// phone stored as device is, and returns its ID. It waits for the phone's
// next scan (see MatchSurveyPoints).
func (s *Store) AddSurveyPoint(ctx context.Context, floor int64, x, y float64, device string, at time.Time) (int64, error) {
	if !onSurveyMap(x, y) {
		return 0, &SurveyInputError{fmt.Sprintf("a point must be within %d meters of the origin", maxSurveyMeters)}
	}
	var id int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO survey_points (floor, x, y, device, time) SELECT ?1, ?2, ?3, ?4, ?5
		WHERE EXISTS (SELECT 1 FROM survey_floors WHERE id = ?1)
			AND (SELECT COUNT(*) FROM survey_points WHERE floor = ?1) < ?6
		RETURNING id`, floor, x, y, device, at.UnixMilli(), maxSurveyPoints).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM survey_floors WHERE id = ?)`, floor).Scan(&exists); err != nil {
		return 0, err
	}
	if !exists {
		return 0, ErrNoSurveyItem
	}
	return 0, &SurveyInputError{fmt.Sprintf("the floor has %d points already, the most it can have", maxSurveyPoints)}
}

// DeleteSurveyPoint deletes a point.
func (s *Store) DeleteSurveyPoint(ctx context.Context, id int64) error {
	return foundSurveyItem(s.db.ExecContext(ctx, `DELETE FROM survey_points WHERE id = ?`, id))
}

// foundSurveyItem is ErrNoSurveyItem when a change found nothing to change.
func foundSurveyItem(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrNoSurveyItem
	}
	return err
}

// MatchSurveyPoints gives the scans of the phone stored as device, the
// oldest first, to its points that wait for one: each point takes the first
// scan made from its tap up to SurveyScanWithin later that found a network,
// unless another point was tapped with the phone before that scan: the user
// stood there then, as when the page did not learn of the point before. A
// phone's scans come in the order they were made, so the first one to come is
// the first made. One in a stretch the user deleted (see DeleteRoute) is left out.
func (s *Store) MatchSurveyPoints(ctx context.Context, device string, scans []FoundScan) error {
	for _, scan := range scans {
		found := surveyNetworks(scan.Found)
		if len(found) == 0 {
			continue
		}
		networks, err := json.Marshal(found)
		if err != nil {
			return err
		}
		at := scan.At.UnixMilli()
		if _, err := s.db.ExecContext(ctx, `
			UPDATE survey_points SET scan_time = ?3, networks = ?4
			WHERE device = ?1 AND scan_time IS NULL AND time >= ?2 AND time <= ?3 AND `+notDeleted+`
				AND id = (SELECT id FROM survey_points WHERE device = ?1 AND time <= ?3 ORDER BY time DESC, id DESC LIMIT 1)`,
			device, at-SurveyScanWithin.Milliseconds(), at, string(networks)); err != nil {
			return err
		}
	}
	return nil
}

// surveyNetworks are the networks a scan found, the strongest first. One
// without its signal in dBm is left out, as the map shows nothing else; the
// app always sends it.
func surveyNetworks(found []metrics.NearbyAccessPoint) []SurveyNetwork {
	networks := make([]SurveyNetwork, 0, len(found))
	for _, ap := range found {
		if ap.SignalDBm != nil {
			networks = append(networks, SurveyNetwork{ID: ap.ID, Box: ap.Box, SSID: ap.SSID, SignalDBm: *ap.SignalDBm, FrequencyMHz: ap.FrequencyMHz})
		}
	}
	slices.SortStableFunc(networks, func(a, b SurveyNetwork) int { return cmp.Compare(b.SignalDBm, a.SignalDBm) })
	return networks
}
