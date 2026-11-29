//go:build !linux && !windows

package metrics

// localDisks returns /: finding the other disks is not supported on this
// system yet, so they are listed in DISK_PATHS.
func localDisks() []string {
	return []string{"/"}
}
