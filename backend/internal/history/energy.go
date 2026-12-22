package history

import "context"

// powerPrefix is what the metrics of the power add-on start with; their values
// are in watts.
const powerPrefix = MetricExtra + ":power/"

// MonthEnergy is the energy one value of a device's power add-on used in one
// month.
type MonthEnergy struct {
	// Month is the calendar month in UTC, such as "2026-12".
	Month  string `json:"month"`
	Device string `json:"device"`
	// ID is the value's id in the power add-on, such as "raspberry-pi".
	ID        string  `json:"id"`
	WattHours float64 `json:"wattHours"`
}

// EnergyByMonth returns the energy every value of the devices' power add-ons
// used in each month, newest month first. It comes from the daily averages, so
// it reaches back past the retention: a day's average power times the minutes
// it is over, so time a device was off or not read counts as none.
func (s *Store) EnergyByMonth(ctx context.Context) ([]MonthEnergy, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT strftime('%Y-%m', time, 'unixepoch') AS month, device, substr(metric, length(?1) + 1), SUM(MAX(value, 0) * count) / 60
		FROM samples_daily
		WHERE metric LIKE ?1 || '%'
		GROUP BY month, device, metric
		ORDER BY month DESC, device, metric`, powerPrefix)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	used := []MonthEnergy{}
	for rows.Next() {
		var m MonthEnergy
		if err := rows.Scan(&m.Month, &m.Device, &m.ID, &m.WattHours); err != nil {
			return nil, err
		}
		used = append(used, m)
	}
	return used, rows.Err()
}
