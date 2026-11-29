package metrics

import (
	"context"
	"reflect"
	"testing"
)

func TestParseMountinfoDisksFindsEachDiskOnce(t *testing.T) {
	text := `22 1 179:2 / / rw,noatime shared:1 - ext4 /dev/mmcblk0p2 rw
23 22 0:5 / /dev rw shared:2 - devtmpfs udev rw
24 22 179:1 / /boot/firmware rw shared:3 - vfat /dev/mmcblk0p1 rw
25 22 0:22 / /proc rw shared:4 - proc proc rw
26 22 7:0 / /snap/core/1 ro shared:5 - squashfs /dev/loop0 ro
27 22 8:1 / /mnt/usb\040disk rw shared:6 - ext4 /dev/sda1 rw
28 22 8:1 /backup /srv/backup rw shared:7 - ext4 /dev/sda1 rw
29 22 0:40 / /mnt/nas rw shared:8 - nfs4 nas:/share rw
30 22 253:0 / /home rw shared:9 - ext4 /dev/mapper/vg-home rw
32 22 8:16 / /var/lib/kubelet/pods/x/volumes/pv rw shared:11 - ext4 /dev/sdb rw
33 22 8:32 / /run/media/usb rw shared:12 - ext4 /dev/sdc rw
34 22 11:0 / /media/pi/DVD ro shared:13 - udf /dev/sr0 ro
35 22 11:1 / /media/pi/CD ro shared:14 - iso9660 /dev/sr1 ro
36 22 8:48 / /mnt/image ro shared:15 - squashfs /dev/sdd ro
31 22 179:2 /var/lib/docker /var/lib/docker rw shared:10 - ext4 /dev/mmcblk0p2 rw
`
	want := []string{"/", "/mnt/usb disk", "/home", "/run/media/usb"}
	if got := parseMountinfoDisks(text); !reflect.DeepEqual(got, want) {
		t.Errorf("parseMountinfoDisks() = %q, want %q", got, want)
	}
	if got := parseMountinfoDisks(""); !reflect.DeepEqual(got, []string{"/"}) {
		t.Errorf("parseMountinfoDisks(\"\") = %q, want [/]", got)
	}
}

func TestCollectWithoutDiskPathsReadsTheLocalDisks(t *testing.T) {
	collector, err := NewCollector(context.Background(), nil)
	if err != nil {
		t.Fatalf("NewCollector() error = %v", err)
	}
	snapshot, err := collector.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if len(snapshot.Disks) == 0 {
		t.Errorf("Disks = %v, want at least the system disk", snapshot.Disks)
	}
}
