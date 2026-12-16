package program

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/password"
	"github.com/Programmer-Den/den-watcher/backend/internal/server"
	"github.com/Programmer-Den/den-watcher/backend/internal/statuspage"
)

// statusPageSettings reads STATUS_ADDR, the address of the remote status
// page, empty when it is off, and the port it is reachable on: from
// STATUS_PUBLIC_PORT, or the port of STATUS_ADDR.
func statusPageSettings() (addr, port string, err error) {
	addr = strings.TrimSpace(os.Getenv("STATUS_ADDR"))
	if addr == "" {
		return "", "", nil
	}
	_, port, err = net.SplitHostPort(addr)
	if n, convErr := strconv.Atoi(port); err != nil || convErr != nil || n < 1 || n > 65535 {
		return "", "", fmt.Errorf("STATUS_ADDR is %q; set it to an address and port such as :9443, or leave it empty for no status page", addr)
	}
	if public := strings.TrimSpace(os.Getenv("STATUS_PUBLIC_PORT")); public != "" {
		if n, err := strconv.Atoi(public); err != nil || n < 1 || n > 65535 {
			return "", "", fmt.Errorf("STATUS_PUBLIC_PORT is %q; set it to a port from 1 to 65535", public)
		}
		port = public
	}
	return addr, port, nil
}

// statusProxies reads STATUS_TRUSTED_PROXIES: the addresses or networks,
// comma-separated, of proxies in front of the status page, such as an HTTPS
// gateway, whose X-Forwarded-For names the client.
func statusProxies() ([]netip.Prefix, error) {
	var proxies []netip.Prefix
	for _, entry := range listSetting("STATUS_TRUSTED_PROXIES") {
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			addr, addrErr := netip.ParseAddr(entry)
			if addrErr != nil {
				return nil, fmt.Errorf("STATUS_TRUSTED_PROXIES has %q; give IP addresses or networks such as 172.16.0.0/12, separated by commas", entry)
			}
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		proxies = append(proxies, prefix.Masked())
	}
	return proxies, nil
}

// openStatusPage returns the remote status page for devices, with its
// password and self-signed certificate kept in store, trusting proxies to
// name the client.
func openStatusPage(ctx context.Context, store *history.Store, devices server.Devices, proxies []netip.Prefix) (*statuspage.Page, *statuspage.Certificates, error) {
	statusPassword, err := password.OpenTable(ctx, store.DB(), password.StatusTable)
	if err != nil {
		return nil, nil, err
	}
	certs, err := statuspage.OpenCertificates(ctx, store.DB())
	if err != nil {
		return nil, nil, err
	}
	slog.Info("the status page's certificate; check that a browser shows the same before trusting it", "sha256", certs.Fingerprint())
	return statuspage.New(func(ctx context.Context) []statuspage.Device {
		listed := devices.List()
		shown := statusDevices(listed)
		for i, d := range listed {
			shown[i].LastSent = lastSent(ctx, d)
		}
		return shown
	}, statusPassword, proxies...), certs, nil
}

// lastSent is when the hub last had a device's usage: its newest reading or
// minute, from memory or the database, also one sent to the away port; zero
// for the hub itself, which sends nothing, and when it has none.
func lastSent(ctx context.Context, d server.Device) time.Time {
	if d.ID == hub.LocalID || d.History == nil {
		return time.Time{}
	}
	newest, ok, err := d.History.Newest(ctx)
	if err != nil {
		slog.Warn("read when the hub last had a device's usage", "device", d.ID, "error", err)
		return time.Time{}
	}
	if !ok {
		return time.Time{}
	}
	return newest
}

// statusDevices is what the remote status page shows of devices: each one's
// name, whether it answers and how many alerts it has. A PC or phone that
// does not answer is switched off rather than offline, and a device waiting
// for its pairing code answers all the same.
func statusDevices(devices []server.Device) []statuspage.Device {
	shown := make([]statuspage.Device, 0, len(devices))
	for _, d := range devices {
		state := statuspage.Online
		if d.Unreachable && d.Pairing == "" {
			state = statuspage.Offline
			if d.Kind == hub.KindPC || d.Kind == hub.KindPhone {
				state = statuspage.Off
			}
		}
		shown = append(shown, statuspage.Device{Name: d.Name, State: state, Alerts: len(d.Alerts)})
	}
	return shown
}

// remoteStatus is the status page as the website sets its password and
// tells where it is.
type remoteStatus struct {
	*statuspage.Page
	certs *statuspage.Certificates
	port  string
}

func (s remoteStatus) Port() string        { return s.port }
func (s remoteStatus) Fingerprint() string { return s.certs.Fingerprint() }
