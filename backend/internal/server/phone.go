package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"slices"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

// AwayHub takes the pushes that come to the away port, each with the
// phone's or device's key besides its pairing code (see hub.Hub.ReceiveAway
// and hub.Hub.ReceiveDevice).
type AwayHub interface {
	AwayKey(code, key string) bool
	ReceiveAway(ctx context.Context, code, key string, push hub.Push) (hub.PushAnswer, error)
	DeviceKey(code, key string) bool
	ReceiveDevice(ctx context.Context, code, key string, push hub.MinutesAnswer, received time.Time) (hub.DevicePushAnswer, error)
	AwayMember(code, phoneKey, deviceKey string) bool
}

// NewAway returns the handler for the away port: POST /api/phone/minutes
// and POST /api/device/minutes, which take a push only with the
// phone's key in hub.KeyHeader, or the device's in hub.DeviceKeyHeader,
// checked before the body is read, and GET hub.AwayStatusPath, which
// answers status, the remote status page's devices, to a phone or PC the
// hub has, with its key. A phone's push is answered with alerts (see
// PhoneAlerts). Everything else is not found.
func NewAway(h AwayHub, status func() []hub.AwayDevice, alerts func() []hub.PhoneAlert) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+hub.AwayStatusPath, func(w http.ResponseWriter, r *http.Request) {
		if !h.AwayMember(pairing.Header(r.Header, pairing.CodeHeader), r.Header.Get(hub.KeyHeader), r.Header.Get(hub.DeviceKeyHeader)) {
			answerLate(w, r, "no phone or PC on this hub has this pairing code and key; pair it at home first")
			return
		}
		writeJSON(w, http.StatusOK, hub.AwayStatus{Devices: status()})
	})
	push := pushHandler(func(r *http.Request, push hub.Push, _ []byte) (hub.PushAnswer, error) {
		return h.ReceiveAway(r.Context(), pairing.Header(r.Header, pairing.CodeHeader), r.Header.Get(hub.KeyHeader), push)
	}, alerts)
	mux.HandleFunc("POST "+hub.PhoneMinutesPath, func(w http.ResponseWriter, r *http.Request) {
		if !h.AwayKey(pairing.Header(r.Header, pairing.CodeHeader), r.Header.Get(hub.KeyHeader)) {
			wrongCode(w, r)
			return
		}
		push(w, r)
	})
	mux.HandleFunc("POST "+hub.DeviceMinutesPath, func(w http.ResponseWriter, r *http.Request) {
		// Before the body is read, so a slow upload does not count as the
		// device's clock being behind.
		received := time.Now()
		code, key := pairing.Header(r.Header, pairing.CodeHeader), r.Header.Get(hub.DeviceKeyHeader)
		if !h.DeviceKey(code, key) {
			wrongDeviceCode(w, r)
			return
		}
		if !isJSON(r) {
			writeJSON(w, http.StatusUnsupportedMediaType, problemResponse{problemRequest, "send the minutes as application/json"})
			return
		}
		var push hub.MinutesAnswer
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, hub.MaxPushBytes)).Decode(&push); err != nil {
			if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
				writeJSON(w, http.StatusRequestEntityTooLarge, problemResponse{problemRequest, "the minutes are larger than the hub reads; send fewer values per push"})
				return
			}
			writeJSON(w, http.StatusBadRequest, problemResponse{problemRequest, "the minutes are not valid JSON: " + err.Error()})
			return
		}
		answer, err := h.ReceiveDevice(r.Context(), code, key, push, received)
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, answer)
		case errors.Is(err, hub.ErrUnknownDevice):
			wrongDeviceCode(w, r)
		case errors.Is(err, hub.ErrDevicePushTooLarge):
			writeJSON(w, http.StatusRequestEntityTooLarge, problemResponse{problemRequest, err.Error()})
		case errors.Is(err, context.Canceled):
			// The device went away; it sends them again.
			http.Error(w, "the request was cancelled", http.StatusServiceUnavailable)
		default:
			slog.Error("store the minutes a device sent from away", "error", err)
			http.Error(w, "could not store the minutes; the device sends them again", http.StatusInternalServerError)
		}
	})
	return mux
}

