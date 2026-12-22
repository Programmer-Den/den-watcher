//go:build windows

package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// serviceName is the service the installer sets up.
const serviceName = "DenWatcher"

// releasesURL is the newest release, with the installers for every device.
const releasesURL = "https://github.com/Programmer-Den/den-watcher/releases/latest"

// checkEvery is how often the icon asks the service how it is.
const checkEvery = 5 * time.Second

// alertsEvery is how often the hub is asked for its alerts; it checks its
// devices every 15 seconds itself.
const alertsEvery = 30 * time.Second

//go:embed all:icons
var icons embed.FS

func main() {
	// One icon per logged-in user, however often it is started.
	instance, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(`Local\DenWatcherTray`))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return
	}
	defer func() { _ = windows.CloseHandle(instance) }()
	languages, _ := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	t := &tray{
		text:   textsFor(languages),
		client: &http.Client{Timeout: 2 * time.Second},
		check:  make(chan struct{}, 1),
	}
	t.addressOf.lookup = localAddress
	t.icon.noticeClicked = make(chan struct{}, 1)
	t.hubClient = &http.Client{
		Timeout: 5 * time.Second,
		// Only the hub itself is asked.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if err := t.icon.run(t.ready); err != nil {
		showError(fmt.Sprintf("The tray icon could not be shown: %v", err))
	}
}

type tray struct {
	text   texts
	client *http.Client
	// hubClient asks the hub, over the network.
	hubClient *http.Client
	// check asks for a check right away, after a menu action.
	check chan struct{}

	mu sync.Mutex
	// paused is set when the service was stopped with Pause.
	paused bool
	hub    string
	code   string
	away   []awayDevice
	// awayAt is the host:port of the hub's away port, as the service last told.
	awayAt string
	// sent is when the hub last had this PC's usage, as the service last
	// told, in Unix seconds.
	sent     int64
	settings settings
	state    state
	shown    string
	// addressOf is only used by refresh, which runs one at a time.
	addressOf cachedAddress
	// alertsFrom is the page whose alerts are told about, empty for none.
	alertsFrom string
	// noticePage is the page a click on the last notification opens.
	noticePage string

	icon                                                                                                    notifyIcon
	status, address, pairing, lastSent, awayAddress, openHub, openPage, updates, notifyAlerts, toggle, stop *menuItem
	// awayLines show how the hub's devices are away from home, hidden at
	// home: a heading, maxAwayLines devices and a line with how many more.
	awayLines [maxAwayLines + 2]*menuItem
}

// ready builds the menu. windows/check-installer.ps1 clicks its entries by
// their number, which counts the entries and separators in this order.
func (t *tray) ready() {
	t.icon.setTooltip(title)
	t.status = t.icon.addItem(title)
	t.status.disable()
	t.address = t.icon.addItem(t.text.address)
	t.address.disable()
	t.pairing = t.icon.addItem(t.text.pairing)
	t.pairing.disable()
	t.pairing.hide()
	t.lastSent = t.icon.addItem(t.text.lastSentText(0, time.Now()))
	t.lastSent.disable()
	t.awayAddress = t.icon.addItem(t.text.awayAddress)
	t.awayAddress.disable()
	t.awayAddress.hide()
	for i := range t.awayLines {
		t.awayLines[i] = t.icon.addItem("")
		t.awayLines[i].disable()
		t.awayLines[i].hide()
	}
	t.icon.addSeparator()
	t.openHub = t.icon.addItem(t.text.noHub)
	t.openPage = t.icon.addItem(t.text.openPage)
	t.updates = t.icon.addItem(t.text.updates)
	t.notifyAlerts = t.icon.addItem(t.text.notifyAlerts)
	t.notifyAlerts.check(!alertsOff())
	t.icon.addSeparator()
	t.toggle = t.icon.addItem(t.text.pause)
	t.stop = t.icon.addItem(t.text.stopAndExit)
	go t.watch()
	go t.handleClicks()
	go t.watchAlerts()
}

// watch checks the service every few seconds, and after each menu action.
func (t *tray) watch() {
	// The first check runs here too, off the window's thread, which must
	// stay free to answer Windows while the icon is added.
	t.refresh()
	ticker := time.NewTicker(checkEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
		case <-t.check:
		}
		t.refresh()
	}
}

func (t *tray) checkNow() {
	select {
	case t.check <- struct{}{}:
	default:
	}
}

