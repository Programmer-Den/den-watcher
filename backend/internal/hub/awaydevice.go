package hub

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

// DeviceMinutesPath is where a PC or laptop away from home sends the minutes
// it kept to the away port: POST, with a MinutesAnswer as the body, its
// pairing code in pairing.CodeHeader and its key in DeviceKeyHeader, answered
// with a DevicePushAnswer.
const DeviceMinutesPath = "/api/device/minutes"

// DeviceKeyHeader carries the device's key in hex on a push to the away port.
// Unlike the pairing code, which the device shows, only the hub and the
// device know it.
const DeviceKeyHeader = "Den-Watcher-Device-Key"

// AwayHeader is sent to a PC or laptop with every request for its minutes
// (see MinutesPath) once the hub has an away port and the device's pairing
// code: "<address> <pin> <proof> [<key>]", where the device reaches the hub
// from outside the local network (see Away), proven with the device's key as
// a phone's answer is (see awayProof), and the device's key in hex. The key
// goes only to a device ready for it and is left out once the device proved
// with AwayKeptHeader that it keeps it, so whatever answers at the device's
// address later cannot pick it up; the device takes an address and pin then
// only with the proof. A request without it tells that the hub has no away
// port, or that the device is not a PC or laptop on the hub.
const AwayHeader = "Den-Watcher-Away"

// AwayKeptHeader is sent by a data-only device with its answer for the
// minutes, once the hub told it AwayHeader: while it keeps its key, the
// HMAC-SHA256 with the key of "den-watcher device key kept", in hex, which
// only the device with the key can make, and "none" until it has one.
const AwayKeptHeader = "Den-Watcher-Away-Kept"

// ErrUnknownDevice is a push to the away port with a pairing code no device
// on the hub has, or with a wrong key.
var ErrUnknownDevice = errors.New("no device added on the hub has this pairing code")

// ErrDevicePushTooLarge is a push from a device with more minutes or values
// than one push may have.
var ErrDevicePushTooLarge = fmt.Errorf("a push may have at most %d minutes, %d values and %d scans of the Wi-Fi; send the rest in another push", MinutesPerAnswer, ValuesPerAnswer, history.ScansPerAnswer)

// DevicePushAnswer is the answer to a push of a device.
type DevicePushAnswer struct {
	// After is the device's time of the newest minute the hub has; the
	// device sends the ones after it next.
	After int64 `json:"after"`
}

// deviceKey is the key of the device with the pairing code, which it is told
// at home with AwayHeader: made from the hub's secret, so only the hub can
// tell it, and not the same as a phone's with the same code.
func deviceKey(secret []byte, code string) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("den-watcher device key " + code))
	return mac.Sum(nil)
}

// awayHeader returns what is sent as AwayHeader to the device with the
// pairing code, or empty without an away port. The key goes only to a device
// that is ready for it, which answered the last request for its minutes with
// AwayKeptHeader, so not to one that would never use it, such as one with a
// website of its own or on an older version.
func (h *Hub) awayHeader(code string, ready bool) string {
	away := h.away.Load()
	if away == nil || away.Address == "" || code == "" {
		return ""
	}
	key := deviceKey(h.phoneSecret, pairing.Normalize(code))
	// Proven with the key, as for phones, so only the hub can tell the
	// device where to send once it keeps the key.
	told := away.Address + " " + away.Pin + " " + awayProof(key, *away)
	if !ready {
		return told
	}
	kept, err := h.keyKept(key)
	if err != nil {
		// Not sent while that is not known: it may be kept, and the key
		// would then go to whatever answers at the device's address.
		if !h.keyKeptFailing.Swap(true) {
			slog.Error("read whether a device keeps its key; not sending it until that works", "error", err)
		}
		return told
	}
	h.keyKeptFailing.Store(false)
	if !kept {
		told += " " + hex.EncodeToString(key)
	}
	return told
}

// keyKept reports whether the device with key proved that it keeps it.
func (h *Hub) keyKept(key []byte) (bool, error) {
	hash := keyHash(key)
	if _, ok := h.keysKept.Load(hash); ok {
		return true, nil
	}
	forgotten := h.keysForgotten.Load()
	var kept bool
	err := h.store.DB().QueryRowContext(context.WithoutCancel(h.ctx), `SELECT EXISTS (SELECT 1 FROM hub_phone_keys_given WHERE key_hash = ?)`, hash).Scan(&kept)
	// Not cached when the note was deleted meanwhile, as when the owner
	// gave the code again: the deleting side clears the cache after it
	// counted, so a note cached before that is cleared too.
	if kept && h.keysForgotten.Load() == forgotten {
		h.keysKept.Store(hash, true)
	}
	return kept, err
}

