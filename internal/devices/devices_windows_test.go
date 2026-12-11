package devices

import (
	"context"
	"strings"
	"testing"
)

// Windows lists its disks and drive letters itself: the system drive is
// there, mounted, under its disk, with its file system and free space.
func TestListWindows(t *testing.T) {
	if !Have() || CanMount() {
		t.Fatal("Windows: Have, and no mounting by hand")
	}
	list, err := List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sys := windowsDrive()
	for i, d := range list {
		if !strings.EqualFold(d.MountPoint(), sys) {
			continue
		}
		if d.FSType == "" || d.Size <= 0 || d.Free <= 0 || d.Free > d.Size || d.Removable {
			t.Errorf("system drive %+v", d)
		}
		if d.Depth == 1 { // on a disk (not on some virtual machines' drivers)
			disk := -1
			for j := i - 1; j >= 0; j-- {
				if list[j].Depth == 0 {
					disk = j
					break
				}
			}
			if disk < 0 || list[disk].Type != "disk" || list[disk].Path != d.Disk {
				t.Errorf("%s not under its disk %s: %+v", sys, d.Disk, list)
			}
		}
		if _, err := Mount(context.Background(), d.Path); err == nil {
			t.Error("Mount on Windows")
		}
		return
	}
	t.Fatalf("no %s in %+v", sys, list)
}