// refresh reads the service's state and shows it.
func (t *tray) refresh() {
	current := readSettings()
	service := queryService()
	answers, codeKnown := false, false
	code := ""
	var told hubAnswer
	if service == serviceRunning {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		var err error
		told, err = askHub(ctx, t.client, current.port)
		answers = err == nil
		if answers {
			// A service without a code, as one whose database cannot be
			// opened, answers 404, so an old code is not kept then.
			var err error
			code, err = askPairing(ctx, t.client, current.port)
			codeKnown = err == nil
		}
		cancel()
	}
	// Listing the adapters can take a moment, so it is done before taking mu.
	addr, found := t.addressOf.get(time.Now())

	t.mu.Lock()
	defer t.mu.Unlock()
	t.paused = stillPaused(service, t.paused)
	if told.URL != "" {
		t.hub = told.URL
	}
	if answers {
		t.awayAt = told.AwayAddress
		t.sent = told.LastSent
	}
	if codeKnown {
		t.code = code
	}
	// Only what the running service tells now: at home, or stopped, none.
	t.away = told.Away
	t.settings = current
	t.alertsFrom = ""
	if answers {
		t.alertsFrom = alertsPage(told, current, time.Now())
	}
	t.state = stateOf(service, answers, t.paused)

	if icon := t.state.icon(); icon != t.shown {
		data, err := icons.ReadFile("icons/" + icon)
		if err != nil {
			showError("This tray program was built without its icons. Run go run ./cmd/tray-icons in backend/ before building it.")
			t.icon.quit()
			return
		}
		if err := t.icon.setIcon(data); err != nil {
			showError(fmt.Sprintf("The tray icon %s could not be shown: %v", icon, err))
			t.icon.quit()
			return
		}
		t.shown = icon
	}
	text := t.text.statusText(t.state)
	t.icon.setTooltip(text)
	t.status.setTitle(text)
	t.address.setTitle(t.text.addressText(addr, found, t.settings.port))
	if t.code != "" {
		t.pairing.setTitle(t.text.pairingText(t.code))
		t.pairing.show()
	} else {
		t.pairing.hide()
	}
	// Always shown; while the service does not answer, as it last told.
	t.lastSent.setTitle(t.text.lastSentText(t.sent, time.Now()))
	if t.awayAt != "" {
		t.awayAddress.setTitle(t.text.awayAddress + ": " + t.awayAt)
		t.awayAddress.show()
	} else {
		t.awayAddress.hide()
	}
	lines := t.text.awayLines(t.away)
	for i, item := range t.awayLines {
		if i < len(lines) {
			item.setTitle(lines[i])
			item.show()
		} else {
			item.hide()
		}
	}
	if t.hub != "" {
		t.openHub.setTitle(t.text.hubText(t.hub))
		t.openHub.enable()
	} else {
		t.openHub.setTitle(t.text.noHub)
		t.openHub.disable()
	}
	if t.settings.website && t.state == stateRunning {
		t.openPage.show()
	} else {
		t.openPage.hide()
	}
	// A service that is still stopping cannot be started yet, so the toggle
	// waits until it has stopped.
	t.toggle.enable()
	switch {
	case t.state == stateMissing:
		t.toggle.hide()
		t.stop.setTitle(t.text.stopAndExit)
	case t.state.running():
		t.toggle.setTitle(t.text.pause)
		t.toggle.show()
	case t.state == statePaused || t.state == stateStopping && t.paused:
		t.toggle.setTitle(t.text.resume)
		t.toggle.show()
	default:
		t.toggle.setTitle(t.text.start)
		t.toggle.show()
	}
	if t.state == stateStopping {
		t.toggle.disable()
	}
}

// watchAlerts tells about the hub's new alerts, unless the user switched that
// off.
func (t *tray) watchAlerts() {
	ticker := time.NewTicker(alertsEvery)
	defer ticker.Stop()
	for ; ; <-ticker.C {
		if !alertsOff() {
			t.tellAlerts()
		}
	}
}

// tellAlerts shows a notification about the alerts that are new since the
// last time. In the hub's quiet hours it changes nothing, so the ones that
// still last after them are told about then.
func (t *tray) tellAlerts() {
	t.mu.Lock()
	page := t.alertsFrom
	t.mu.Unlock()
	if page == "" {
		return
	}
	active, quiet, err := askAlerts(context.Background(), t.hubClient, page)
	if err != nil || quiet {
		return
	}
	told := userString(alertsToldValue)
	fresh, keep := newAlerts(told, active)
	if len(fresh) > 0 {
		t.mu.Lock()
		t.noticePage = page
		t.mu.Unlock()
		title, text := t.text.notice(fresh)
		critical := slices.ContainsFunc(fresh, func(a hubAlert) bool { return a.Level == "alert" })
		if !t.icon.notify(title, text, critical) {
			return
		}
	}
	if keep != told {
		_ = setUserValue(alertsToldValue, keep)
	}
}

// userKey is where the icon keeps what the signed-in user chose.
const userKey = `Software\Den-Watcher`

const (
	// alertsOffValue is "1" while the user wants no notifications.
	alertsOffValue = "AlertsOff"
	// alertsToldValue are the alerts that lasted when the hub was last
	// asked, so none is told about twice, also over a restart of the PC.
	alertsToldValue = "AlertsTold"
)

