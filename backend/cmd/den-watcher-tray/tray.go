// Command den-watcher-tray shows an icon in the Windows taskbar that tells
// whether Den-Watcher runs: the mascot with a green dot while the service
// answers, a red one when it is stopped or does not answer, and a grey one
// while it is paused or starting. Its menu pauses and resumes the service,
// stops it and closes the icon, opens the page of the hub that collects
// from this PC, or this PC's own page when it shows one, and tells the
// pairing code a hub asks for when this PC is added there, and the hub's away
// address this PC sends to over the internet. Away from home,
// it lists how the hub's devices are, as the hub's away port tells the
// service, the same as the hub's remote status page. It also opens
// the newest release on GitHub, where the updates are downloaded, and shows a
// notification about each new alert on the hub, which the menu switches off.
// The menu's first line and the tooltip name the installed version.
//
// The installer starts it when someone logs in. The icons are drawn from the
// website's mascot and theme by cmd/tray-icons before it is built.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
	"github.com/Programmer-Den/den-watcher/backend/internal/version"
)

// title starts the menu's first line and the tooltip: the program and the
// version the installer put in place with it, "Den-Watcher 1.2.3".
var title = "Den-Watcher " + version.Version

// serviceState is what Windows tells about the service.
type serviceState int

const (
	serviceStopped serviceState = iota
	serviceStarting
	serviceRunning
	serviceStopping
	serviceMissing
)

// state is what the icon shows.
type state int

const (
	stateRunning state = iota
	stateStarting
	stateStopping
	stateNotAnswering
	stateStopped
	statePaused
	stateMissing
)

// stateOf combines the service's state, whether it answers and whether it
// was paused from the icon.
func stateOf(service serviceState, answers, paused bool) state {
	switch service {
	case serviceRunning:
		if answers {
			return stateRunning
		}
		return stateNotAnswering
	case serviceStarting:
		return stateStarting
	case serviceStopping:
		return stateStopping
	case serviceMissing:
		return stateMissing
	}
	if paused {
		return statePaused
	}
	return stateStopped
}

// stillPaused tells whether a pause from the icon still holds: until the
// service starts again, from the icon or some other way. A service that is
// still stopping after Pause stays paused.
func stillPaused(service serviceState, paused bool) bool {
	return paused && service != serviceRunning && service != serviceStarting
}

// icon is the file in icons/ that shows the state.
func (s state) icon() string {
	switch s {
	case stateRunning:
		return "running.ico"
	case stateStarting, stateStopping, statePaused:
		return "paused.ico"
	}
	return "stopped.ico"
}

// running tells whether the service runs or is about to, so the menu offers
// to pause it rather than to start it.
func (s state) running() bool {
	return s == stateRunning || s == stateStarting || s == stateNotAnswering
}

// settings are the installer's options the icon needs, from the registry.
type settings struct {
	port    string
	website bool
}

// defaultPort is the installer's default for PORT.
const defaultPort = "9393"

// newSettings reads the remembered PORT and WEBSITE options, keeping the
// installer's defaults for missing or invalid ones.
func newSettings(port, website string) settings {
	s := settings{port: defaultPort, website: website == "1"}
	if number, err := strconv.Atoi(port); err == nil && number >= 1 && number <= 65535 {
		s.port = strconv.Itoa(number)
	}
	return s
}

// pageURL is this PC's own page, when it shows one.
func (s settings) pageURL() string {
	return "http://localhost:" + s.port + "/"
}

// addressEvery is how often the PC's address is looked up again. Listing the
// network adapters can take a moment, and the address seldom changes.
const addressEvery = time.Minute

// cachedAddress remembers what lookup found for addressEvery.
type cachedAddress struct {
	lookup func() (netip.Addr, bool)
	at     time.Time
	addr   netip.Addr
	found  bool
}

// get returns the address, looking it up again when it is addressEvery old.
func (c *cachedAddress) get(now time.Time) (netip.Addr, bool) {
	if c.at.IsZero() || now.Sub(c.at) >= addressEvery {
		c.addr, c.found = c.lookup()
		c.at = now
	}
	return c.addr, c.found
}

