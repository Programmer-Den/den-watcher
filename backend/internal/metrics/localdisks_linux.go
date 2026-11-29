package metrics

import "github.com/Programmer-Den/den-watcher/backend/internal/sysfile"

// localDisks returns / and the mount point of each other disk of this
// machine, read from the mounts den-watcher sees.
func localDisks() []string {
	return parseMountinfoDisks(sysfile.Text("/proc/self/mountinfo"))
}
