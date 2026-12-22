package history

import (
	"context"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestTellsTheEnergyOfEachMonthPastTheRetention(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	add := func(device string, at time.Time, minutes int, values map[string]float64) {
		t.Helper()
		for i := range minutes {
			if err := store.Add(ctx, device, at.Add(time.Duration(i)*time.Minute), values); err != nil {
				t.Fatal(err)
			}
		}
	}
	// The last hour of October and the first half hour of November, in UTC.
	october := time.Date(2025, 10, 31, 23, 0, 0, 0, time.UTC)
	add("nas", october, 90, map[string]float64{"extra:power/a": 60, "extra:power/b": -5, "extra:powerful/x": 1, MetricCPU: 50})
	// The same day again after a time switched off, which counts as none.
	add("nas", time.Date(2025, 11, 1, 20, 0, 0, 0, time.UTC), 30, map[string]float64{"extra:power/a": 120})
	add(LocalDevice, october, 60, map[string]float64{"extra:power/a": 10})

	if _, err := store.DeleteBefore(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}

	got, err := store.EnergyByMonth(ctx)
	for i := range got {
		// The averages add up with the last digits off.
		got[i].WattHours = math.Round(got[i].WattHours*1e6) / 1e6
	}
	want := []MonthEnergy{
		{"2025-11", "nas", "a", 90},
		{"2025-11", "nas", "b", 0},
		{"2025-10", LocalDevice, "a", 10},
		{"2025-10", "nas", "a", 60},
		{"2025-10", "nas", "b", 0},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("EnergyByMonth() = %v, %v; want %v", got, err, want)
	}
}
