package history

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
)

var surveyTap = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// heard is a scan made after the tap that found one access point of ssid.
func heard(after time.Duration, ssid string) FoundScan {
	dbm := -55.0
	return FoundScan{At: surveyTap.Add(after), Found: []metrics.NearbyAccessPoint{
		{ID: "0000000000aa", Box: "0000000000bb", SSID: ssid, SignalPercent: 90, SignalDBm: &dbm, FrequencyMHz: 5180},
	}}
}

func addFloor(t *testing.T, store *Store, name string) int64 {
	t.Helper()
	id, err := store.AddSurveyFloor(context.Background(), name, []SurveyRoom{{Name: "Kitchen", Width: 4, Length: 3}})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func addPoint(t *testing.T, store *Store, floor int64, phone string, at time.Time) int64 {
	t.Helper()
	id, err := store.AddSurveyPoint(context.Background(), floor, 1, 2, phone, at)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func surveyPoints(t *testing.T, store *Store, now time.Time) []SurveyPoint {
	t.Helper()
	floors, err := store.Survey(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	var points []SurveyPoint
	for _, floor := range floors {
		points = append(points, floor.Points...)
	}
	return points
}

func TestASurveyPointTakesThePhonesFirstScanAfterTheTap(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name  string
		phone string
		scans []FoundScan
		want  string // the network of the matched scan, or "" for none
	}{
		{"the first of several", "pixel", []FoundScan{heard(-time.Second, "before"), heard(20*time.Second, "first"), heard(50*time.Second, "second")}, "first"},
		{"one without a network before it", "pixel", []FoundScan{{At: surveyTap.Add(time.Second)}, heard(20*time.Second, "first")}, "first"},
		{"at the tap", "pixel", []FoundScan{heard(0, "first")}, "first"},
		{"at the last moment", "pixel", []FoundScan{heard(time.Minute, "first")}, "first"},
		{"too late", "pixel", []FoundScan{heard(61*time.Second, "late")}, ""},
		{"before the tap", "pixel", []FoundScan{heard(-time.Second, "before")}, ""},
		{"of another phone", "other", []FoundScan{heard(time.Second, "other")}, ""},
		{"none", "pixel", nil, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := openTestStore(t)
			addPoint(t, store, addFloor(t, store, "Ground"), "pixel", surveyTap)
			if got := surveyPoints(t, store, surveyTap.Add(SurveyScanWithin+surveyLate)); len(got) != 1 || got[0].State != SurveyWaiting {
				t.Fatalf("before any scan: %+v, want it waiting", got)
			}
			// Each in a push of its own.
			for _, scan := range tt.scans {
				if err := store.MatchSurveyPoints(ctx, tt.phone, []FoundScan{scan}); err != nil {
					t.Fatal(err)
				}
			}
			p := surveyPoints(t, store, surveyTap.Add(2*time.Minute))[0]
			if tt.want == "" {
				if p.State != SurveyFailed || p.Networks != nil || p.ScanTime != 0 {
					t.Errorf("point = %+v, want it failed", p)
				}
				return
			}
			want := SurveyNetwork{ID: "0000000000aa", Box: "0000000000bb", SSID: tt.want, SignalDBm: -55, FrequencyMHz: 5180}
			if p.State != SurveyDone || len(p.Networks) != 1 || p.Networks[0] != want {
				t.Errorf("point = %+v, want it done with %+v", p, want)
			}
		})
	}
}

func TestASurveyPointKeepsItsNetworksPastThePhonesRetention(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	addPoint(t, store, addFloor(t, store, "Ground"), "pixel", surveyTap)
	scan := heard(time.Second, "Den")
	weak := -80.0
	scan.Found = append([]metrics.NearbyAccessPoint{{ID: "c", SignalDBm: &weak}, {ID: "no dBm"}}, scan.Found...)
	if err := store.AddPhoneScans(ctx, "pixel", []FoundScan{scan}); err != nil {
		t.Fatal(err)
	}
	if err := store.MatchSurveyPoints(ctx, "pixel", []FoundScan{scan}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeletePhoneDataBefore(ctx, surveyTap.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, store, "phone_scans", "pixel"); n != 0 {
		t.Fatalf("%d scans left, want none", n)
	}
	p := surveyPoints(t, store, surveyTap.Add(time.Hour))[0]
	if len(p.Networks) != 2 || p.Networks[0].SSID != "Den" || p.Networks[1].ID != "c" {
		t.Errorf("networks = %+v, want the two with a signal in dBm, the strongest first", p.Networks)
	}
}

func TestAScanGoesOnlyToTheLastPointTappedBefore(t *testing.T) {
	store := openTestStore(t)
	floor := addFloor(t, store, "Ground")
	// The page did not learn of the first, so the user could tap again.
	addPoint(t, store, floor, "pixel", surveyTap)
	addPoint(t, store, floor, "pixel", surveyTap.Add(20*time.Second))
	addPoint(t, store, floor, "pixel", surveyTap.Add(40*time.Second))
	for _, scan := range []FoundScan{heard(30*time.Second, "second"), heard(35*time.Second, "later")} {
		if err := store.MatchSurveyPoints(context.Background(), "pixel", []FoundScan{scan}); err != nil {
			t.Fatal(err)
		}
	}
	p := surveyPoints(t, store, surveyTap.Add(time.Hour))
	if p[0].Networks != nil || len(p[1].Networks) != 1 || p[1].Networks[0].SSID != "second" || p[2].Networks != nil {
		t.Errorf("points = %+v, want the scan only at the second", p)
	}
}

func TestDeleteRouteDeletesTheSurveyPointsOfTheStretch(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	floor := addFloor(t, store, "Ground")
	before := addPoint(t, store, floor, "pixel", surveyTap.Add(-time.Hour))
	addPoint(t, store, floor, "pixel", surveyTap.Add(-10*time.Second)) // its scan is from within
	addPoint(t, store, floor, "pixel", surveyTap.Add(30*time.Minute))  // without a scan
	after := addPoint(t, store, floor, "pixel", surveyTap.Add(time.Hour))
	other := addPoint(t, store, floor, "other", surveyTap.Add(time.Minute))
	if err := store.MatchSurveyPoints(ctx, "pixel", []FoundScan{heard(5*time.Second, "Den")}); err != nil {
		t.Fatal(err)
	}

	// Tapped just before the stretch too, but its scan comes only once the
	// stretch was deleted.
	waiting := addPoint(t, store, floor, "pixel", surveyTap.Add(-2*time.Second))

	if _, err := store.DeleteRoute(ctx, "pixel", surveyTap, surveyTap.Add(time.Hour), kept); err != nil {
		t.Fatal(err)
	}
	if err := store.MatchSurveyPoints(ctx, "pixel", []FoundScan{heard(10*time.Second, "Den")}); err != nil {
		t.Fatal(err)
	}

	left := surveyPoints(t, store, surveyTap)
	if len(left) != 4 || left[3].ID != waiting || left[3].Networks != nil || left[0].ID != before || left[1].ID != after || left[2].ID != other {
		t.Errorf("points left = %+v, want those outside the stretch and the other phone's", left)
	}
}

func TestDeleteSurveyFloorDeletesItsPointsOnly(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	ground, upper := addFloor(t, store, "Ground"), addFloor(t, store, "Upper")
	addPoint(t, store, ground, "pixel", surveyTap)
	kept := addPoint(t, store, upper, "pixel", surveyTap)

	if err := store.DeleteSurveyFloor(ctx, ground); err != nil {
		t.Fatal(err)
	}

	if n := countRows(t, store, "survey_points", "pixel"); n != 1 {
		t.Errorf("%d points kept, want only the upper floor's", n)
	}
	if got := surveyPoints(t, store, surveyTap); len(got) != 1 || got[0].ID != kept {
		t.Errorf("points = %+v, want the upper floor's", got)
	}
	if err := store.DeleteSurveyPoint(ctx, kept); err != nil {
		t.Fatal(err)
	}
	for what, err := range map[string]error{
		"deleting the floor again":  store.DeleteSurveyFloor(ctx, ground),
		"deleting the point again":  store.DeleteSurveyPoint(ctx, kept),
		"changing the floor":        store.SetSurveyFloor(ctx, ground, "Ground", nil),
		"a point on the floor gone": func() error { _, err := store.AddSurveyPoint(ctx, ground, 0, 0, "pixel", surveyTap); return err }(),
	} {
		if !errors.Is(err, ErrNoSurveyItem) {
			t.Errorf("%s: %v, want %v", what, err, ErrNoSurveyItem)
		}
	}
	// A new floor never takes the ID of a deleted one.
	if err := store.DeleteSurveyFloor(ctx, upper); err != nil {
		t.Fatal(err)
	}
	if id := addFloor(t, store, "Attic"); id <= upper {
		t.Errorf("the new floor has ID %d, want one above %d", id, upper)
	}
}

func TestSurveyPointsOfARemovedPhoneStayWithoutTellingWhose(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	addPoint(t, store, addFloor(t, store, "Ground"), "pixel", surveyTap)
	// The points alone are enough to note it: its route and scans may have aged out.
	if devices, err := store.PhoneDataDevices(ctx); err != nil || len(devices) != 1 || devices[0] != "pixel" {
		t.Errorf("PhoneDataDevices() = %q, %v; want pixel", devices, err)
	}
	if err := store.NoteUnlink(ctx, "pixel"); err != nil {
		t.Fatal(err)
	}
	if err := store.UnlinkPhoneData(ctx, "pixel"); err != nil {
		t.Fatal(err)
	}
	if got := surveyPoints(t, store, surveyTap); len(got) != 1 || !strings.HasPrefix(got[0].Phone, RemovedPhonePrefix) {
		t.Errorf("points = %+v, want the one, of a removed phone", got)
	}
}

func TestTheSurveyRefusesWhatIsNotValid(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	room := SurveyRoom{Name: "Kitchen", X: -3, Y: 2, Width: 4, Length: 3}
	with := func(change func(*SurveyRoom)) []SurveyRoom {
		changed := room
		change(&changed)
		return []SurveyRoom{changed}
	}
	floor, err := store.AddSurveyFloor(ctx, "  Ground  ", []SurveyRoom{room})
	if err != nil {
		t.Fatal(err)
	}
	var input *SurveyInputError
	for name, tt := range map[string]struct {
		floor string
		rooms []SurveyRoom
	}{
		"no name":            {" ", nil},
		"long name":          {strings.Repeat("x", maxSurveyNameBytes+1), nil},
		"control character":  {"Ground\nfloor", nil},
		"too many rooms":     {"Ground", make([]SurveyRoom, maxSurveyRooms+1)},
		"room without name":  {"Ground", with(func(r *SurveyRoom) { r.Name = "" })},
		"room without width": {"Ground", with(func(r *SurveyRoom) { r.Width = 0 })},
		"room too long":      {"Ground", with(func(r *SurveyRoom) { r.Length = maxSurveySide + 1 })},
		"room not a number":  {"Ground", with(func(r *SurveyRoom) { r.Width = math.NaN() })},
		"room far away":      {"Ground", with(func(r *SurveyRoom) { r.X = maxSurveyMeters - 1 })},
	} {
		if _, err := store.AddSurveyFloor(ctx, tt.floor, tt.rooms); !errors.As(err, &input) {
			t.Errorf("%s: adding gave %v, want a SurveyInputError", name, err)
		}
		if err := store.SetSurveyFloor(ctx, floor, tt.floor, tt.rooms); !errors.As(err, &input) {
			t.Errorf("%s: changing gave %v, want a SurveyInputError", name, err)
		}
	}
	if _, err := store.AddSurveyPoint(ctx, floor, maxSurveyMeters+1, 0, "pixel", surveyTap); !errors.As(err, &input) {
		t.Errorf("a point far away gave %v, want a SurveyInputError", err)
	}
	floors, err := store.Survey(ctx, surveyTap)
	if err != nil || len(floors) != 1 || floors[0].Name != "Ground" || len(floors[0].Rooms) != 1 || floors[0].Rooms[0] != room {
		t.Errorf("Survey() = %+v, %v; want the floor as first stored", floors, err)
	}
	for range maxSurveyPoints {
		addPoint(t, store, floor, "pixel", surveyTap)
	}
	if _, err := store.AddSurveyPoint(ctx, floor, 0, 0, "pixel", surveyTap); !errors.As(err, &input) {
		t.Errorf("a point too many gave %v, want a SurveyInputError", err)
	}
	for range maxSurveyFloors - 1 {
		addFloor(t, store, "Another")
	}
	if _, err := store.AddSurveyFloor(ctx, "One more", nil); !errors.As(err, &input) {
		t.Errorf("a floor too many gave %v, want a SurveyInputError", err)
	}
}