// alertsOff tells whether the user switched the notifications off.
func alertsOff() bool { return userString(alertsOffValue) == "1" }

// userString reads a value of userKey, empty while it is not set.
func userString(name string) string {
	key, err := registry.OpenKey(registry.CURRENT_USER, userKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer func() { _ = key.Close() }()
	value, _, _ := key.GetStringValue(name)
	return value
}

func setUserValue(name, value string) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, userKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer func() { _ = key.Close() }()
	return key.SetStringValue(name, value)
}

func (t *tray) handleClicks() {
	for {
		select {
		case <-t.openHub.clicked:
			t.mu.Lock()
			link := t.hub
			t.mu.Unlock()
			if link != "" {
				openInBrowser(link)
			}
		case <-t.openPage.clicked:
			t.mu.Lock()
			link := t.settings.pageURL()
			t.mu.Unlock()
			openInBrowser(link)
		case <-t.updates.clicked:
			openInBrowser(releasesURL)
		case <-t.icon.noticeClicked:
			t.mu.Lock()
			link := t.noticePage
			t.mu.Unlock()
			if link != "" {
				openInBrowser(link)
			}
		case <-t.notifyAlerts.clicked:
			off := "1"
			if alertsOff() {
				off = "0"
			}
			if err := setUserValue(alertsOffValue, off); err != nil {
				showError(err.Error())
				continue
			}
			t.notifyAlerts.check(off == "0")
		case <-t.toggle.clicked:
			t.mu.Lock()
			running := t.state.running()
			t.mu.Unlock()
			if running {
				if err := stopService(); err != nil {
					showError(fmt.Sprintf(t.text.stopFailed, err))
				} else {
					t.mu.Lock()
					t.paused = true
					t.mu.Unlock()
				}
			} else if err := startService(); err != nil {
				showError(fmt.Sprintf(t.text.startFailed, err))
			}
			t.checkNow()
		case <-t.stop.clicked:
			// A service that is gone has nothing to stop.
			if err := stopService(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
				showError(fmt.Sprintf(t.text.stopFailed, err))
				t.checkNow()
				continue
			}
			t.icon.quit()
			return
		}
	}
}

// readSettings reads the installer's remembered options.
func readSettings() settings {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Den-Watcher`, registry.QUERY_VALUE)
	if err != nil {
		return newSettings("", "")
	}
	defer func() { _ = key.Close() }()
	port, _, _ := key.GetStringValue("PORT")
	website, _, _ := key.GetStringValue("WEBSITE")
	return newSettings(port, website)
}

// openService opens the service with the given rights. The installer lets
// logged-in users start, stop and query it, so no administrator is needed.
func openService(access uint32) (windows.Handle, func(), error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, nil, err
	}
	service, err := windows.OpenService(manager, windows.StringToUTF16Ptr(serviceName), access)
	if err != nil {
		_ = windows.CloseServiceHandle(manager)
		return 0, nil, err
	}
	return service, func() {
		_ = windows.CloseServiceHandle(service)
		_ = windows.CloseServiceHandle(manager)
	}, nil
}

func queryService() serviceState {
	service, done, err := openService(windows.SERVICE_QUERY_STATUS)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return serviceMissing
	}
	if err != nil {
		return serviceStopped
	}
	defer done()
	var status windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(service, &status); err != nil {
		return serviceStopped
	}
	switch status.CurrentState {
	case windows.SERVICE_RUNNING:
		return serviceRunning
	case windows.SERVICE_START_PENDING, windows.SERVICE_CONTINUE_PENDING:
		return serviceStarting
	case windows.SERVICE_STOP_PENDING, windows.SERVICE_PAUSE_PENDING:
		return serviceStopping
	}
	return serviceStopped
}

func startService() error {
	service, done, err := openService(windows.SERVICE_START)
	if err != nil {
		return err
	}
	defer done()
	if err := windows.StartService(service, 0, nil); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	return nil
}

func stopService() error {
	service, done, err := openService(windows.SERVICE_STOP)
	if err != nil {
		return err
	}
	defer done()
	var status windows.SERVICE_STATUS
	if err := windows.ControlService(service, windows.SERVICE_CONTROL_STOP, &status); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return err
	}
	return nil
}

func openInBrowser(link string) {
	_ = windows.ShellExecute(0, windows.StringToUTF16Ptr("open"), windows.StringToUTF16Ptr(link), nil, nil, windows.SW_SHOWNORMAL)
}

func showError(message string) {
	_, _ = windows.MessageBox(0, windows.StringToUTF16Ptr(message), windows.StringToUTF16Ptr("Den-Watcher"), windows.MB_OK|windows.MB_ICONWARNING)
}
