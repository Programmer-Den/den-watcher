package program

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/awayport"
	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/server"
)

// awaySettings reads AWAY_ADDR, the address of the away port, empty when it
// is off, and where the phones reach it from the internet: AWAY_PUBLIC_HOST
// with AWAY_PUBLIC_PORT, or the port of AWAY_ADDR.
func awaySettings() (addr, public string, err error) {
	addr = strings.TrimSpace(os.Getenv("AWAY_ADDR"))
	host := strings.TrimSpace(os.Getenv("AWAY_PUBLIC_HOST"))
	if addr == "" {
		return "", "", nil
	}
	_, port, err := net.SplitHostPort(addr)
	n, convErr := strconv.Atoi(port)
	if err != nil || convErr != nil || n < 1 || n > 65535 {
		return "", "", fmt.Errorf("AWAY_ADDR is %q; set it to an address and port such as :9444, or leave it empty for no away port", addr)
	}
	if publicPort := strings.TrimSpace(os.Getenv("AWAY_PUBLIC_PORT")); publicPort != "" {
		if n, err = strconv.Atoi(publicPort); err != nil || n < 1 || n > 65535 {
			return "", "", fmt.Errorf("AWAY_PUBLIC_PORT is %q; set it to a port from 1 to 65535", publicPort)
		}
	}
	// As a number, so "+443" or "0443" reach the phones as 443.
	port = strconv.Itoa(n)
	if !validHost(host) {
		return "", "", fmt.Errorf("AWAY_PUBLIC_HOST is %q; set it to the name or public IP address the phones reach the hub at from the internet, such as home.example.org, without http:// or a port; not an address of the local network", host)
	}
	return addr, net.JoinHostPort(host, port), nil
}

// validHost reports whether host is a public IP address or a DNS name.
func validHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		// One of the local network, or none, the phones cannot reach from the internet.
		return addr.IsGlobalUnicast() && !addr.IsPrivate()
	}
	if strings.EqualFold(host, "localhost") {
		return false
	}
	// Digits and dots alone, such as 192.168.1, are no IP address and no
	// name either.
	if strings.Trim(host, "0123456789.") == "" {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

// openAwayPort sets up the away port at addr for h, which tells the phones
// public as its address, the phones and PCs it has how devices are, and the
// phones the alerts outside the quiet hours, and returns its server and
// listener.
func openAwayPort(ctx context.Context, db *sql.DB, h server.Hub, devices server.Devices, quiet server.QuietHours, addr, public string) (*http.Server, net.Listener, error) {
	away, ok := h.(interface {
		server.AwayHub
		SetAway(hub.Away)
	})
	if !ok {
		return nil, nil, fmt.Errorf("the hub takes no pushes from away")
	}
	cert, err := awayport.OpenCertificate(ctx, db, time.Now())
	if err != nil {
		return nil, nil, err
	}
	listener, err := awayport.Listen(addr, cert)
	if err != nil {
		return nil, nil, err
	}
	away.SetAway(hub.Away{Address: public, Pin: cert.Pin})
	slog.Info("phones and data-only devices send their usage from away to the away port", "address", public, "pin", cert.Pin)
	return awayport.NewServer(server.NewAway(away, func() []hub.AwayDevice { return awayDevices(devices.List()) }, server.PhoneAlerts(devices, quiet))), listener, nil
}

// awayDevices is what the away port tells a phone or PC away from home of
// devices: what the remote status page shows.
func awayDevices(devices []server.Device) []hub.AwayDevice {
	shown := statusDevices(devices)
	away := make([]hub.AwayDevice, len(shown))
	for i, d := range shown {
		away[i] = hub.AwayDevice{Name: d.Name, State: string(d.State), Alerts: d.Alerts}
	}
	return away
}

// The hub takes pushes from away; checked here, as openAwayPort can tell
// only when the program runs.
var _ interface {
	server.AwayHub
	SetAway(hub.Away)
} = (*hub.Hub)(nil)
