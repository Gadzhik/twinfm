// Package devicestest is a fake lsblk and udisksctl for tests, run as the
// test binary itself. The devices live in $FAKE_DEVICES_DIR/state.json;
// mounting makes a folder under $FAKE_DEVICES_DIR/media.
package devicestest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Dev is a fake block device, in lsblk's JSON form.
type Dev struct {
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	Type        string   `json:"type"`
	Size        int64    `json:"size"`
	Fstype      *string  `json:"fstype"`
	Label       *string  `json:"label"`
	Mountpoints []string `json:"mountpoints"`
	Rm          bool     `json:"rm"`
	Hotplug     bool     `json:"hotplug"`
	Model       *string  `json:"model"`
	Tran        *string  `json:"tran"`
	Children    []Dev    `json:"children,omitempty"`
}

// S makes a *string.
func S(s string) *string { return &s }

// Setup writes the devices.
func Setup(dir string, ds []Dev) error {
	b, _ := json.Marshal(ds)
	return os.WriteFile(filepath.Join(dir, "state.json"), b, 0o644)
}

// Calls returns the commands run so far, spaces as "_".
func Calls(dir string) []string {
	b, _ := os.ReadFile(filepath.Join(dir, "calls"))
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(b)), " ", "_"))
}

// Install copies the test binary into dir as lsblk and udisksctl.
func Install(dir string) (lsblk, udisksctl string, err error) {
	exe, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		return "", "", err
	}
	ext := filepath.Ext(exe)
	lsblk, udisksctl = filepath.Join(dir, "lsblk"+ext), filepath.Join(dir, "udisksctl"+ext)
	for _, p := range []string{lsblk, udisksctl} {
		if err := os.WriteFile(p, b, 0o755); err != nil {
			return "", "", err
		}
	}
	return lsblk, udisksctl, nil
}

// Main answers as lsblk or udisksctl and exits; false when not a fake.
func Main(args []string) bool {
	dir := os.Getenv("FAKE_DEVICES_DIR")
	as := strings.TrimSuffix(filepath.Base(os.Args[0]), filepath.Ext(os.Args[0]))
	if dir == "" || (as != "lsblk" && as != "udisksctl") {
		return false
	}
	f, _ := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	fmt.Fprintln(f, as+" "+strings.Join(args, " "))
	f.Close()
	var ds []Dev
	b, _ := os.ReadFile(filepath.Join(dir, "state.json"))
	json.Unmarshal(b, &ds)
	if as == "lsblk" {
		out, _ := json.Marshal(map[string]any{"blockdevices": ds})
		os.Stdout.Write(out)
		os.Exit(0)
	}
	dev := ""
	for i, a := range args {
		if a == "-b" && i+1 < len(args) {
			dev = args[i+1]
		}
	}
	var find func(ds []Dev) *Dev
	find = func(ds []Dev) *Dev {
		for i := range ds {
			if ds[i].Path == dev {
				return &ds[i]
			}
			if d := find(ds[i].Children); d != nil {
				return d
			}
		}
		return nil
	}
	d := find(ds)
	fail := func(msg string) {
		fmt.Fprintf(os.Stderr, "Error %s %s: GDBus.Error:org.freedesktop.UDisks2.Error.Failed: %s\n", args[0], dev, msg)
		os.Exit(1)
	}
	if d == nil {
		fail("Object not found")
	}
	switch args[0] {
	case "mount":
		if len(d.Mountpoints) > 0 {
			fail("Device " + dev + " is already mounted")
		}
		name := d.Name
		if d.Label != nil {
			name = *d.Label
		}
		mp := filepath.Join(dir, "media", name)
		os.MkdirAll(mp, 0o755)
		os.WriteFile(filepath.Join(mp, "on-the-stick.txt"), []byte("hello"), 0o644)
		d.Mountpoints = []string{mp}
		fmt.Printf("Mounted %s at %s\n", dev, mp)
	case "unmount":
		if len(d.Mountpoints) == 0 {
			fail("Device " + dev + " is not mounted")
		}
		d.Mountpoints = nil
		fmt.Printf("Unmounted %s.\n", dev)
	case "power-off":
		for i := range ds {
			if ds[i].Path == dev {
				ds = append(ds[:i], ds[i+1:]...)
				break
			}
		}
	default:
		fail("unknown verb")
	}
	b, _ = json.Marshal(ds)
	os.WriteFile(filepath.Join(dir, "state.json"), b, 0o644)
	os.Exit(0)
	return true
}
