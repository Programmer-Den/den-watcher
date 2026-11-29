package metrics

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultInternetTargets are what InternetCheck connects to unless
// INTERNET_CHECK names others: GitHub, which the daily update check asks
// already, so no new party learns of the device, and by its IP address,
// which still answers when names cannot be looked up, Quad9, a DNS service
// run by a non-profit foundation.
var DefaultInternetTargets = []string{"github.com:443", "9.9.9.9:443"}

const (
	// internetInterval is how often the internet connection is checked.
	internetInterval = 30 * time.Second
	// internetTimeout is how long one target may take to answer.
	internetTimeout = 5 * time.Second
	// internetStale is how old the last check may be to be shown; an older
	// one, such as after the machine slept, is left out until the next.
	internetStale = 3 * internetInterval
)

// ParseInternetTargets reads the targets of the internet check from a
// comma-separated list of host:port entries, such as
// "github.com:443,9.9.9.9:443".
func ParseInternetTargets(value string) ([]string, error) {
	var targets []string
	for _, entry := range strings.Split(value, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		host, port, err := net.SplitHostPort(entry)
		if err != nil || host == "" {
			return nil, fmt.Errorf("%q: write each target as host:port, such as github.com:443", entry)
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("%q: the port must be a number from 1 to 65535", entry)
		}
		targets = append(targets, entry)
	}
	if len(targets) == 0 {
		return nil, errors.New("name at least one target as host:port, such as github.com:443")
	}
	return targets, nil
}

// InternetCheck tells whether the machine reaches the internet: every
// internetInterval it opens a TCP connection to the first of its targets
// that answers and closes it at once, sending nothing. It is as light as a
// check can be: one connection of a few packets every 30 seconds.
type InternetCheck struct {
	targets []string
	// dial connects to address; replaced in tests.
	dial func(ctx context.Context, address string) (net.Conn, error)

	mu     sync.Mutex
	latest internetResult
}

// internetResult is what one check found.
type internetResult struct {
	at time.Time
	// target is the one that answered, empty when none did.
	target string
	took   time.Duration
	// dnsFailed is set when a target was not reached because its name could
	// not be looked up, while one after it answered.
	dnsFailed bool
}

// NewInternetCheck returns a check of the internet connection that connects
// to targets, host:port each, in turn.
func NewInternetCheck(targets []string) *InternetCheck {
	dialer := &net.Dialer{Timeout: internetTimeout}
	return &InternetCheck{
		targets: targets,
		dial: func(ctx context.Context, address string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", address)
		},
	}
}

// Run checks the connection at once and then every internetInterval until
// ctx is done.
func (c *InternetCheck) Run(ctx context.Context) {
	ticker := time.NewTicker(internetInterval)
	defer ticker.Stop()
	for {
		found := c.check(ctx)
		if ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		c.latest = found
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// check connects to the targets in turn until one answers.
func (c *InternetCheck) check(ctx context.Context) internetResult {
	found := internetResult{}
	for _, target := range c.targets {
		attempt, cancel := context.WithTimeout(ctx, internetTimeout)
		start := time.Now()
		conn, err := c.dial(attempt, target)
		took := time.Since(start)
		cancel()
		if err == nil {
			_ = conn.Close()
			found.target, found.took = target, took
			break
		}
		if _, ok := errors.AsType[*net.DNSError](err); ok {
			found.dnsFailed = true
		}
	}
	found.at = time.Now()
	return found
}

// extra returns the card of the internet connection, or false before the
// first check and while the last one is stale.
func (c *InternetCheck) extra(now time.Time) (Extra, bool) {
	if c == nil {
		return Extra{}, false
	}
	c.mu.Lock()
	found := c.latest
	c.mu.Unlock()
	if found.at.IsZero() || now.Sub(found.at) > internetStale {
		return Extra{}, false
	}
	value := func(v float64) *float64 { return &v }

	status := ExtraItem{
		ID: "status", Label: "Status", Unit: UnitText,
		Labels: map[string]string{"de": "Status", "fr": "État", "es": "Estado"},
		Text:   "Connected",
		Texts:  map[string]string{"de": "Verbunden", "fr": "Connecté", "es": "Conectado"},
	}
	online := ExtraItem{
		ID: "online", Label: "Online", Unit: UnitPercent, Value: value(100), History: true,
		Labels: map[string]string{"de": "Online", "fr": "En ligne", "es": "En línea"},
	}
	items := []ExtraItem{status, online}
	switch {
	case found.target == "":
		items[0].Text, items[0].Alert = "No connection", AlertCritical
		items[0].Texts = map[string]string{"de": "Keine Verbindung", "fr": "Pas de connexion", "es": "Sin conexión"}
		items[1].Value = value(0)
	case found.dnsFailed:
		items[0].Text, items[0].Alert = "Connected, but names cannot be looked up", AlertWarning
		items[0].Texts = map[string]string{
			"de": "Verbunden, aber Namen lassen sich nicht auflösen",
			"fr": "Connecté, mais les noms ne se résolvent pas",
			"es": "Conectado, pero los nombres no se resuelven",
		}
	}
	if found.target != "" {
		items = append(items,
			ExtraItem{
				ID: "response-time", Label: "Response time", Unit: UnitMilliseconds,
				Value: value(float64(found.took.Microseconds()) / 1000), History: true,
				Labels: map[string]string{"de": "Antwortzeit", "fr": "Temps de réponse", "es": "Tiempo de respuesta"},
			},
			ExtraItem{
				ID: "answered-by", Label: "Answered by", Unit: UnitText, Text: found.target,
				Labels: map[string]string{"de": "Antwort von", "fr": "Réponse de", "es": "Respuesta de"},
			},
		)
	}
	return Extra{
		ID: InternetExtraID, Title: "Internet",
		Titles: map[string]string{"de": "Internet", "fr": "Internet", "es": "Internet"},
		Description: "Whether this device reaches the internet. Every 30 seconds it opens a connection to " +
			strings.Join(c.targets, ", then ") + " and closes it at once, sending nothing. Online is the share of checks that got through.",
		Descriptions: map[string]string{
			"de": "Ob dieses Gerät das Internet erreicht. Alle 30 Sekunden öffnet es eine Verbindung zu " +
				strings.Join(c.targets, ", dann ") + " und schließt sie sofort, ohne etwas zu senden. Online ist der Anteil der Prüfungen, die durchkamen.",
			"fr": "Si cet appareil atteint Internet. Toutes les 30 secondes, il ouvre une connexion vers " + //nolint:misspell // French
				strings.Join(c.targets, ", puis ") + " et la ferme aussitôt, sans rien envoyer. En ligne est la part des vérifications réussies.",
			"es": "Si este dispositivo llega a Internet. Cada 30 segundos abre una conexión con " +
				strings.Join(c.targets, ", luego ") + " y la cierra enseguida, sin enviar nada. En línea es la parte de las comprobaciones que pasaron.",
		},
		Items: items,
	}, true
}

// InternetExtraID is the id of the extras of the internet check.
const InternetExtraID = "internet"
