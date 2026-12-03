package history

import (
	"context"
	"math"
	"slices"
	"sort"
	"time"
)

const (
	// PhoneNearby is how far apart in time a phone's scan may be from a
	// laptop's for the phone's GPS position to place the laptop.
	PhoneNearby = 5 * time.Minute
	// MinAlikePercent is how alike the access points a phone and a laptop
	// heard must be at least, as the share of those the one that heard fewer
	// heard that the other heard too, for the
	// phone's position to place the laptop: then they were in one place.
	MinAlikePercent = 60
)

// Ways a laptop's scan is placed (DeviceWayPoint.By).
const (
	PlacedByPhone = "phone"
	PlacedByWiFi  = "wifi"
)

// DeviceWayPoint is where a scan of a PC or laptop places it.
type DeviceWayPoint struct {
	// Time is when the scan was made, in Unix seconds.
	Time int64 `json:"time"`
	// By is how it was placed: PlacedByPhone at the GPS position of a phone
	// that heard much the same within PhoneNearby, PlacedByWiFi by the
	// access points the phones placed around town, or empty when neither
	// could, which leaves a gap without Lat, Lon and Meters.
	By     string  `json:"by,omitempty"`
	Lat    float64 `json:"lat,omitempty"`
	Lon    float64 `json:"lon,omitempty"`
	Meters float64 `json:"meters,omitempty"`
	// Phone is the phone that placed it, and Alike how alike, in percent,
	// what both heard was.
	Phone string `json:"phone,omitempty"`
	Alike int    `json:"alike,omitempty"`
	// Known is how many of the access points heard are placed around town.
	Known int `json:"known"`
}

// DeviceWay places each scan of the PC or laptop stored as device from from
// up to (not including) to, the newest MaxPositionScans of them, oldest
// first: at the GPS position of the phone that heard the most alike within
// PhoneNearby, at least MinAlikePercent alike, or else by the access points
// the phones placed around town (see TownWiFi). Nothing leaves the hub.
func (s *Store) DeviceWay(ctx context.Context, device string, from, to time.Time) ([]DeviceWayPoint, error) {
	scans, err := s.townScans(ctx, `
		SELECT device, time, networks FROM device_scans
		WHERE device = ? AND time >= ? AND time < ? ORDER BY time DESC LIMIT ?`, device, from.Unix(), to.Unix(), MaxPositionScans)
	if err != nil || len(scans) == 0 {
		return []DeviceWayPoint{}, err
	}
	slices.Reverse(scans)
	learned, err := s.learnSpots(ctx)
	if err != nil {
		return nil, err
	}
	near := PhoneNearby / time.Second
	// Only those within PhoneNearby of one of the laptop's, however many
	// the phones made meanwhile.
	phones, err := s.townScans(ctx, `
		SELECT p.device, p.time, p.networks FROM phone_scans p
		WHERE p.time >= ?2 AND p.time <= ?3 AND p.device NOT IN (SELECT unlinked FROM phone_unlinking)
		AND EXISTS (SELECT 1 FROM device_scans d WHERE d.device = ?1 AND d.time >= ?4 AND d.time < ?5 AND d.time BETWEEN p.time - ?6 AND p.time + ?6)
		ORDER BY p.time DESC`, device, scans[0].time-int64(near), scans[len(scans)-1].time+int64(near), from.Unix(), to.Unix(), int64(near))
	if err != nil {
		return nil, err
	}
	gps, err := s.scanPoints(ctx, phones)
	if err != nil {
		return nil, err
	}
	slices.Reverse(phones)
	way := make([]DeviceWayPoint, 0, len(scans))
	for _, sc := range scans {
		placed := placeByWiFi(learned.spots, sc, nil)
		point := DeviceWayPoint{Time: sc.time, Known: placed.Known}
		if phone, p, alike, ok := phoneNearby(sc, phones, gps); ok {
			point.By, point.Phone, point.Alike = PlacedByPhone, phone, alike
			point.Lat, point.Lon = round6(p.lat), round6(p.lon)
			point.Meters = math.Round(max(p.accuracy, townMinMeters))
		} else if placed.Known > 0 {
			point.By = PlacedByWiFi
			point.Lat, point.Lon, point.Meters = placed.Lat, placed.Lon, placed.Meters
		}
		way = append(way, point)
	}
	return way, nil
}

// phoneNearby returns the phone whose scan within PhoneNearby of sc heard the
// most alike access points, at least MinAlikePercent, where its route places
// that scan, and how alike, in percent; phones are oldest first. Of equally
// alike ones, the closest in time wins.
func phoneNearby(sc townScan, phones []townScan, gps map[scanKey]positionPoint) (string, positionPoint, int, bool) {
	near := int64(PhoneNearby / time.Second)
	heard := make(map[string]bool, len(sc.networks))
	for _, n := range sc.networks {
		heard[n.ID] = true
	}
	var best positionPoint
	var phone string
	bestAlike, bestApart := 0.0, int64(0)
	for i := sort.Search(len(phones), func(i int) bool { return phones[i].time >= sc.time-near }); i < len(phones) && phones[i].time <= sc.time+near; i++ {
		ph := phones[i]
		p, ok := gps[scanKey{ph.device, ph.time}]
		if !ok || len(ph.networks) == 0 {
			continue
		}
		shared := 0
		for _, n := range ph.networks {
			if heard[n.ID] {
				shared++
			}
		}
		// Of the fewer heard, as one radio hears more than the other, such
		// as a phone on 6 GHz too or weak ones further off.
		alike := float64(shared) / float64(min(len(heard), len(ph.networks))) * 100
		apart := max(ph.time-sc.time, sc.time-ph.time)
		if alike >= MinAlikePercent && (alike > bestAlike || alike == bestAlike && apart < bestApart) {
			best, phone, bestAlike, bestApart = p, ph.device, alike, apart
		}
	}
	return phone, best, int(math.Round(bestAlike)), phone != ""
}
