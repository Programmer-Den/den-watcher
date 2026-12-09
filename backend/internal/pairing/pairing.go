// Package pairing keeps the code a hub is given when this machine is added on
// it. A hub sends its id with every request (see hub.HubIDHeader) and proves
// with ProofHeader that it has the code, without sending the code itself,
// which anyone on the network could read and use from then on. A hub of a
// version before proofs sends the code itself, and only until this machine
// knows its id, which it then sends alone; a hub that proved once is never
// let in without a proof again. The code is made at random once and stays
// the same after that. A machine that had a database before it kept a code,
// as one updated from a version without pairing, knows the hubs that ask in
// the first minutes after its start, so the hubs that already collect from it
// go on without a code.
package pairing

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// CodeHeader is sent by a hub with every request, with the code given
	// when the device was added, if any.
	CodeHeader = "Den-Watcher-Pairing-Code"
	// ProblemHeader is sent with the answer 403 to a hub that is not paired:
	// "needed" when it sent no code or proof, "wrong" when it sent another
	// code or a proof of another one, and "stale" for a proof of the right
	// code made more than ProofWindow off this machine's clock or sent
	// before, which the hub makes again with this machine's time (the Date
	// of the answer). Each goes also under its old name; see SetHeader.
	ProblemHeader = "Den-Watcher-Pairing"
	// ProofHeader is sent by a hub with every request in place of the code:
	// "<Unix seconds> <random nonce in hex> <HMAC-SHA256 in hex>", made with
	// Prove.
	ProofHeader = "Den-Watcher-Pairing-Proof"
	// ProvenHeader is sent, as "1", with an answer to a request whose proof
	// the device checked and took, so the hub knows it need never send the
	// code itself: a device of a version before proofs answers without
	// checking it.
	ProvenHeader = "Den-Watcher-Pairing-Proven"
)

// ProofWindow is how far the time of a proof may be from this machine's
// clock. A proof is taken once, so one read off the network cannot be sent
// again.
const ProofWindow = 5 * time.Minute

// maxSeenProofs is how many proofs taken within ProofWindow are kept to
// refuse them again: a hub asks about twice every 5 seconds.
const maxSeenProofs = 4096

// alphabet are the characters of a code: digits and capital letters, without
// 0, 1, I and O, which are easily mistaken for each other. 32 characters to
// the power of codeLength are about 10^12 codes.
const (
	alphabet   = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	codeLength = 8
)

// OpenFor is how long after its start a machine that had a database before it
// kept a code knows every hub that asks. A hub asks every 5 seconds, so each
// one that collects from it while it is updated is known by then.
const OpenFor = 10 * time.Minute

// maxOpenHubs is how many hubs are paired without a code for OpenFor at
// most. A household has a hub or two; one that sends a new id with each
// request cannot fill the table with ids that are paired for good.
const maxOpenHubs = 16

const schema = `
CREATE TABLE IF NOT EXISTS pairing_proven (
	hub TEXT NOT NULL PRIMARY KEY -- a hub that proved the code, never let in without a proof again
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS pairing_code (
	id   INTEGER PRIMARY KEY CHECK (id = 1), -- there is only one code
	code TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS pairing_hubs (
	hub    TEXT    NOT NULL PRIMARY KEY, -- the id the hub sends
	paired INTEGER NOT NULL              -- Unix time in seconds
) WITHOUT ROWID;
`

// Answer tells whether a hub may collect from this machine.
type Answer int

const (
	// Paired is a hub this machine knows, or one that sent the right code.
	Paired Answer = iota
	// Needed is a hub this machine does not know that sent no code.
	Needed
	// Wrong is a hub this machine does not know that sent another code, or
	// any hub with a proof of another code.
	Wrong
	// Stale is a proof of the right code that is too far off this machine's
	// clock, or was sent before.
	Stale
)

// Pairing is the code of this machine and the hubs that gave it.
type Pairing struct {
	db   *sql.DB
	code string
	// openUntil is when the hubs that ask stop being known without a code;
	// zero for a machine that kept a code before.
	openUntil time.Time
	// clock tells the time; nil for time.Now, replaced in tests.
	clock func() time.Time

	mu     sync.Mutex
	paired map[string]bool
	// proven are the hubs that proved the code (see ProofHeader).
	proven map[string]bool
	// seen are the nonces of the proofs taken, until they are too old to be taken again.
	seen map[string]time.Time
	// openPaired counts the hubs paired without a code for OpenFor.
	openPaired int
}

