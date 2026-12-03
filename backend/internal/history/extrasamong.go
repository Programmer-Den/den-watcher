package history

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// MaxExtrasBytes is how long the descriptions of the extras sent with one
// answer of minutes may be in all, as JSON. With the longest metric names in
// its values, an answer then stays below the 8 MiB a hub reads, even when
// every value is an extra with the longest texts in every language.
const MaxExtrasBytes = 4 << 20

// ExtrasAmong returns how the extras among minutes are described, of the
// descriptions described returns, or nil when they have none. Descriptions
// beyond MaxExtrasBytes are left out, in the order of their metrics; the hub
// then shows those values once the device describes them live.
func ExtrasAmong(ctx context.Context, described func(context.Context) (map[string]ExtraInfo, error), minutes []Minute) (map[string]ExtraInfo, error) {
	used := map[string]bool{}
	for _, minute := range minutes {
		for metric := range minute.Values {
			if strings.HasPrefix(metric, MetricExtra+":") {
				used[metric] = true
			}
		}
	}
	if len(used) == 0 {
		return nil, nil
	}
	all, err := described(ctx)
	if err != nil {
		return nil, err
	}
	extras := map[string]ExtraInfo{}
	size := 0
	for _, metric := range slices.Sorted(maps.Keys(used)) {
		info, ok := all[metric]
		if !ok {
			continue
		}
		encoded, err := json.Marshal(info)
		if err != nil {
			return nil, err
		}
		// The metric as the key, with its quotes, colon and comma.
		size += len(encoded) + len(metric) + 4
		if size > MaxExtrasBytes {
			break
		}
		extras[metric] = info
	}
	return extras, nil
}
