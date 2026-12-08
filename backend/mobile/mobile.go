// Package mobile runs den-watcher inside an Android app: the hub app builds
// it with gomobile bind into a library and starts the hub in its own process,
// so Android sees one app and does not stop the hub as a stray program. The
// phone app does not use it.
//
// Android has no /etc/resolv.conf, Go does not know its time zone, and
// Android 11 and later do not let it list the device's addresses, so the
// app passes them, read from Android, besides the settings.
package mobile

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/lan"
	"github.com/Programmer-Den/den-watcher/backend/internal/program"
)

// settingName is what a setting may be called: the names of the program's
// environment variables, such as DATABASE_PATH.
var settingName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

var (
	mu sync.Mutex
	// stop ends the running den-watcher; nil while none runs.
	stop context.CancelFunc
	// done is closed when the last den-watcher started has returned; nil
	// before the first Start.
	done chan struct{}
	// failure is why the last den-watcher stopped on its own.
	failure string
	// set are the names of the settings the last Start set, which the next
	// one unsets first, so a setting left out goes back to its default.
	set []string

	// localOnce sets time.Local at the first Start only: Go reads it without
	// a lock, so it cannot change while anything runs. A new time zone takes
	// effect when the app starts again.
	localOnce sync.Once
	// resolverOnce puts the resolver that asks dnsServers in place of Go's
	// at the first Start or SetNetwork, before any den-watcher runs: Go
	// reads net.DefaultResolver without a lock, so it cannot change later.
	resolverOnce sync.Once
	// dnsServers are the servers the resolver asks, host:port each; nil
	// until some were passed. Each Start or SetNetwork that passes servers
	// replaces them, as they change with the network.
	dnsServers atomic.Pointer[[]string]
)

// Start runs den-watcher in the background until Stop. settings are its
// environment variables, one NAME=value per line, such as
// DATABASE_PATH=/data/user/0/den.watcher.hub/files/den-watcher.db; empty
// lines are skipped. timeZone is the IANA name of Android's time zone, such as
// Europe/Berlin, or empty to keep UTC; only the first Start sets it. servers
// are the addresses of the network's DNS servers, comma-separated, for the
// daily check for a newer release, or empty to keep the ones before (see
// SetNetwork, which also passes them while den-watcher runs).
//
// Start returns an error for a setting it cannot read, an unknown time zone or
// a DNS server that is no address, and when den-watcher runs already; why
// den-watcher stopped after it started, such as a port in use, is Failure.
func Start(settings, timeZone, servers string) error {
	values, err := parseSettings(settings)
	if err != nil {
		return err
	}
	var location *time.Location
	if timeZone != "" {
		if location, err = time.LoadLocation(timeZone); err != nil {
			return fmt.Errorf("time zone %q: %w", timeZone, err)
		}
	}
	addrs, err := parseServers(servers)
	if err != nil {
		return err
	}

	mu.Lock()
	defer mu.Unlock()
	// A den-watcher that was just stopped may still be writing its database
	// and hold its port; the new one waits until it has returned.
	for done != nil && stop == nil {
		previous := done
		mu.Unlock()
		<-previous
		mu.Lock()
		if done == previous {
			done = nil
		}
	}
	if stop != nil {
		return errors.New("den-watcher runs already; stop it first")
	}
	for _, name := range set {
		_ = os.Unsetenv(name)
	}
	set = set[:0]
	for _, v := range values {
		if err := os.Setenv(v.name, v.value); err != nil {
			return fmt.Errorf("setting %s: %w", v.name, err)
		}
		set = append(set, v.name)
	}
	if location != nil {
		localOnce.Do(func() { time.Local = location })
	}
	setServers(addrs)

	ctx, cancel := context.WithCancel(context.Background())
	stop, done, failure = cancel, make(chan struct{}), ""
	go func(done chan struct{}) {
		err := program.Run(ctx)
		mu.Lock()
		if err != nil {
			failure = err.Error()
		}
		// Stopped on its own: the next Start may run it again.
		if stop != nil && ctx.Err() == nil {
			stop = nil
		}
		mu.Unlock()
		cancel()
		close(done)
	}(done)
	return nil
}

// SetNetwork tells den-watcher the network as Android knows it, which Go
// cannot read there. The app calls it before Start and again every minute
// while den-watcher runs, as both change with the network: a hub started
// before the Wi-Fi was up has no DNS server and no address yet. servers are
// the DNS servers as for Start, or empty to keep the ones before. addresses
// are the device's own addresses with the length of their subnet,
// comma-separated, such as 192.168.1.20/24,2001:db8::20/64; they replace the
// ones before, and tell the hub which addresses are its own and which IPv6
// subnet of the provider is its local network.
//
// SetNetwork returns an error, and changes nothing, for a DNS server that is
// no address or an address that is none with a subnet.
func SetNetwork(servers, addresses string) error {
	addrs, err := parseServers(servers)
	if err != nil {
		return err
	}
	own, err := parseAddresses(addresses)
	if err != nil {
		return err
	}
	setServers(addrs)
	lan.SetAddresses(own)
	return nil
}

