package hub

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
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

// proofSlack is how much older than the newest proof taken of a phone
// another may be, as the phone's clock may be set back a little: a push
// read off the network can be sent again only within it, and only once.
const proofSlack = 10 * 60 * 1000

// takeProof reports whether proof is that of body with key, at most
// proofSlack older than the newest proof taken of the phone and not taken
// before, and keeps it as taken.
func (p *phone) takeProof(key []byte, proof string, body []byte) bool {
	text, mac, ok := strings.Cut(proof, " ")
	millis, err := strconv.ParseInt(text, 10, 64)
	given, hexErr := hex.DecodeString(mac)
	if !ok || err != nil || hexErr != nil || !hmac.Equal(given, pushProof(key, millis, body)) {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, taken := p.proofs[string(given)]; taken || millis < p.provenAt-proofSlack {
		return false
	}
	p.provenAt = max(p.provenAt, millis)
	if p.proofs == nil {
		p.proofs = map[string]int64{}
	}
	for old, at := range p.proofs {
		if at < p.provenAt-proofSlack {
			delete(p.proofs, old)
		}
	}
	p.proofs[string(given)] = millis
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
