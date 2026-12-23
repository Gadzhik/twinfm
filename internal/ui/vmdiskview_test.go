package ui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/vmdisk"
)

func panelItems(p *Panel) string {
	var n []string
	uiDoWait(func() {
		for _, e := range p.tab().items {
			n = append(n, e.Name)
		}
	})
	return strings.Join(n, ",")
}

func TestDiskImage(t *testing.T) {
	if _, err := exec.LookPath("mkfs.ext4"); err != nil {
		t.Skip("no mkfs.ext4")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	os.MkdirAll(filepath.Join(src, "etc"), 0o755)
	os.WriteFile(filepath.Join(src, "etc", "hostname"), []byte("made-up-host\n"), 0o644)
	img := filepath.Join(dir, "vm.img")
	if out, err := exec.Command("truncate", "-s", "16M", img).CombinedOutput(); err != nil {
		t.Skip(string(out))
	}
	if out, err := exec.Command("mkfs.ext4", "-q", "-F", "-d", src, img).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "vm.img")
	uiDoWait(func() { app.panels[0].rowActivated(app.panels[0].tab().cursor) })
	waitFor(t, func() bool { return strings.Contains(panelItems(app.panels[0]), "1 ext4") })
	cursorOn(t, app.panels[0], "1 ext4")
	uiDoWait(func() { app.panels[0].rowActivated(app.panels[0].tab().cursor) })
	waitFor(t, func() bool { return panelItems(app.panels[0]) == "..,etc" })
	var d *vmdisk.Disk
	uiDoWait(func() { d, _ = app.panels[0].tab().fs.(*vmdisk.Disk) })
	if d == nil || !d.ReadOnly() {
		t.Fatal("not the disk")
	}
	// a second tab, then closing the one on the disk closes the disk
	uiDoWait(func() {
		p := app.panels[0]
		p.newTabAt(app.local, dir, nil)
		p.closeTab(0)
	})
	app.disks.mu.Lock()
	n := len(app.disks.m)
	app.disks.mu.Unlock()
	if n != 0 {
		t.Error("the disk is still open")
	}
}

func TestDiskErr(t *testing.T) {
	if e := diskErr(&vmdisk.UnsupportedError{FS: "xfs"}); e.Error() != "xfs is not read here: ext2/3/4, NTFS and FAT32 are." {
		t.Error(e)
	}
	if e := diskErr(&vmdisk.UnsupportedError{FS: "luks"}); !strings.Contains(e.Error(), "encrypted (luks)") {
		t.Error(e)
	}
	if e := diskErr(fmt.Errorf("/1 ntfs: %w", &vmdisk.DamagedError{FS: "ntfs", Err: errors.New("Fixup error with MFT 4294967295")})); !strings.HasPrefix(e.Error(), "The NTFS file system on this partition cannot be read: it is damaged") {
		t.Error(e)
	}
}
