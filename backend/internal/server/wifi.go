package server

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
)

// WiFiSource reads what the devices' Wi-Fi saw nearby, in steps of whole
// hours.
type WiFiSource interface {
	WiFi(ctx context.Context, from, to time.Time, step time.Duration) (history.WiFiHistory, error)
}

// RouterBoxes tells which device each router seen on the Wi-Fi is, by the
// box of its access points (see metrics.AccessPointID), such as the nodes
// of a mesh the hub shows as devices.
type RouterBoxes interface {
	RouterBoxes(ctx context.Context) (map[string]string, error)
}

// maxWiFiSteps is about how many steps GET /api/wifi returns at most, so a
// range of a month has steps of a few hours.
const maxWiFiSteps = 200

// wifiResponse is the body of GET /api/wifi. Times are Unix seconds.
type wifiResponse struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
	history.WiFiHistory
	// Routers has the device id of each box that is a device.
	Routers map[string]string `json:"routers,omitempty"`
}

// wifiHandler serves GET /api/wifi?from=<unix seconds>&to=<unix seconds>:
// what the Wi-Fi of each device saw nearby in that range, each access point
// on its own, so the page can compare them, and which of the routers are
// devices, from routers when not nil. The range is limited to the
// retention period and ends now at the latest. While lock keeps the
// locations from the browser, only the hub's own Wi-Fi and that of
// the servers are in it: what a phone or a laptop saw tells where it was.
func wifiHandler(source WiFiSource, routers RouterBoxes, retention time.Duration, lock LocationLock, devices Devices) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		from, fromErr := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
		to, toErr := strconv.ParseInt(r.URL.Query().Get("to"), 10, 64)
		if fromErr != nil || toErr != nil || from >= to {
			http.Error(w, "from and to must be Unix times in seconds, with from before to", http.StatusBadRequest)
			return
		}
		now := time.Now()
		from = min(max(from, now.Add(-retention).Unix()), now.Unix())
		to = min(max(to, from+1), now.Unix()+1)
		step := time.Duration(to-from) * time.Second / maxWiFiSteps
		seen, err := source.WiFi(r.Context(), time.Unix(from, 0), time.Unix(to, 0), step)
		if err != nil {
			slog.Error("read what the Wi-Fi saw", "error", err)
			http.Error(w, "could not read what the Wi-Fi saw", http.StatusInternalServerError)
			return
		}
		if !locationsShown(lock, r) {
			seen = fixedOnly(seen, devices.List())
		}
		response := wifiResponse{From: from, To: to, WiFiHistory: seen}
		if routers != nil {
			// Without them the access points are only numbered.
			if response.Routers, err = routers.RouterBoxes(r.Context()); err != nil {
				slog.Warn("read which routers on the Wi-Fi are devices", "error", err)
			}
		}
		writeJSON(w, http.StatusOK, response)
	}
}

// fixedOnly returns seen with only the hub and the servers among devices,
// and only the access points they saw, each first and last seen when they
// saw it. Phones, PCs and devices removed since are left out.
func fixedOnly(seen history.WiFiHistory, devices []Device) history.WiFiHistory {
	fixed := map[string]bool{}
	for _, d := range devices {
		if d.Kind == "" || d.Kind == hub.KindServer {
			fixed[d.ID] = true
		}
	}
	kept := seen
	kept.Devices = []history.WiFiDevice{}
	for _, d := range seen.Devices {
		if fixed[d.Device] {
			kept.Devices = append(kept.Devices, d)
		}
	}
	kept.AccessPoints = []history.WiFiAccessPoint{}
	for _, ap := range seen.AccessPoints {
		var by []history.WiFiSighting
		ap.FirstSeen, ap.LastSeen = 0, 0
		for _, s := range ap.SeenBy {
			if !fixed[s.Device] {
				continue
			}
			by = append(by, s)
			for _, p := range s.Points {
				if ap.FirstSeen == 0 || p.Time < ap.FirstSeen {
					ap.FirstSeen = p.Time
				}
				ap.LastSeen = max(ap.LastSeen, p.Time)
			}
		}
		if len(by) > 0 {
			ap.SeenBy = by
			kept.AccessPoints = append(kept.AccessPoints, ap)
		}
	}
	return kept
}
