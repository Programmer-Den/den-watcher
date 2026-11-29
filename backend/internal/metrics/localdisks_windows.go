package metrics

import (
	"os"

	"golang.org/x/sys/windows"
)

// localDisks returns the root of each fixed drive, such as C:\ and D:\.
// When Windows does not tell, it is the system drive. Network, removable
// and CD drives are left out: a network drive can keep
// the reading waiting, and the others usually hold no disk.
func localDisks() []string {
	system := os.Getenv("SystemDrive") + `\`
	drives, err := windows.GetLogicalDrives()
	if err != nil {
		return []string{system}
	}
	var paths []string
	for i := range 26 {
		if drives&(1<<i) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		name, err := windows.UTF16PtrFromString(root)
		if err == nil && windows.GetDriveType(name) == windows.DRIVE_FIXED {
			paths = append(paths, root)
		}
	}
	if len(paths) == 0 {
		return []string{system}
	}
	return paths
}