// awayKept notes that the device with the pairing code keeps its key, when
// proof, its AwayKeptHeader, proves it, so the key is not sent again.
func (h *Hub) awayKept(code, proof string) {
	code = pairing.Normalize(code)
	key := deviceKey(h.phoneSecret, code)
	if proof == "none" {
		// The key is given only once, so whatever answers at the device's
		// address cannot ask for it again; the owner gives it again.
		if kept, err := h.keyKept(key); err == nil && kept {
			if _, warned := h.keysLost.LoadOrStore(keyHash(key), true); !warned {
				h.mu.Lock()
				var name string
				if r := h.deviceWith(code); r != nil {
					name = r.ShownName()
				}
				h.mu.Unlock()
				slog.Warn("a PC no longer has the key for the away port it was given, as after its database was restored, so it cannot send from away; give its pairing code again in the Devices dialog to hand the key over once more", "device", name)
			}
		}
		return
	}
	got, err := hex.DecodeString(proof)
	if err != nil || !hmac.Equal(got, keptProof(key)) {
		return
	}
	if kept, err := h.keyKept(key); err != nil || kept {
		return
	}
	// Only for a device still added with the code, so an answer that comes
	// in after it was removed, or given its code again, does not note it.
	// Held while noting it, as removing the device or giving its code again
	// forgets the note under it.
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.deviceWith(code) == nil {
		return
	}
	if _, err := giveKey(context.WithoutCancel(h.ctx), h.store.DB(), key); err != nil {
		slog.Error("note that a device keeps its key; it is sent again", "error", err)
		return
	}
	h.keysKept.Store(keyHash(key), true)
}

// forgetKept forgets that the device with key keeps it, so it is given again.
func (h *Hub) forgetKept(ctx context.Context, key []byte) {
	if _, err := h.store.DB().ExecContext(context.WithoutCancel(ctx), `DELETE FROM hub_phone_keys_given WHERE key_hash = ?`, keyHash(key)); err != nil {
		slog.Error("forget that a device keeps its key", "error", err)
		return
	}
	h.keysForgotten.Add(1)
	h.keysKept.Delete(keyHash(key))
	h.keysLost.Delete(keyHash(key))
}

// keptProof is the AwayKeptHeader of the device with key.
func keptProof(key []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("den-watcher device key kept"))
	return mac.Sum(nil)
}

// DeviceKey reports whether key, in hex, is the key of the device with the
// pairing code. It is checked before a push is read, so a stranger cannot
// have the hub read a large body.
func (h *Hub) DeviceKey(code, key string) bool {
	got, err := hex.DecodeString(key)
	want := deviceKey(h.phoneSecret, pairing.Normalize(code))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// ReceiveDevice stores the minutes a PC or laptop away from home pushed to
// the away port with its pairing code and key, as the hub stores the ones it
// fetches, and returns the device's time of the newest minute the hub has.
// received is when the push arrived, before its body was read, which its
// clock is measured against, so a slow upload does not count as the clocks
// being further apart.
func (h *Hub) ReceiveDevice(ctx context.Context, code, key string, push MinutesAnswer, received time.Time) (DevicePushAnswer, error) {
	if !h.DeviceKey(code, key) {
		return DevicePushAnswer{}, ErrUnknownDevice
	}
	values := 0
	for _, minute := range push.Minutes {
		values += len(minute.Values)
	}
	if len(push.Minutes) > MinutesPerAnswer || values > ValuesPerAnswer && len(push.Minutes) > 1 || len(push.WiFi) > history.ScansPerAnswer {
		return DevicePushAnswer{}, ErrDevicePushTooLarge
	}
	h.mu.Lock()
	remote := h.deviceWith(pairing.Normalize(code))
	h.mu.Unlock()
	if remote == nil {
		return DevicePushAnswer{}, ErrUnknownDevice
	}
	after, err := remote.pushed.receive(ctx, push, received)
	return DevicePushAnswer{After: after}, err
}

// deviceWith returns the PC or laptop with the pairing code whose minutes the
// hub fetches, or nil. The caller holds mu.
func (h *Hub) deviceWith(code string) *Remote {
	if code == "" {
		return nil
	}
	var found *Remote
	for _, r := range h.remotes {
		if r.pushed != nil && r.Kind() == KindPC && subtle.ConstantTimeCompare([]byte(r.Agent.pairingCode()), []byte(code)) == 1 {
			found = r
		}
	}
	return found
}

// devicePush lets the minutes of a device be fetched at home and pushed from
// away, one at a time, as each goes on from where the one before stopped.
type devicePush struct {
	mu      sync.Mutex
	minutes *fetcher
	// gone is set once the device was removed, so a push that found it
	// before stores nothing after its data was deleted.
	gone bool
}

// fetch is the Fetch of the device's recorder.
func (d *devicePush) fetch(ctx context.Context, minute time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.minutes.fetch(ctx, minute)
}

// receive stores the minutes of a push, received at now.
func (d *devicePush) receive(ctx context.Context, push MinutesAnswer, now time.Time) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.gone {
		return 0, ErrUnknownDevice
	}
	return d.minutes.receive(ctx, push, now)
}

// remove notes that the device was removed.
func (d *devicePush) remove() {
	d.mu.Lock()
	d.gone = true
	d.mu.Unlock()
}
