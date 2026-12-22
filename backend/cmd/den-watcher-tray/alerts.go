package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// hubAskedWithin is how long ago the hub must have asked this PC for its
// usage, which it does every 5 seconds, for the icon to ask the hub: on
// another network, another device may have the hub's address.
const hubAskedWithin = time.Minute

// Windows takes a notification's title and text up to these lengths, in
// UTF-16 units.
const (
	maxNoticeTitle = 63
	maxNoticeText  = 255
)

// hubAlert is an alert that lasts on one of the hub's devices, as its page
// has it.
type hubAlert struct {
	ID      int64    `json:"id"`
	Kind    string   `json:"kind"`
	Subject string   `json:"subject"`
	Level   string   `json:"level"`
	Value   *float64 `json:"value"`
	// device is the name of its device, empty for the hub itself.
	device string
}

// key is how alertsTold keeps the alert, so a warning that becomes an alert
// is told about again.
func (a hubAlert) key() string { return strconv.FormatInt(a.ID, 10) + ":" + a.Level }

// alertsPage is where the page is whose alerts are told about: the hub's
// while it collects from this PC, or this PC's own when it shows one. Empty
// for none, as away from home.
func alertsPage(told hubAnswer, own settings, now time.Time) string {
	switch {
	case told.Away != nil:
		return ""
	case told.URL != "" && now.Sub(time.Unix(told.LastSent, 0)) < hubAskedWithin:
		return told.URL
	case told.URL == "" && own.website:
		return own.pageURL()
	}
	return ""
}

// askAlerts asks the hub whose page is at page for the alerts that last on
// its devices, and whether it is within its quiet hours.
func askAlerts(ctx context.Context, client *http.Client, page string) (active []hubAlert, quiet bool, err error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, page+"api/devices", http.NoBody)
	if err != nil {
		return nil, false, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("GET /api/devices answered %s", response.Status)
	}
	var body struct {
		Devices []struct {
			Name   string     `json:"name"`
			Alerts []hubAlert `json:"alerts"`
		} `json:"devices"`
		AlertsQuiet bool `json:"alertsQuiet"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&body); err != nil {
		return nil, false, err
	}
	for _, d := range body.Devices {
		for _, a := range d.Alerts {
			a.device = d.Name
			active = append(active, a)
		}
	}
	// The ones that need action first, as only the first lines fit; "alert"
	// sorts before "warning".
	slices.SortStableFunc(active, func(a, b hubAlert) int {
		return cmp.Compare(a.Level, b.Level)
	})
	return active, body.AlertsQuiet, nil
}

// newAlerts returns the alerts of active that are not in told, the keys of
// the ones that lasted before, and the keys to keep for the next time.
func newAlerts(told string, active []hubAlert) (fresh []hubAlert, keep string) {
	before := strings.Split(told, ",")
	keys := make([]string, 0, len(active))
	for _, a := range active {
		keys = append(keys, a.key())
		if !slices.Contains(before, a.key()) {
			fresh = append(fresh, a)
		}
	}
	return fresh, strings.Join(keys, ",")
}

// notice is the title and text of the notification about alerts: the device
// and what is wrong, or for several how many they are and a line for each.
func (t texts) notice(alerts []hubAlert) (title, text string) {
	if len(alerts) == 1 {
		return clip(t.deviceText(alerts[0]), maxNoticeTitle), clip(t.alertText(alerts[0]), maxNoticeText)
	}
	lines := make([]string, 0, len(alerts))
	for _, a := range alerts {
		lines = append(lines, t.deviceText(a)+": "+t.alertText(a))
	}
	return fmt.Sprintf(t.newAlerts, len(alerts)), clip(strings.Join(lines, "\n"), maxNoticeText)
}

func (t texts) deviceText(a hubAlert) string {
	return cmp.Or(printable(a.device), t.hostHub)
}

// alertText is what an alert is about, as the website words it.
func (t texts) alertText(a hubAlert) string {
	subject := printable(a.Subject)
	if a.Kind == "throttling" {
		conditions := strings.Split(subject, ",")
		for i, c := range conditions {
			conditions[i] = cmp.Or(t.throttling[c], c)
		}
		subject = strings.Join(conditions, ", ")
	}
	value := ""
	if a.Value != nil {
		unit := "%"
		if a.Kind == "temperature" {
			unit = "°C"
		}
		value = fmt.Sprintf("%.0f %s", *a.Value, unit)
	}
	text := cmp.Or(t.alertKinds[a.Kind], t.otherAlert)
	return strings.NewReplacer("{subject}", subject, "{value}", value).Replace(text)
}

// clip shortens text to limit UTF-16 units, as Windows counts them.
func clip(text string, limit int) string {
	if len(utf16.Encode([]rune(text))) <= limit {
		return text
	}
	units := 1 // for the …
	for i, r := range text {
		if units += utf16.RuneLen(r); units > limit {
			return text[:i] + "…"
		}
	}
	return text
}