// localAddress is the address other devices on the network reach this PC
// at: the IPv4 address Windows sends from on its default route, else the
// first private IPv4 address of a network adapter that is up. A PC can have
// many adapters (VPNs, virtual switches), so the routed one comes first.
func localAddress() (netip.Addr, bool) {
	var routed netip.Addr
	// Connecting a UDP socket only picks the route; nothing is sent.
	if conn, err := net.Dial("udp4", "192.0.2.1:9"); err == nil {
		if local, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			routed, _ = netip.AddrFromSlice(local.IP)
		}
		_ = conn.Close()
	}
	var candidates []netip.Addr
	if interfaces, err := net.Interfaces(); err == nil {
		for _, adapter := range interfaces {
			if adapter.Flags&net.FlagUp == 0 || adapter.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, err := adapter.Addrs()
			if err != nil {
				continue
			}
			for _, addr := range addrs {
				if prefix, err := netip.ParsePrefix(addr.String()); err == nil {
					candidates = append(candidates, prefix.Addr())
				}
			}
		}
	}
	return pickAddress(routed, candidates)
}

// pickAddress prefers the routed address when it is a private IPv4 one, else
// the first private IPv4 address among the candidates.
func pickAddress(routed netip.Addr, candidates []netip.Addr) (netip.Addr, bool) {
	for _, addr := range append([]netip.Addr{routed}, candidates...) {
		if addr = addr.Unmap(); addr.Is4() && addr.IsPrivate() {
			return addr, true
		}
	}
	return netip.Addr{}, false
}

// addressText is the menu line that tells where this PC is reachable.
func (t texts) addressText(addr netip.Addr, found bool, port string) string {
	if !found {
		return t.address + ": " + t.noNetwork
	}
	return t.address + ": " + net.JoinHostPort(addr.String(), port)
}

// hubText is the menu line that opens the hub's page at link. It names the
// hub's address, since any device on the network can claim to be the hub, so
// the address is seen before the page is opened.
func (t texts) hubText(link string) string {
	if u, err := url.Parse(link); err == nil && u.Host != "" {
		return t.openHub + " (" + u.Host + ")"
	}
	return t.openHub
}

// awayDevice is one of the hub's devices as its away port tells it: online,
// offline (a server that does not answer) or off (a PC or phone that does
// not), with how many alerts it has.
type awayDevice struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Alerts int    `json:"alerts"`
}

// hubAnswer is what the service on this PC tells about the hub that collects
// from it: where its page is, empty while no hub has asked yet; while away
// from home, how its devices are, none at home or while the PC does not hear
// from the hub's away port; the host:port of that away port, empty while
// the hub has told none; and when the hub last had this PC's usage.
type hubAnswer struct {
	URL         string       `json:"url"`
	Away        []awayDevice `json:"away"`
	AwayAddress string       `json:"awayAddress"`
	// LastSent is when the hub last had this PC's usage, in Unix seconds;
	// zero while it had none since the service started.
	LastSent int64 `json:"lastSent"`
}

// askHub asks the service on this PC about the hub that collects from it; an
// error means the service does not answer.
func askHub(ctx context.Context, client *http.Client, port string) (hubAnswer, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/api/hub", http.NoBody)
	if err != nil {
		return hubAnswer{}, err
	}
	response, err := client.Do(request)
	if err != nil {
		return hubAnswer{}, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return hubAnswer{}, fmt.Errorf("GET /api/hub answered %s", response.Status)
	}
	var body hubAnswer
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&body); err != nil {
		return hubAnswer{}, err
	}
	// The link is opened in the browser, so only a plain http address is
	// taken.
	if link, err := url.Parse(body.URL); body.URL != "" && (err != nil || link.Scheme != "http" || link.Host == "" || link.User != nil) {
		return hubAnswer{}, fmt.Errorf("GET /api/hub answered %q, which is not an http address", body.URL)
	}
	if _, _, err := net.SplitHostPort(body.AwayAddress); body.AwayAddress != "" && err != nil {
		return hubAnswer{}, fmt.Errorf("GET /api/hub answered the away address %q, which is not a host:port", body.AwayAddress)
	}
	return body, nil
}

// maxAwayLines is how many of the hub's devices the menu lists away from
// home; the rest is counted in one more line.
const maxAwayLines = 12

// awayLines are the menu's lines on how the hub's devices are away from
// home: a heading with how many answer, then one line per device, the ones
// that do not answer or have alerts first, at most maxAwayLines and a line
// with how many more. None without devices.
func (t texts) awayLines(devices []awayDevice) []string {
	// At home; away with a hub that shows no devices, only the heading.
	if devices == nil {
		return nil
	}
	sorted := slices.Clone(devices)
	// Stable, so devices keep the hub's order among themselves.
	slices.SortStableFunc(sorted, func(a, b awayDevice) int {
		return cmp.Compare(rank(a), rank(b))
	})
	online := 0
	for _, d := range devices {
		if d.State == "online" {
			online++
		}
	}
	lines := []string{fmt.Sprintf(t.awayHeading, online, len(devices))}
	for i, d := range sorted {
		if i == maxAwayLines {
			lines = append(lines, fmt.Sprintf(t.awayMore, len(sorted)-i))
			break
		}
		state := t.awayOffline
		switch d.State {
		case "online":
			state = t.awayOnline
		case "off":
			state = t.awayOff
		}
		if d.Alerts == 1 {
			state += ", " + t.awayAlert
		} else if d.Alerts > 1 {
			state += ", " + fmt.Sprintf(t.awayAlerts, d.Alerts)
		}
		lines = append(lines, "    "+menuName(d.Name)+": "+state)
	}
	return lines
}