// Open returns the code kept in db, and makes one the first time, creating
// its tables when needed. existed tells that db was there before this start:
// without a code yet, it is from a version without pairing, so the hubs in
// known, and every hub that asks for OpenFor, are paired without one.
func Open(ctx context.Context, db *sql.DB, existed bool, known []string) (*Pairing, error) {
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, err
	}
	p := &Pairing{db: db, paired: map[string]bool{}, proven: map[string]bool{}, seen: map[string]time.Time{}}
	err := db.QueryRowContext(ctx, `SELECT code FROM pairing_code WHERE id = 1`).Scan(&p.code)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		p.code = newCode()
		if _, err := db.ExecContext(ctx, `INSERT INTO pairing_code (id, code) VALUES (1, ?)`, p.code); err != nil {
			return nil, err
		}
		if existed {
			p.openUntil = time.Now().Add(OpenFor)
			for _, hub := range known {
				p.store(ctx, hub)
			}
		}
	case err != nil:
		return nil, err
	}
	// Versions up to 3.0.0w could pair the empty id of a request without a
	// hub id, which let every such request pass from then on.
	if _, err := db.ExecContext(ctx, `DELETE FROM pairing_hubs WHERE hub = ''`); err != nil {
		return nil, err
	}
	for query, into := range map[string]map[string]bool{`SELECT hub FROM pairing_hubs`: p.paired, `SELECT hub FROM pairing_proven`: p.proven} {
		if err := readHubs(ctx, db, query, into); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// readHubs adds the hubs query returns to into.
func readHubs(ctx context.Context, db *sql.DB, query string, into map[string]bool) error {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var hub string
		if err := rows.Scan(&hub); err != nil {
			return err
		}
		into[hub] = true
	}
	return rows.Err()
}

// newCode returns a code made at random.
func newCode() string {
	// rand.Read never fails; it ends the program should the system have no
	// randomness to give.
	var random [codeLength]byte
	_, _ = rand.Read(random[:])
	code := make([]byte, codeLength)
	for i, b := range random {
		// 256 is a multiple of 32, so every character is as likely.
		code[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(code)
}

// Code returns the code as it is shown: two groups of four characters, such
// as 7KQM-X2RP.
func (p *Pairing) Code() string {
	return p.code[:codeLength/2] + "-" + p.code[codeLength/2:]
}

// Valid reports whether code is a code as Code shows it, such as 7KQM-X2RP.
func Valid(code string) bool {
	if len(code) != codeLength+1 || code[codeLength/2] != '-' {
		return false
	}
	return strings.Trim(code[:codeLength/2]+code[codeLength/2+1:], alphabet) == ""
}

// Normalize returns code as it is compared: in capitals, without the spaces
// and dashes it may be written with.
func Normalize(code string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' {
			return -1
		}
		return r
	}, strings.ToUpper(strings.TrimSpace(code)))
}

// Allow tells whether the hub with this id may collect from this machine,
// with the code it sent, empty when it sent none. A hub that sent the right
// code, or asks while the hubs are known without one, is paired from then
// on; the latter only maxOpenHubs at most. An empty id is no hub and is
// never paired, so leaving out the id does not get around the code. The code
// is compared in full, so how long that takes does not tell how much of it
// was right.
func (p *Pairing) Allow(ctx context.Context, hub, code string) Answer {
	if hub == "" {
		return Needed
	}
	code = Normalize(code)
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.paired[hub]:
		return Paired
	case subtle.ConstantTimeCompare([]byte(code), []byte(p.code)) == 1:
		slog.Info("a hub gave the pairing code and collects from this device from now on")
	case p.now().Before(p.openUntil) && p.openPaired < maxOpenHubs:
		p.openPaired++
		slog.Info("a hub that asked right after the update collects from this device without the pairing code")
	case code == "":
		return Needed
	default:
		return Wrong
	}
	p.paired[hub] = true
	p.store(context.WithoutCancel(ctx), hub)
	return Paired
}