// wrongCode answers a push with a code no phone has a second late, as a
// wrong code is on a device, so codes cannot be tried quickly.
func wrongCode(w http.ResponseWriter, r *http.Request) {
	answerLate(w, r, "no phone on this hub has this pairing code; add the phone in the hub's Devices dialog with the code its app shows")
}

// wrongDeviceCode answers a push from a device with a code or key the hub
// does not know a second late, as wrongCode does.
func wrongDeviceCode(w http.ResponseWriter, r *http.Request) {
	answerLate(w, r, "no PC or laptop on this hub has this pairing code and key; add it on the hub, or give its pairing code again in the Devices dialog")
}

// answerLate refuses a pairing code a second late, with message.
func answerLate(w http.ResponseWriter, r *http.Request, message string) {
	select {
	case <-time.After(wrongCodeDelay):
	case <-r.Context().Done():
		return
	}
	pairing.SetHeader(w.Header(), pairing.ProblemHeader, "wrong")
	http.Error(w, message, http.StatusForbidden)
}

// isJSON reports whether a request's body is application/json.
func isJSON(r *http.Request) bool {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return mediaType == "application/json"
}

// maxPhoneAlerts is how many alerts a phone is told, so the answer stays
// below the 64 KiB its app reads.
const maxPhoneAlerts = 50

// PhoneAlerts returns what tells a phone the alerts that last on devices, the
// ones that need action first, or nil during the quiet hours.
func PhoneAlerts(devices Devices, quiet QuietHours) func() []hub.PhoneAlert {
	return func() []hub.PhoneAlert {
		if quiet != nil && quiet.Quiet(time.Now()) {
			return nil
		}
		active := []hub.PhoneAlert{}
		for _, d := range devices.List() {
			for _, a := range d.Alerts {
				active = append(active, hub.PhoneAlert{
					ID: a.ID, Device: d.Name, Kind: string(a.Kind), Subject: a.Subject, Level: string(a.Level), Value: a.Value,
				})
			}
		}
		// "alert" sorts before "warning".
		slices.SortStableFunc(active, func(a, b hub.PhoneAlert) int { return cmp.Compare(a.Level, b.Level) })
		return active[:min(len(active), maxPhoneAlerts)]
	}
}

// pushHandler serves POST /api/phone/minutes: what a phone kept of its own
// usage, sent by the phone with its pairing code (see hub.Push), which
// receive takes, answered with alerts too. A code no phone has is answered a
// second late, as a wrong code is on a device, so codes cannot be tried
// quickly.
func pushHandler(receive func(r *http.Request, push hub.Push, body []byte) (hub.PushAnswer, error), alerts func() []hub.PhoneAlert) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isJSON(r) {
			writeJSON(w, http.StatusUnsupportedMediaType, problemResponse{problemRequest, "send the push as application/json"})
			return
		}
		// Read whole first, as the app proves the push as it sent it.
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, hub.MaxPushBytes))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, problemResponse{problemRequest, "the push could not be read: " + err.Error()})
			return
		}
		var push hub.Push
		// Fields a newer app sends are left out, so it can still push to an
		// older hub.
		if err := json.Unmarshal(body, &push); err != nil {
			writeJSON(w, http.StatusBadRequest, problemResponse{problemRequest, "the push is not valid JSON: " + err.Error()})
			return
		}
		answer, err := receive(r, push, body)
		switch {
		case err == nil:
			answer.Alerts = alerts()
			writeJSON(w, http.StatusOK, answer)
		case errors.Is(err, hub.ErrUnknownPhone):
			wrongCode(w, r)
		case errors.Is(err, hub.ErrStaleProof):
			// The app makes the proof again with the hub's time, the Date of
			// this answer.
			pairing.SetHeader(w.Header(), pairing.ProblemHeader, "stale")
			http.Error(w, err.Error(), http.StatusForbidden)
		case errors.Is(err, hub.ErrPushTooLarge):
			writeJSON(w, http.StatusRequestEntityTooLarge, problemResponse{problemRequest, err.Error()})
		default:
			writeProblem(w, err)
		}
	}
}
