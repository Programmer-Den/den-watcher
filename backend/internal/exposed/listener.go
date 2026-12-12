// Package exposed holds what the ports reachable from the internet share:
// the remote status page and the port phones send their data to from away.
package exposed

import (
	"crypto/tls"
	"net"
	"net/netip"
	"sync"
)

const (
	// maxConnections is how many connections a port holds open at once;
	// more are closed right away.
	maxConnections = 64
	// maxClientConnections is how many of them one client may hold, so one
	// client cannot take them all and keep everyone else out. A browser
	// opens up to 6 to a site.
	maxClientConnections = 8
)

// Listen listens on addr over TLS with config, with at most maxConnections
// connections open at once, and maxClientConnections of one client. A
// client in one of proxies, such as an HTTPS gateway that carries every
// visitor's connections, is held only to maxConnections.
func Listen(addr string, config *tls.Config, proxies ...netip.Prefix) (net.Listener, error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	limited := newLimitListener(listener)
	limited.proxies = proxies
	return tls.NewListener(limited, config), nil
}

// limitListener closes a new connection right away while maxConnections
// are open, or maxClientConnections of the client it comes from, so a flood
// of connections cannot hold up the program, and one client cannot hold
// every connection.
type limitListener struct {
	net.Listener

	mu sync.Mutex
	// open counts the open connections, and clients those of each client.
	open    int
	clients map[netip.Addr]int
	// proxies are the clients not held to maxClientConnections.
	proxies []netip.Prefix
}

func newLimitListener(listener net.Listener) *limitListener {
	return &limitListener{Listener: listener, clients: map[netip.Addr]int{}}
}

func (l *limitListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		addr := connAddr(conn)
		client := client(addr)
		if !l.take(client, l.isProxy(addr)) {
			_ = conn.Close()
			continue
		}
		return &limitConn{Conn: conn, release: func() { l.release(client) }}, nil
	}
}

// isProxy reports whether addr is in one of l.proxies.
func (l *limitListener) isProxy(addr netip.Addr) bool {
	for _, proxy := range l.proxies {
		if proxy.Contains(addr) {
			return true
		}
	}
	return false
}

// take counts a new connection of client, and reports false, counting
// nothing, when it may not be open; a proxy is held only to maxConnections.
func (l *limitListener) take(client netip.Addr, proxy bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open >= maxConnections || !proxy && l.clients[client] >= maxClientConnections {
		return false
	}
	l.open++
	l.clients[client]++
	return true
}

func (l *limitListener) release(client netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open--
	if l.clients[client]--; l.clients[client] <= 0 {
		delete(l.clients, client)
	}
}

// clientPrefix is how many bits of an IPv6 address make one client for the
// connections: a /56, the least a provider or a server host commonly hands
// one customer, as someone with many /64s could otherwise take every
// connection with a few clients.
const clientPrefix = 56

// connAddr is the address a connection comes from; the zero address when it
// cannot be told.
func connAddr(conn net.Conn) netip.Addr {
	addrPort, err := netip.ParseAddrPort(conn.RemoteAddr().String())
	if err != nil {
		return netip.Addr{}
	}
	return addrPort.Addr().Unmap().WithZone("")
}

// client is who opens connections from addr: the address itself, or for
// IPv6 its clientPrefix network.
func client(addr netip.Addr) netip.Addr {
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		return netip.PrefixFrom(addr, clientPrefix).Masked().Addr()
	}
	return addr
}

type limitConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}