// Prove returns what a hub with the id hub sends as ProofHeader with a request
// of method for target (its path and query) at the time at, the device's,
// to the device with code: the HMAC-SHA256 with the code of all of them, so
// it proves the code without telling it, and holds only for that request.
func Prove(code, hub, method, target string, at time.Time) string {
	unix := at.Unix()
	// So two requests for the same target within a second differ.
	var random [8]byte
	_, _ = rand.Read(random[:])
	nonce := hex.EncodeToString(random[:])
	return strconv.FormatInt(unix, 10) + " " + nonce + " " + hex.EncodeToString(proofMAC(Normalize(code), hub, method, target, unix, nonce))
}

func proofMAC(code, hub, method, target string, unix int64, nonce string) []byte {
	mac := hmac.New(sha256.New, []byte(code))
	_, _ = fmt.Fprintf(mac, "den-watcher hub %s %d %s %s %s", hub, unix, nonce, method, target)
	return mac.Sum(nil)
}

// Check tells whether the hub with this id may collect with a request of
// method for target, with the proof it sent (see ProofHeader) or else the
// code, either empty when it sent none, and whether it showed the code with
// this request, by a proof or the code itself. A right proof pairs the hub,
// and from then on it needs one with every request; without a proof, Allow
// decides, as for a hub of a version before proofs.
func (p *Pairing) Check(ctx context.Context, hub, code, proof, method, target string) (Answer, bool) {
	if hub == "" {
		return Needed, false
	}
	if proof == "" {
		p.mu.Lock()
		proven := p.proven[hub]
		p.mu.Unlock()
		if proven {
			// It proves the code, so this request is not from it.
			return Needed, false
		}
		answer := p.Allow(ctx, hub, code)
		return answer, answer == Paired && code != "" && subtle.ConstantTimeCompare([]byte(Normalize(code)), []byte(p.code)) == 1
	}
	parts := strings.Fields(proof)
	if len(parts) != 3 {
		return Wrong, false
	}
	unix, err := strconv.ParseInt(parts[0], 10, 64)
	given, hexErr := hex.DecodeString(parts[2])
	if err != nil || hexErr != nil || !hmac.Equal(given, proofMAC(p.code, hub, method, target, unix, parts[1])) {
		return Wrong, false
	}
	now := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if diff := now.Sub(time.Unix(unix, 0)); diff > ProofWindow || diff < -ProofWindow {
		return Stale, false
	}
	// By the nonce, which the MAC covers as sent: the whole header could be
	// sent again as another text, in upper case or with more spaces.
	if _, taken := p.seen[parts[1]]; taken || !p.keepSeen(parts[1], now) {
		return Stale, false
	}
	if !p.proven[hub] {
		p.proven[hub] = true
		if _, err := p.db.ExecContext(context.WithoutCancel(ctx), `INSERT OR IGNORE INTO pairing_proven (hub) VALUES (?)`, hub); err != nil {
			slog.Error("store that a hub proves the pairing code", "error", err)
		}
	}
	if !p.paired[hub] {
		slog.Info("a hub proved the pairing code and collects from this device from now on")
		p.paired[hub] = true
		p.store(context.WithoutCancel(ctx), hub)
	}
	return Paired, true
}

// keepSeen keeps the nonce of a proof as taken at now, forgetting the ones
// too old to be taken again, and reports false, keeping nothing, when
// maxSeenProofs newer ones are kept. The caller holds mu.
func (p *Pairing) keepSeen(nonce string, now time.Time) bool {
	if len(p.seen) >= maxSeenProofs {
		for old, taken := range p.seen {
			if now.Sub(taken) > 2*ProofWindow {
				delete(p.seen, old)
			}
		}
		if len(p.seen) >= maxSeenProofs {
			return false
		}
	}
	p.seen[nonce] = now
	return true
}

// store keeps that the hub is paired. A hub that cannot be stored is still
// paired until the program stops.
func (p *Pairing) store(ctx context.Context, hub string) {
	_, err := p.db.ExecContext(ctx, `INSERT OR IGNORE INTO pairing_hubs (hub, paired) VALUES (?, ?)`, hub, time.Now().Unix())
	if err != nil {
		slog.Error("store that a hub is paired", "error", err)
	}
}

func (p *Pairing) now() time.Time {
	if p.clock == nil {
		return time.Now()
	}
	return p.clock()
}