// SetHome tells den-watcher whether the device is on its home network, as
// the app tells it apart. Away from it, the hub answers and asks only this
// device itself: on a café's or hotel's Wi-Fi every guest has a private
// address, which would see the hub's page. The app calls it before Start and
// with every SetNetwork; until then the hub counts as at home.
func SetHome(home bool) {
	lan.SetOwnOnly(!home)
}

// setServers puts the resolver that asks dnsServers in place, once, and has
// it ask addrs from now on, unless there are none.
func setServers(addrs []string) {
	resolverOnce.Do(func() { net.DefaultResolver = newResolver(&dnsServers) })
	if len(addrs) > 0 {
		dnsServers.Store(&addrs)
	}
}

// Stop ends den-watcher and waits until it has written what waits in memory
// to its database, which takes a few seconds at most. It does nothing when
// den-watcher does not run.
func Stop() {
	mu.Lock()
	cancel, wait := stop, done
	stop = nil
	mu.Unlock()
	if cancel == nil {
		// It may have stopped on its own and still be finishing.
		if wait != nil {
			<-wait
		}
		return
	}
	cancel()
	<-wait
}

// Running reports whether den-watcher runs.
func Running() bool {
	mu.Lock()
	defer mu.Unlock()
	return stop != nil
}

// Failure is why den-watcher last stopped on its own, such as its port being
// in use; empty while it runs, when it was stopped with Stop and before the
// first Start.
func Failure() string {
	mu.Lock()
	defer mu.Unlock()
	return failure
}

// setting is one NAME=value line of Start's settings.
type setting struct {
	name, value string
}

// parseSettings reads Start's settings.
func parseSettings(settings string) ([]setting, error) {
	var values []setting
	for line := range strings.Lines(settings) {
		line = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok || !settingName.MatchString(name) {
			return nil, fmt.Errorf("setting %q is not NAME=value", line)
		}
		values = append(values, setting{name: name, value: value})
	}
	return values, nil
}

// parseServers reads Start's DNS servers into host:port addresses.
func parseServers(servers string) ([]string, error) {
	var addrs []string
	for _, field := range strings.Split(servers, ",") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		addr, err := netip.ParseAddr(field)
		if err != nil {
			return nil, fmt.Errorf("DNS server %q is no IP address: %w", field, err)
		}
		addrs = append(addrs, net.JoinHostPort(addr.String(), "53"))
	}
	return addrs, nil
}

// parseAddresses reads SetNetwork's addresses, each with its subnet, as
// net.InterfaceAddrs lists a machine's.
func parseAddresses(addresses string) ([]net.Addr, error) {
	addrs := []net.Addr{}
	for _, field := range strings.Split(addresses, ",") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(field)
		if err != nil {
			return nil, fmt.Errorf("address %q is no IP address with a subnet: %w", field, err)
		}
		addr := prefix.Addr()
		addrs = append(addrs, &net.IPNet{IP: addr.AsSlice(), Mask: net.CIDRMask(prefix.Bits(), addr.BitLen())})
	}
	return addrs, nil
}

// newResolver returns a resolver that asks the servers as they are at each
// lookup, starting with the last one that answered; while there are none yet,
// the one Go would ask.
//
// A UDP dial succeeds without asking anything, so a server that does not
// answer shows only when reading its answer fails: the next dial, Go's retry,
// then goes to the next server.
func newResolver(servers *atomic.Pointer[[]string]) *net.Resolver {
	// first is the position of the server to ask first.
	var first atomic.Int64
	return &net.Resolver{
		PreferGo: true,
		// Go would ask the servers of /etc/resolv.conf, which Android does
		// not have.
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			var dialer net.Dialer
			list := servers.Load()
			if list == nil || len(*list) == 0 {
				return dialer.DialContext(ctx, network, address)
			}
			count := int64(len(*list))
			start := first.Load()
			var errs []error
			for i := range count {
				index := (start + i) % count
				conn, err := dialer.DialContext(ctx, network, (*list)[index])
				if err == nil {
					first.CompareAndSwap(start, index)
					return &askedConn{Conn: conn, first: &first, index: index, count: count}, nil
				}
				errs = append(errs, err)
			}
			return nil, errors.Join(errs...)
		},
	}
}

// askedConn is the connection to one of the resolver's servers; when its
// answer cannot be read, the resolver asks the next server first.
type askedConn struct {
	net.Conn
	first        *atomic.Int64
	index, count int64
}

func (c *askedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if err != nil && !errors.Is(err, net.ErrClosed) {
		c.first.CompareAndSwap(c.index, (c.index+1)%c.count)
	}
	return n, err
}
