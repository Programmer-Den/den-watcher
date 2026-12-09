package server

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
)

// Pairing tells whether a hub may collect from this machine; see the pairing
// package.
type Pairing interface {
	Check(ctx context.Context, hub, code, proof, method, target string) (pairing.Answer, bool)
	Code() string
}

// codeShown is the key of the request context value that tells pairedOnly
// let a hub in that showed the pairing code with this request, by a proof
// or the code itself, not just its id; see ownCode.
type codeShown struct{}

// wrongCodeDelay is how long a hub that sent a wrong code is answered late,
// so codes cannot be tried quickly over the network; a variable for the
// tests.
var wrongCodeDelay = time.Second

// pairedOnly refuses a request from a hub, one that sends a hub id, until the
// hub is paired: it sent this machine's pairing code once, or was paired
// without it while this machine was updated (see pairing.Open). A request
// without a hub id is not from a hub. With page, as on a machine with a
// website whose page reads the same usage, it passes. Without, as on a
// device without a website, only one from this machine passes, such as a
// check of the install, so leaving out the hub id does not get around the
// code. Without p, as when the database could not be opened, every request
// passes, as before pairing.
func pairedOnly(p Pairing, page bool, next http.HandlerFunc) http.HandlerFunc {
	if p == nil {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		id := hubAsking(r)
		if id == "" && (page || fromThisMachine(r)) {
			next(w, r)
			return
		}
		// A request without a hub id is never paired, not even with the
		// code, so it cannot pair every such request after it.
		answer, shown := pairing.Needed, false
		if id != "" {
			answer, shown = p.Check(r.Context(), id, pairing.Header(r.Header, pairing.CodeHeader), r.Header.Get(pairing.ProofHeader), r.Method, r.URL.RequestURI())
		}
		switch answer {
		case pairing.Paired:
			if shown {
				r = r.WithContext(context.WithValue(r.Context(), codeShown{}, true))
				if r.Header.Get(pairing.ProofHeader) != "" {
					w.Header().Set(pairing.ProvenHeader, "1")
				}
			}
			next(w, r)
		case pairing.Stale:
			// The hub makes the proof again with this machine's time, the
			// Date of this answer.
			pairing.SetHeader(w.Header(), pairing.ProblemHeader, "stale")
			http.Error(w, "the pairing proof is too far off this device's clock, or was sent before; the hub sends a new one", http.StatusForbidden)
		case pairing.Wrong:
			select {
			case <-time.After(wrongCodeDelay):
			case <-r.Context().Done():
				return
			}
			pairing.SetHeader(w.Header(), pairing.ProblemHeader, "wrong")
			http.Error(w, "the pairing code is wrong; give the code this device shows in the hub's Devices dialog", http.StatusForbidden)
		default:
			pairing.SetHeader(w.Header(), pairing.ProblemHeader, "needed")
			http.Error(w, "this device asks for its pairing code; give the code it shows in the hub's Devices dialog", http.StatusForbidden)
		}
	}
}

// pairingResponse is the body of GET /api/pairing.
type pairingResponse struct {
	// Code is this machine's pairing code, such as 7KQM-X2RP.
	Code string `json:"code"`
}

// pairingHandler serves GET /api/pairing: this machine's pairing code. With
// localOnly, as on a device without a website, it answers only programs on
// this machine, such as the tray icon and den-watcher pairing-code.
func pairingHandler(p Pairing, localOnly bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if localOnly {
			if !fromThisMachine(r) {
				http.Error(w, "only answered on this machine", http.StatusForbidden)
				return
			}
		}
		writeJSON(w, http.StatusOK, pairingResponse{Code: p.Code()})
	}
}

// fromThisMachine tells whether r comes from this machine: from a loopback
// address, or from the address it was sent to, as when LISTEN_ADDR is one
// address such as 192.168.1.5:9393.
func fromThisMachine(r *http.Request) bool {
	sender, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	if sender.Addr().IsLoopback() {
		return true
	}
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false
	}
	to, err := netip.ParseAddrPort(local.String())
	return err == nil && to.Addr().Unmap() == sender.Addr().Unmap()
}
