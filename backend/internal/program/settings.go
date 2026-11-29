package program

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
	"github.com/Programmer-Den/den-watcher/backend/internal/server"
)

// ownName returns what this device calls itself, which a hub offers as the
// name when it is added there: DEVICE_NAME, or else the machine's hostname.
// In a container, where HOST_PROC is set, the hostname is the container's,
// so there it is only DEVICE_NAME.
func ownName() string {
	if name := strings.TrimSpace(os.Getenv("DEVICE_NAME")); name != "" {
		return name
	}
	if os.Getenv("HOST_PROC") != "" {
		return ""
	}
	hostname, _ := os.Hostname()
	return hostname
}

// boolSettingOr reads a setting that is true or false, with a default for
// when it is not set.
func boolSettingOr(name string, fallback bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	on, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s is %q; set it to true or false", name, value)
	}
	return on, nil
}

// diskPathsHint tells how to fix a path in DISK_PATHS that cannot be read on
// goos, in a container or not.
func diskPathsHint(goos string, container bool) string {
	switch {
	case goos == "windows":
		return `list drives or folders that exist, such as C:\,D:\`
	case container:
		return "mount each path read-only in compose.yaml"
	default:
		return "list folders that exist, such as /,/mnt/usb"
	}
}

// allowedHosts returns the entries of ALLOWED_HOSTS that are names or IP
// addresses. Each other one, such as http://pi.lan, is left out with a
// warning instead of stopping the start, so an install that has one keeps
// running after an update rather than restarting over and over in Docker or
// failing to start as a Windows service.
func allowedHosts() []string {
	valid, invalid := server.SplitAllowedHosts(listSetting("ALLOWED_HOSTS"))
	for _, entry := range invalid {
		slog.Warn("an entry of ALLOWED_HOSTS is not a name or IP address and is left out; give the name alone, such as pi.lan, without http:// or a path, and a name with letters such as ü in the xn-- form the browser sends, such as xn--kche-0ra.lan for küche.lan", "entry", entry)
	}
	return valid
}

// diskPaths returns the paths from DISK_PATHS, each once. When it is not set
// it returns none, so the disks of the machine are found at each reading, or
// / in a container, where HOST_PROC is set: there the host's other disks are
// only seen when they are mounted, and then listed in DISK_PATHS.
func diskPaths() []string {
	var paths []string
	for _, path := range listSetting("DISK_PATHS") {
		if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 && os.Getenv("HOST_PROC") != "" {
		return []string{"/"}
	}
	return paths
}

// listSetting reads a comma-separated setting, without blank entries.
func listSetting(name string) []string {
	var values []string
	for _, value := range strings.Split(os.Getenv(name), ",") {
		if value = strings.TrimSpace(value); value != "" {
			values = append(values, value)
		}
	}
	return values
}

// pagePort returns the port the page is reachable on from the network, which
// a hub tells the devices it collects from: PUBLIC_PORT, or the port of
// LISTEN_ADDR. They differ in Docker, where the host's port is mapped to the
// container's 9393.
func pagePort(listenAddr string) (string, error) {
	value := strings.TrimSpace(os.Getenv("PUBLIC_PORT"))
	if value == "" {
		_, port, err := net.SplitHostPort(listenAddr)
		if err != nil {
			return "", fmt.Errorf("LISTEN_ADDR is %q; set it to an address and port such as :9393", listenAddr)
		}
		return port, nil
	}
	if port, err := strconv.Atoi(value); err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("PUBLIC_PORT is %q; set it to a port from 1 to 65535", value)
	}
	return value, nil
}

// intSettingOr reads a setting that is a whole number from 1 to most, with a
// default for when it is not set; unit, such as " of days", names what it counts.
func intSettingOr(name string, fallback, most int, unit string) (int, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > most {
		return 0, fmt.Errorf("%s is %q; set it to a whole number%s from 1 to %d", name, value, unit, most)
	}
	return n, nil
}

// phoneRetentionDays reads PHONE_RETENTION_DAYS: how many days to keep where
// the phones were and their Wi-Fi, from 1 to 36500, or 0 to keep them for
// good, as when it is empty.
func phoneRetentionDays() (int, error) {
	value := strings.TrimSpace(os.Getenv("PHONE_RETENTION_DAYS"))
	if value == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 || n > 36500 {
		return 0, fmt.Errorf("PHONE_RETENTION_DAYS is %q; set it to a whole number of days from 1 to 36500, or leave it empty or 0 to keep them for good", value)
	}
	return n, nil
}

// ownPhone is the phone part of this device, from HUB_OWN_PHONE: the Android
// hub app records its own device as a phone too, which the hub pairs at
// every start (see hub.KeepPhone). Its Name is empty when the setting is.
type ownPhone struct {
	Name, Code string
}

// ownPhoneSetting reads HUB_OWN_PHONE, name=pairing code, such as
// Old Pixel=7KQM-X2RP.
func ownPhoneSetting() (ownPhone, error) {
	value := strings.TrimSpace(os.Getenv("HUB_OWN_PHONE"))
	if value == "" {
		return ownPhone{}, nil
	}
	name, code, ok := strings.Cut(value, "=")
	name, code = strings.TrimSpace(name), strings.TrimSpace(code)
	if !ok || name == "" || code == "" {
		return ownPhone{}, fmt.Errorf("HUB_OWN_PHONE is %q; set it to the phone's name and pairing code, such as Old Pixel=7KQM-X2RP, or leave it empty", value)
	}
	return ownPhone{Name: name, Code: code}, nil
}

// internetCheckSetting reads INTERNET_CHECK: empty or true checks the
// internet connection with metrics.DefaultInternetTargets, which a hub may
// replace, false not at all (nil), and a list of host:port entries with
// those targets, which are fixed: a hub's do not replace them.
func internetCheckSetting() (targets []string, fixed bool, err error) {
	value := strings.TrimSpace(os.Getenv("INTERNET_CHECK"))
	if value == "" {
		return metrics.DefaultInternetTargets, false, nil
	}
	if on, err := strconv.ParseBool(value); err == nil {
		if on {
			return metrics.DefaultInternetTargets, false, nil
		}
		return nil, false, nil
	}
	targets, err = metrics.ParseInternetTargets(value)
	if err != nil {
		return nil, false, fmt.Errorf("check INTERNET_CHECK, which is true, false or a list of host:port targets: %w", err)
	}
	return targets, true, nil
}
