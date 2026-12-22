package hub

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

// PushProofHeader is sent by an app that has the phone's key with each push
// at home, besides the pairing code: "<Unix milliseconds> <HMAC-SHA256 in
// hex>", made with the key over the time and the SHA-256 of the body, so it
// holds only for that push (see pushProof).
const PushProofHeader = "Den-Watcher-Phone-Proof"

// pushProof returns the HMAC of a push with body sent at millis, on the
// phone's clock, with the phone's key.
func pushProof(key []byte, millis int64, body []byte) []byte {
	sum := sha256.Sum256(body)
	mac := hmac.New(sha256.New, key)
	_, _ = fmt.Fprintf(mac, "den-watcher push %d %x", millis, sum)
	return mac.Sum(nil)
}

// ErrStaleProof is a push with a right proof made more than
// pairing.ProofWindow off the hub's clock, before the hub started, or taken
// before. The app makes it again with the hub's time (the Date of the
// answer).
var ErrStaleProof = errors.New("the proof of the push is too far off the hub's clock, or was sent before; the app sends a new one")

// startSlack is how much older than the hub's start a proof may be, as the
// app may make it with the Date of an answer, which is in whole seconds.
const startSlack = 2 * time.Second

// proves reports whether proof is that of body with key, whenever it was
// made, and returns its time and HMAC.
func proves(key []byte, proof string, body []byte) (millis int64, mac string, ok bool) {
	text, hexMAC, found := strings.Cut(proof, " ")
	millis, err := strconv.ParseInt(text, 10, 64)
	given, hexErr := hex.DecodeString(hexMAC)
	if !found || err != nil || hexErr != nil || !hmac.Equal(given, pushProof(key, millis, body)) {
		return 0, "", false
	}
	return millis, string(given), true
}

// takeProof keeps the proof made at millis with the HMAC mac as taken, seen
// at now, and reports false for one that is stale (see ErrStaleProof). So a
// push read off the network cannot be sent again: not while the hub runs, as
// the proofs taken are kept, and not after a restart, which forgets them, as
// the ones made before it are refused.
func (p *phone) takeProof(millis int64, mac string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	// By how long the hub runs, not by when it started, as the clock of a
	// Raspberry Pi is set only after the start.
	oldest := min(pairing.ProofWindow, now.Sub(p.started)+startSlack)
	if age := now.Sub(time.UnixMilli(millis)); age > oldest || age < -pairing.ProofWindow {
		return false
	}
	if _, taken := p.proofs[mac]; taken {
		return false
	}
	for old, at := range p.proofs {
		if now.Sub(at) > 2*pairing.ProofWindow {
			delete(p.proofs, old)
		}
	}
	if p.proofs == nil {
		p.proofs = map[string]time.Time{}
	}
	p.proofs[mac] = now
	return true
}

// phoneProven reports whether the phone with key proved its pushes before.
func (h *Hub) phoneProven(ctx context.Context, key []byte) (bool, error) {
	var proven bool
	err := h.store.DB().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM hub_phone_proven WHERE key_hash = ?)`, keyHash(key)).Scan(&proven)
	return proven, err
}

// notePhoneProven keeps that the phone with key proves its pushes.
func (h *Hub) notePhoneProven(ctx context.Context, key []byte) error {
	_, err := h.store.DB().ExecContext(context.WithoutCancel(ctx), `INSERT OR IGNORE INTO hub_phone_proven (key_hash) VALUES (?)`, keyHash(key))
	return err
}
