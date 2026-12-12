package ui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"twinfm/internal/containers"
	"twinfm/internal/containers/containerstest"
	"twinfm/internal/vfs"
	"twinfm/internal/vms"
)

// Ctrl+O on an Incus instance shows its files next to the list, and
// incus://name/path typed in the address bar opens them too.
func TestIncusFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake instance runs sh and stat")
	}
	dir := t.TempDir()
	t.Setenv("FAKE_DOCKER_DIR", dir)
	if err := containerstest.Setup(dir, []containerstest.Ctr{{ID: "aaa111", Name: "web", State: "running"}}); err != nil {
		t.Fatal(err)
	}
	root := containerstest.Root(dir, "web")
	os.MkdirAll(filepath.Join(root, "etc", "app"), 0o755)
	os.WriteFile(filepath.Join(root, "etc", "app", "app.conf"), []byte("port=80\n"), 0o644)
	exe, _ := os.Executable()
	oldF, oldL := instanceFiles, vmList
	defer func() { instanceFiles, vmList = oldF, oldL }()
	instanceFiles = func(kind, name string) vfs.FS { return containers.InstanceFiles(exe, "incus", name) }
	vmList = func(context.Context) ([]vms.VM, map[string]error) {
		return []vms.VM{{Kind: vms.Incus, Name: "web", State: "Running", Info: "container"}, {Kind: vms.Incus, Name: "off", State: "Stopped"}}, nil
	}
	a := duApp(t, t.TempDir())
	var v *vmView
	uiDoWait(func() { v = a.showVMs() })
	waitFor(t, func() bool {
		var n int
		uiDoWait(func() { n = len(v.items) })
		return n == 2
	})
	uiDoWait(func() {
		for i, m := range v.items {
			if m.Name == "web" {
				v.cur = i
			}
		}
		v.files()
	})
	other := v.frame.panel.other()
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			tb := other.tab()
			ok = tb.fs.ID() == "incus://web" && tb.path == "/" && len(tb.items) > 0
		})
		return ok
	})
	uiDoWait(func() { v.frame.Close() })
	p := a.panels[0]
	uiDoWait(func() { a.navigateAddress(p, "incus://web/etc/app/app.conf") })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = p.tab().fs.ID() == "incus://web" && p.tab().path == "/etc/app" })
		return ok
	})
}
