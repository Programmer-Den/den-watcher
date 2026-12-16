package exposed

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestOneClientCannotHoldEveryConnection(t *testing.T) {
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	listener := newLimitListener(inner)
	t.Cleanup(func() { _ = listener.Close() })
	accepted := make(chan net.Conn, maxConnections)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()

	var dialed []net.Conn
	for range maxClientConnections + 1 {
		conn, err := net.Dial("tcp", inner.Addr().String())
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		dialed = append(dialed, conn)
	}
	var held []net.Conn
	for range maxClientConnections {
		select {
		case conn := <-accepted:
			held = append(held, conn)
		case <-time.After(5 * time.Second):
			t.Fatalf("%d connections of one client accepted, want %d", len(held), maxClientConnections)
		}
	}
	// The one past the limit is closed: reading from it ends at once.
	last := dialed[maxClientConnections]
	_ = last.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := last.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Errorf("read from connection %d of one client = %v, want EOF: closed", maxClientConnections+1, err)
	}

	// Once one closes, the client may open another.
	_ = held[0].Close()
	conn, err := net.Dial("tcp", inner.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	select {
	case <-accepted:
	case <-time.After(5 * time.Second):
		t.Error("a connection after one of the client closed was not accepted")
	}
}

func TestAnIPv6ClientIsItsSlash56(t *testing.T) {
	same := []string{"2001:db8:0:1::5", "2001:db8:0:2::9", "2001:db8:0:ff:abcd::1"}
	for _, addr := range same {
		if got := client(netip.MustParseAddr(addr)); got != netip.MustParseAddr("2001:db8::") {
			t.Errorf("client(%s) = %s, want 2001:db8::", addr, got)
		}
	}
	if got := client(netip.MustParseAddr("2001:db8:0:100::1")); got != netip.MustParseAddr("2001:db8:0:100::") {
		t.Errorf("client(2001:db8:0:100::1) = %s, want 2001:db8:0:100::", got)
	}
	if got := client(netip.MustParseAddr("::ffff:192.0.2.7")); got != netip.MustParseAddr("192.0.2.7") {
		t.Errorf("client(::ffff:192.0.2.7) = %s, want 192.0.2.7", got)
	}
}

func TestAProxyIsHeldOnlyToEveryConnection(t *testing.T) {
	listener := newLimitListener(nil)
	listener.proxies = []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12")}
	proxy := netip.MustParseAddr("172.18.0.2")
	for i := range maxConnections {
		if !listener.take(client(proxy), listener.isProxy(proxy)) {
			t.Fatalf("connection %d of the proxy refused, want up to %d", i+1, maxConnections)
		}
	}
	if listener.take(client(proxy), listener.isProxy(proxy)) {
		t.Errorf("connection %d of the proxy taken, want refused past maxConnections", maxConnections+1)
	}
	if other := netip.MustParseAddr("192.0.2.7"); listener.isProxy(other) {
		t.Errorf("isProxy(%s) = true, want false", other)
	}
}