// rank sorts what needs a look first: a server that does not answer, then
// a device with alerts, then the rest.
func rank(d awayDevice) int {
	switch {
	case d.State != "online" && d.State != "off":
		return 0
	case d.Alerts > 0:
		return 1
	}
	return 2
}

// menuName is a device's name as a menu line can show it: without control
// characters, which Windows cannot show or a NUL would end the line at, and
// at most 40 characters.
func menuName(name string) string {
	name = printable(name)
	if runes := []rune(name); len(runes) > 40 {
		name = string(runes[:39]) + "…"
	}
	// A single & underlines the next letter in a Windows menu.
	return strings.ReplaceAll(name, "&", "&&")
}

// printable is text without control characters.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

// askPairing asks the service on this PC for its pairing code. An empty code
// means it keeps none, as one on an older version or without a database.
func askPairing(ctx context.Context, client *http.Client, port string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/api/pairing", http.NoBody)
	if err != nil {
		return "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound {
		return "", nil
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET /api/pairing answered %s", response.Status)
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		return "", err
	}
	// Shown in the menu, so only a code as the service makes one is taken.
	if !pairing.Valid(body.Code) {
		return "", fmt.Errorf("GET /api/pairing answered %q, which is no pairing code", body.Code)
	}
	return body.Code, nil
}

// lastSentText is the menu line with when the hub last had this PC's usage,
// at now: only the time today, else the day too.
func (t texts) lastSentText(sent int64, now time.Time) string {
	if sent <= 0 {
		return t.lastSent + ": " + t.notSent
	}
	at := time.Unix(sent, 0).In(now.Location())
	layout := "15:04"
	if y, m, d := at.Date(); y != now.Year() || m != now.Month() || d != now.Day() {
		layout = t.dateLayout + " 15:04"
	}
	return t.lastSent + ": " + at.Format(layout)
}

// pairingText is the menu line with the pairing code.
func (t texts) pairingText(code string) string {
	return t.pairing + ": " + code
}

// texts are the menu's words in one language.
type texts struct {
	running, starting, stopping, notAnswering, stopped, paused, missing string

	// address names the line with this PC's address and port; noNetwork
	// stands for the address when the PC has none on a local network.
	address, noNetwork string
	// pairing names the line with the pairing code, awayAddress the one with
	// the hub's away port.
	pairing, awayAddress string
	// lastSent names the line with when the hub last had this PC's usage,
	// notSent stands for the time while it had none, and dateLayout is how
	// the line shows a day that is not today, as Go's time layouts.
	lastSent, notSent, dateLayout string

	openHub, noHub, openPage, updates, pause, resume, start, stopAndExit string

	// awayHeading takes how many of the hub's devices answer and how many
	// it has; awayAlerts and awayMore take a count.
	awayHeading, awayOnline, awayOffline, awayOff, awayAlert, awayAlerts, awayMore string
	// notifyAlerts names the switch for the notifications about alerts,
	// hostHub the hub itself, and newAlerts takes how many are new.
	notifyAlerts, hostHub, newAlerts string
	// alertKinds are what an alert is about by its kind, with {subject} and
	// {value}, otherAlert is one of a kind the icon does not know, and
	// throttling names the conditions of a Raspberry Pi's power supply; all
	// as on the website.
	alertKinds map[string]string
	otherAlert string
	throttling map[string]string
	// startFailed and stopFailed take the error.
	startFailed, stopFailed string
}

// statusText is the menu's first line and the tooltip: the version and the state.
func (t texts) statusText(s state) string {
	return title + ": " + t.stateText(s)
}

// stateText is how the menu and the tooltip name a state.
func (t texts) stateText(s state) string {
	return [...]string{
		stateRunning:      t.running,
		stateStarting:     t.starting,
		stateStopping:     t.stopping,
		stateNotAnswering: t.notAnswering,
		stateStopped:      t.stopped,
		statePaused:       t.paused,
		stateMissing:      t.missing,
	}[s]
}

