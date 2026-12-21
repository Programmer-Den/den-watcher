package hub

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"

	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

// KeyHeader carries the phone's key in hex on a push to the away port,
// which, unlike the pairing code, only the hub and the phone's app know.
const KeyHeader = "Den-Watcher-Phone-Key"

// Away is where phones and devices reach the hub from outside the local
// network: the away port, served over HTTPS with the hub's own certificate.
type Away struct {
	// Address is the host and port the phones connect to, such as
	// home.example.org:9444.
	Address string
	// Pin is the SHA-256 of the certificate's public key (its
	// SubjectPublicKeyInfo) in standard Base64: the app trusts only a
	// certificate with this key, so neither a certificate authority nor
	// another server at the address can stand in for the hub.
	Pin string
}

// SetAway tells the phones, with each answer to a push, and the devices, with
// each request (see AwayHeader), where they reach the hub from outside the
// local network; the zero Away tells them nothing.
func (h *Hub) SetAway(away Away) {
	h.away.Store(&away)
}

// tellAway adds where the phone reaches the hub from outside to answer,
// proven with the phone's key, so the app takes it only from its own hub.
// Without an away port, it proves that there is none, so the app forgets
// one only when its own hub tells it so.
func (h *Hub) tellAway(answer *PushAnswer, key []byte) {
	var away Away
	if told := h.away.Load(); told != nil {
		away = *told
	}
	answer.Away, answer.AwayPin, answer.AwayProof = away.Address, away.Pin, awayProof(key, away)
}

// awayProof proves away with the phone's key: the HMAC-SHA256 of
// "den-watcher away <address> <pin>", in hex.
func awayProof(key []byte, away Away) string {
	mac := hmac.New(sha256.New, key)
	mac.Write(fmt.Appendf(nil, "den-watcher away %s %s", away.Address, away.Pin))
	return hex.EncodeToString(mac.Sum(nil))
}

// AwayKey reports whether key, in hex, is the key of the phone with the
// pairing code, which a push to the away port must carry besides the code:
// the app was given it at home, so the pairing code alone, which the app
// shows, is not enough from the internet. It is checked before the push is
// read, so a stranger cannot have the hub read a large body.
func (h *Hub) AwayKey(code, key string) bool {
	got, err := hex.DecodeString(key)
	want := phoneKey(h.phoneSecret, pairing.Normalize(code))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// ReceiveAway is Receive for a push that came to the away port: one without
// the phone's key, or with another (see AwayKey), is ErrUnknownPhone. A
// phone's key is never given there.
func (h *Hub) ReceiveAway(ctx context.Context, code, key string, push Push) (PushAnswer, error) {
	if !h.AwayKey(code, key) {
		return PushAnswer{}, ErrUnknownPhone
	}
	push.NeedKey = false
	// The key itself came with it, over the away port's TLS.
	return h.receive(ctx, code, push, func(*Remote, []byte) error { return nil })
}

// AwayStatusPath is where a phone or a PC away from home asks how the hub's
// devices are, as the remote status page tells: with its pairing code in
// pairing.CodeHeader and its key in KeyHeader, or a PC's in DeviceKeyHeader.
const AwayStatusPath = "/api/away/status"

// AwayStatus is the body of GET AwayStatusPath.
type AwayStatus struct {
	Devices []AwayDevice `json:"devices"`
}

// AwayDevice is one device as GET AwayStatusPath tells it: what the remote
// status page shows, its name, whether it answers (online, offline for a
// server that does not, off for a PC or phone that does not) and how many
// alerts it has.
type AwayDevice struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Alerts int    `json:"alerts"`
}

// AwayMember reports whether the pairing code with the phone's key, or with
// the device's, is of a phone or PC the hub still has, which may ask
// AwayStatusPath: a key alone is no proof, as a removed one's key still
// matches its code.
func (h *Hub) AwayMember(code, phoneKey, deviceKey string) bool {
	switch {
	case phoneKey != "" && h.AwayKey(code, phoneKey):
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.phoneWith(pairing.Normalize(code)) != nil
	case deviceKey != "" && h.DeviceKey(code, deviceKey):
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.deviceWith(pairing.Normalize(code)) != nil
	}
	return false
}
