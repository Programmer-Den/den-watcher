package program

import (
	"context"
	"net/netip"
	"reflect"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/alerts"
	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/server"
	"github.com/Programmer-Den/den-watcher/backend/internal/statuspage"
)

func TestStatusPageSettings(t *testing.T) {
	tests := []struct {
		addr, public       string
		wantAddr, wantPort string
	}{
		{"", "", "", ""},
		{"", "8443", "", ""},
		{":9443", "", ":9443", "9443"},
		{" 0.0.0.0:9443 ", "8443", "0.0.0.0:9443", "8443"},
	}
	for _, tt := range tests {
		t.Setenv("STATUS_ADDR", tt.addr)
		t.Setenv("STATUS_PUBLIC_PORT", tt.public)
		addr, port, err := statusPageSettings()
		if err != nil || addr != tt.wantAddr || port != tt.wantPort {
			t.Errorf("STATUS_ADDR=%q STATUS_PUBLIC_PORT=%q: %q, %q, %v; want %q, %q", tt.addr, tt.public, addr, port, err, tt.wantAddr, tt.wantPort)
		}
	}
}

func TestStatusPageSettingsRefuseInvalidValues(t *testing.T) {
	for _, tt := range []struct{ addr, public string }{
		{"9443", ""},
		{":0", ""},
		{":https", ""},
		{":9443", "70000"},
	} {
		t.Setenv("STATUS_ADDR", tt.addr)
		t.Setenv("STATUS_PUBLIC_PORT", tt.public)
		if _, _, err := statusPageSettings(); err == nil {
			t.Errorf("STATUS_ADDR=%q STATUS_PUBLIC_PORT=%q: no error", tt.addr, tt.public)
		}
	}
}

func TestStatusProxies(t *testing.T) {
	t.Setenv("STATUS_TRUSTED_PROXIES", " 172.16.0.0/12, 127.0.0.1,::1 ")
	got, err := statusProxies()
	want := []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("statusProxies() = %v, %v; want %v", got, err, want)
	}
	t.Setenv("STATUS_TRUSTED_PROXIES", "gateway")
	if _, err := statusProxies(); err == nil {
		t.Error("STATUS_TRUSTED_PROXIES=gateway: no error")
	}
}

func TestStatusDevicesShowOnlyStateAndAlertCount(t *testing.T) {
	since := time.Now()
	devices := []server.Device{
		{ID: hub.LocalID, Name: "Pi", Alerts: []alerts.Alert{{}, {}}},
		{ID: "nas", Name: "NAS", Address: "192.168.1.10:9393", Kind: hub.KindServer, Unreachable: true, UnreachableSince: &since},
		{ID: "pc", Name: "PC", Address: "192.168.1.30:9393", Kind: hub.KindPC, Unreachable: true},
		{ID: "phone", Name: "Phone", Kind: hub.KindPhone, Unreachable: true},
		{ID: "new", Name: "New", Address: "192.168.1.40:9393", Kind: hub.KindServer, Unreachable: true, Pairing: "needed", Alerts: []alerts.Alert{{}}},
	}
	want := []statuspage.Device{
		{Name: "Pi", State: statuspage.Online, Alerts: 2},
		{Name: "NAS", State: statuspage.Offline},
		{Name: "PC", State: statuspage.Off},
		{Name: "Phone", State: statuspage.Off},
		{Name: "New", State: statuspage.Online, Alerts: 1},
	}
	if got := statusDevices(devices); !reflect.DeepEqual(got, want) {
		t.Errorf("statusDevices() = %+v, want %+v", got, want)
	}
}

func TestAwaySettings(t *testing.T) {
	tests := []struct {
		addr, host, port     string
		wantAddr, wantPublic string
	}{
		{"", "", "", "", ""},
		{"", "home.example.org", "", "", ""},
		{":9444", "home.example.org", "", ":9444", "home.example.org:9444"},
		{" :9444 ", " 203.0.113.5 ", "443", ":9444", "203.0.113.5:443"},
		{":9444", "2001:db8::1", "", ":9444", "[2001:db8::1]:9444"},
		{":09444", "home.example.org", "+443", ":09444", "home.example.org:443"},
	}
	for _, tt := range tests {
		t.Setenv("AWAY_ADDR", tt.addr)
		t.Setenv("AWAY_PUBLIC_HOST", tt.host)
		t.Setenv("AWAY_PUBLIC_PORT", tt.port)
		addr, public, err := awaySettings()
		if err != nil || addr != tt.wantAddr || public != tt.wantPublic {
			t.Errorf("AWAY_ADDR=%q AWAY_PUBLIC_HOST=%q AWAY_PUBLIC_PORT=%q: %q, %q, %v; want %q, %q", tt.addr, tt.host, tt.port, addr, public, err, tt.wantAddr, tt.wantPublic)
		}
	}
}

func TestAwaySettingsRefuseInvalidValues(t *testing.T) {
	for _, tt := range []struct{ addr, host, port string }{
		{"9444", "home.example.org", ""},
		{":0", "home.example.org", ""},
		{":9444", "", ""},
		{":9444", "https://home.example.org", ""},
		{":9444", "home.example.org:9444", ""},
		{":9444", "-home.example.org", ""},
		{":9444", "192.168.1", ""},
		{":9444", "192.168.1.20", ""},
		{":9444", "127.0.0.1", ""},
		{":9444", "0.0.0.0", ""},
		{":9444", "fe80::1", ""},
		{":9444", "localhost", ""},
		{":9444", "300.1.1.1", ""},
		{":9444", "home.example.org", "70000"},
	} {
		t.Setenv("AWAY_ADDR", tt.addr)
		t.Setenv("AWAY_PUBLIC_HOST", tt.host)
		t.Setenv("AWAY_PUBLIC_PORT", tt.port)
		if _, _, err := awaySettings(); err == nil {
			t.Errorf("AWAY_ADDR=%q AWAY_PUBLIC_HOST=%q AWAY_PUBLIC_PORT=%q: no error", tt.addr, tt.host, tt.port)
		}
	}
}

// newestOnly is a device's history that only tells its newest minute.
type newestOnly struct {
	server.HistoryReader
	newest time.Time
}

func (n newestOnly) Newest(context.Context) (time.Time, bool, error) {
	return n.newest, !n.newest.IsZero(), nil
}

func TestTheStatusPageTellsWhenTheHubLastHadADevicesUsage(t *testing.T) {
	sent := time.Unix(1_800_000_000, 0)
	for _, tt := range []struct {
		device server.Device
		want   time.Time
	}{
		{server.Device{ID: hub.LocalID, History: newestOnly{newest: sent}}, time.Time{}},
		{server.Device{ID: "phone", History: newestOnly{newest: sent}}, sent},
		{server.Device{ID: "new", History: newestOnly{}}, time.Time{}},
		{server.Device{ID: "none"}, time.Time{}},
	} {
		if got := lastSent(context.Background(), tt.device); !got.Equal(tt.want) {
			t.Errorf("lastSent(%s) = %v, want %v", tt.device.ID, got, tt.want)
		}
	}
}