// translations has the languages of the website.
var translations = map[string]texts{
	"en": {
		awayHeading: "Hub, from away: %d of %d answer", awayOnline: "online", awayOffline: "no answer", awayOff: "not in use",
		awayAlert: "1 alert", awayAlerts: "%d alerts", awayMore: "    and %d more",
		address: "Address", noNetwork: "no local network", pairing: "Pairing code for the hub", awayAddress: "Away address",
		lastSent: "Last sent to the hub", notSent: "not yet", dateLayout: "2006-01-02",
		running: "Running", starting: "Starting", stopping: "Stopping",
		notAnswering: "Running, but not answering", stopped: "Stopped", paused: "Paused", missing: "Not installed",
		openHub: "Open hub", noHub: "Open hub (no hub has asked yet)", openPage: "Open the page on this PC", updates: "Updates on GitHub",
		pause: "Pause", resume: "Resume", start: "Start", stopAndExit: "Stop and exit",
		notifyAlerts: "Notify about alerts", hostHub: "Host Hub", newAlerts: "%d new alerts",
		alertKinds: map[string]string{
			"offline":        "Does not answer",
			"disk":           "Disk {subject} is {value} full",
			"memory":         "Memory is {value} used",
			"cpu":            "CPU is {value} busy",
			"temperature":    "{subject} is at {value}",
			"throttling":     "Power supply or cooling: {subject}",
			"smart":          "The SMART check of {subject} failed",
			"wifi-lookalike": "A network named like {subject} but secured otherwise is nearby",
			"extra":          "{subject} needs attention",
		},
		otherAlert: "Something needs attention",
		throttling: map[string]string{
			"undervoltage":         "Undervoltage",
			"frequencyCapped":      "Clock capped",
			"throttled":            "Throttled",
			"softTemperatureLimit": "Soft temperature limit",
		},
		startFailed: "Could not start Den-Watcher: %v", stopFailed: "Could not stop Den-Watcher: %v",
	},
	"de": {
		awayHeading: "Hub, von unterwegs: %d von %d antworten", awayOnline: "online", awayOffline: "keine Antwort", awayOff: "nicht in Benutzung",
		awayAlert: "1 Warnung", awayAlerts: "%d Warnungen", awayMore: "    und %d weitere",
		address: "Adresse", noNetwork: "kein lokales Netzwerk", pairing: "Kopplungscode für den Hub", awayAddress: "Adresse unterwegs",
		lastSent: "Zuletzt an den Hub gesendet", notSent: "noch nicht", dateLayout: "02.01.2006",
		running: "Läuft", starting: "Startet", stopping: "Wird gestoppt",
		notAnswering: "Läuft, antwortet aber nicht", stopped: "Gestoppt", paused: "Pausiert", missing: "Nicht installiert",
		openHub: "Hub öffnen", noHub: "Hub öffnen (noch hat kein Hub gefragt)", openPage: "Seite auf diesem PC öffnen", updates: "Updates auf GitHub",
		pause: "Pausieren", resume: "Fortsetzen", start: "Starten", stopAndExit: "Stoppen und beenden",
		notifyAlerts: "Über Alarme benachrichtigen", hostHub: "Host-Hub", newAlerts: "%d neue Alarme",
		alertKinds: map[string]string{
			"offline":        "Antwortet nicht",
			"disk":           "Datenträger {subject} ist zu {value} voll",
			"memory":         "Arbeitsspeicher ist zu {value} belegt",
			"cpu":            "CPU ist zu {value} ausgelastet",
			"temperature":    "{subject} hat {value}",
			"throttling":     "Stromversorgung oder Kühlung: {subject}",
			"smart":          "SMART-Prüfung von {subject} nicht bestanden",
			"wifi-lookalike": "In der Nähe ist ein Netzwerk, das wie {subject} heißt, aber anders gesichert ist",
			"extra":          "{subject} braucht Aufmerksamkeit",
		},
		otherAlert: "Etwas braucht Aufmerksamkeit",
		throttling: map[string]string{
			"undervoltage":         "Unterspannung",
			"frequencyCapped":      "Takt begrenzt",
			"throttled":            "Gedrosselt",
			"softTemperatureLimit": "Weiches Temperaturlimit",
		},
		startFailed: "Den-Watcher konnte nicht gestartet werden: %v", stopFailed: "Den-Watcher konnte nicht gestoppt werden: %v",
	},
	"fr": {
		awayHeading: "Hub, à distance : %d sur %d répondent", awayOnline: "en ligne", awayOffline: "pas de réponse", awayOff: "pas utilisé",
		awayAlert: "1 alerte", awayAlerts: "%d alertes", awayMore: "    et %d de plus",
		address: "Adresse", noNetwork: "aucun réseau local", pairing: "Code d'appairage pour le hub", awayAddress: "Adresse hors de chez vous",
		lastSent: "Dernier envoi au hub", notSent: "pas encore", dateLayout: "02/01/2006",
		running: "En marche", starting: "Lancement", stopping: "Arrêt en cours",
		notAnswering: "En marche, mais ne répond pas", stopped: "Arrêté", paused: "En pause", missing: "Non installé",
		openHub: "Ouvrir le hub", noHub: "Ouvrir le hub (aucun hub n'a encore demandé)", openPage: "Ouvrir la page sur ce PC", updates: "Mises à jour sur GitHub",
		pause: "Mettre en pause", resume: "Reprendre", start: "Démarrer", stopAndExit: "Arrêter et quitter",
		notifyAlerts: "Notifier les alertes", hostHub: "Hub hôte", newAlerts: "%d nouvelles alertes",
		alertKinds: map[string]string{
			"offline":        "Ne répond pas",
			"disk":           "Le disque {subject} est plein à {value}",
			"memory":         "La mémoire est utilisée à {value}",
			"cpu":            "Le processeur est occupé à {value}",
			"temperature":    "{subject} est à {value}",
			"throttling":     "Alimentation ou refroidissement : {subject}",
			"smart":          "Le contrôle SMART de {subject} a échoué",
			"wifi-lookalike": "Un réseau nommé comme {subject} mais sécurisé autrement est à proximité",
			"extra":          "{subject} demande votre attention",
		},
		otherAlert: "Quelque chose demande votre attention",
		throttling: map[string]string{
			"undervoltage":         "Sous-tension",
			"frequencyCapped":      "Fréquence plafonnée",
			"throttled":            "Bridé",
			"softTemperatureLimit": "Limite de température douce",
		},
		startFailed: "Impossible de démarrer Den-Watcher : %v", stopFailed: "Impossible d'arrêter Den-Watcher : %v",
	},
	"es": {
		awayHeading: "Hub, desde fuera: %d de %d responden", awayOnline: "en línea", awayOffline: "sin respuesta", awayOff: "sin uso",
		awayAlert: "1 alerta", awayAlerts: "%d alertas", awayMore: "    y %d más",
		address: "Dirección", noNetwork: "sin red local", pairing: "Código de emparejamiento para el hub", awayAddress: "Dirección fuera de casa",
		lastSent: "Último envío al hub", notSent: "aún no", dateLayout: "02/01/2006",
		running: "En marcha", starting: "Iniciando", stopping: "Deteniendo",
		notAnswering: "En marcha, pero no responde", stopped: "Detenido", paused: "En pausa", missing: "No instalado",
		openHub: "Abrir el hub", noHub: "Abrir el hub (ningún hub ha preguntado aún)", openPage: "Abrir la página en este PC", updates: "Actualizaciones en GitHub",
		pause: "Pausar", resume: "Reanudar", start: "Iniciar", stopAndExit: "Detener y salir",
		notifyAlerts: "Avisar de las alertas", hostHub: "Hub anfitrión", newAlerts: "%d alertas nuevas",
		alertKinds: map[string]string{
			"offline":        "No responde",
			"disk":           "El disco {subject} está lleno al {value}",
			"memory":         "La memoria está usada al {value}",
			"cpu":            "La CPU está ocupada al {value}",
			"temperature":    "{subject} está a {value}",
			"throttling":     "Alimentación o refrigeración: {subject}",
			"smart":          "La comprobación SMART de {subject} falló",
			"wifi-lookalike": "Hay cerca una red que se llama como {subject} pero con otra seguridad",
			"extra":          "{subject} requiere atención",
		},
		otherAlert: "Algo requiere atención",
		throttling: map[string]string{
			"undervoltage":         "Subtensión",
			"frequencyCapped":      "Frecuencia limitada",
			"throttled":            "Ralentizado",
			"softTemperatureLimit": "Límite suave de temperatura",
		},
		startFailed: "No se pudo iniciar Den-Watcher: %v", stopFailed: "No se pudo detener Den-Watcher: %v",
	},
}

// textsFor picks the first of the user's languages, such as "de-DE", that
// the menu has, or English.
func textsFor(languages []string) texts {
	for _, language := range languages {
		code, _, _ := strings.Cut(strings.ToLower(language), "-")
		if t, ok := translations[code]; ok {
			return t
		}
	}
	return translations["en"]
}
