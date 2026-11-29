package metrics

import (
	"slices"
	"strconv"
	"strings"
)

// hiddenMountFolders are the folders below which no disk is found: the boot
// partitions, and the volumes of single containers or pods, such as those of
// Kubernetes.
var hiddenMountFolders = []string{"/boot", "/snap", "/var/snap", "/var/lib/kubelet", "/var/lib/rancher", "/var/lib/k0s"}

// discTypes are the filesystems of CDs, DVDs and disc images, which are
// always full and would set off the disk-full alert.
var discTypes = []string{"iso9660", "udf", "squashfs"}

// parseMountinfoDisks returns the mount points of the filesystems on a disk
// of this machine, from the text of /proc/<pid>/mountinfo: / first, then
// each other one mounted from a device in /dev, once per device, at the
// first place it is mounted. Loop devices, such as snaps, CDs, DVDs and
// disc images, the boot partitions under /boot and what is mounted below
// hiddenMountFolders are left out: they hold no data of their own, are
// always full, or come and go with a container.
func parseMountinfoDisks(text string) []string {
	paths := []string{"/"}
	seen := map[string]bool{}
	for line := range strings.Lines(text) {
		// id parent major:minor root mount-point options ... - type source ...
		fields := strings.Fields(line)
		dash := slices.Index(fields, "-")
		if dash < 5 || dash+2 >= len(fields) {
			continue
		}
		device, path, fsType, source := fields[2], unescapeMountinfo(fields[4]), fields[dash+1], fields[dash+2]
		if path == "/" {
			seen[device] = true
			continue
		}
		if seen[device] || !strings.HasPrefix(source, "/dev/") || strings.HasPrefix(source, "/dev/loop") ||
			strings.HasPrefix(source, "/dev/sr") || slices.Contains(discTypes, fsType) ||
			slices.ContainsFunc(hiddenMountFolders, func(folder string) bool {
				return path == folder || strings.HasPrefix(path, folder+"/")
			}) {
			continue
		}
		seen[device] = true
		paths = append(paths, path)
	}
	return paths
}

// unescapeMountinfo turns the octal escapes of mountinfo, such as \040 for a
// space, back into the characters.
func unescapeMountinfo(text string) string {
	if !strings.Contains(text, `\`) {
		return text
	}
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+4 <= len(text) {
			if n, err := strconv.ParseUint(text[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(text[i])
	}
	return b.String()
}
