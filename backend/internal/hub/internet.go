package hub

import "strings"

// SetInternetTargets sets the targets of the internet check, host:port each,
// that every device the hub asks is told from then on; none tells none.
func (h *Hub) SetInternetTargets(targets []string) {
	joined := strings.Join(targets, ",")
	h.internetTargets.Store(&joined)
}

// InternetTargets returns the targets of the internet check every device is
// told, comma-separated, or empty for none.
func (h *Hub) InternetTargets() string {
	if targets := h.internetTargets.Load(); targets != nil {
		return *targets
	}
	return ""
}
