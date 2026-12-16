package statuspage

import (
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/exposed"
)

// Listen listens on addr for the page, over TLS with certs, with as many
// connections open at once as exposed.Listen allows; proxies, which carry
// many visitors, are not held to one client's share.
func Listen(addr string, certs *Certificates, proxies ...netip.Prefix) (net.Listener, error) {
	return exposed.Listen(addr, &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: certs.GetCertificate,
	}, proxies...)
}

// NewServer returns the server for the page, with short time limits, as
// anyone on the internet can connect. The errors of connections that fail,
// such as from scanners that do not speak TLS, are not logged: they would
// fill the log.
func NewServer(page *Page) *http.Server {
	return &http.Server{
		Handler:           page.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    8 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
}
