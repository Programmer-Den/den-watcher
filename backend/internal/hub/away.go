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

// Away is where phones reach the hub from outside the local network: the
// away port, served over HTTPS with the hub's own certificate.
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

// SetAway tells the phones, with each answer to a push, where they reach the
// hub from outside the local network; the zero Away tells them nothing.
func (h *Hub) SetAway(away Away) {
	h.away.Store(&away)
}

// tellAway adds where the phone reaches the hub from outside to answer,
// proven with the phone's key, so the app takes it only from its own hub.
func (h *Hub) tellAway(answer *PushAnswer, key []byte) {
	away := h.away.Load()
	if away == nil || away.Address == "" {
		return
	}
	answer.Away, answer.AwayPin, answer.AwayProof = away.Address, away.Pin, awayProof(key, *away)
}

// awayProof proves away with the phone's key: the HMAC-SHA256 of
// "den-watcher away <address> <pin>", in hex.
func awayProof(key []byte, away Away) string {
	mac := hmac.New(sha256.New, key)
	mac.Write(fmt.Appendf(nil, "den-watcher away %s %s", away.Address, away.Pin))
	return hex.EncodeToString(mac.Sum(nil))
}

// ReceiveAway is Receive for a push that came to the away port: it must also
// carry the phone's key in hex, which the app was given at home; one
// without it, or with another, is ErrUnknownPhone, so the pairing code
// alone, which the app shows, is not enough from the internet. A phone's
// key is never given here.
func (h *Hub) ReceiveAway(ctx context.Context, code, key string, push Push) (PushAnswer, error) {
	got, err := hex.DecodeString(key)
	want := phoneKey(h.phoneSecret, pairing.Normalize(code))
	if err != nil || subtle.ConstantTimeCompare(got, want) != 1 {
		return PushAnswer{}, ErrUnknownPhone
	}
	push.NeedKey = false
	return h.Receive(ctx, code, push)
}
