package ui

import (
	"context"
	"errors"
	"fyne.io/fyne/v2"
	"strings"
	"sync"
	"testing"

	"twinfm/internal/vms"
)

// The AI is told what the list is and where TwinFM looked, so an empty
// list is "none found there", not a reason to send the user to virsh.
func TestVMMaterial(t *testing.T) {
	looked := []string{"libvirt: listed with `virsh -c qemu:///session list --all`", "Incus: not installed (incus not found)"}
	m := vmMaterial(nil, nil, looked)
	for _, want := range []string{"TwinFM listed", "list --all", "Incus: not installed", "(none found)"} {
		if !strings.Contains(m, want) {
			t.Errorf("no %q in\n%s", want, m)
		}
	}
	m = vmMaterial([]vms.VM{{Kind: vms.Libvirt, Name: "debian12", State: "running", URI: "qemu:///system"}},
		map[string]error{vms.VBox: errors.New("VBoxManage: failed")}, looked)
	for _, want := range []string{"name=debian12", "state=running", "connection=qemu:///system", "could not list VirtualBox: VBoxManage: failed"} {
		if !strings.Contains(m, want) {
			t.Errorf("no %q in\n%s", want, m)
		}
	}
	if strings.Contains(m, "(none found)") {
		t.Error("none found with a machine")
	}
}

func TestVMStateText(t *testing.T) {
	if got := vmStateText("Running"); got != "Running" { // English: the state as it is, no "vmstate:"
		t.Error(got)
	}
	if got := vmStateText("Weird"); got != "Weird" {
		t.Error(got)
	}
}

// A machine that ignores the power button: Ctrl+S asks for a clean
// shutdown and says what next; Ctrl+S again, the machine still running,
// offers to turn it off at once.
func TestVMPowerOff(t *testing.T) {
	oldL, oldR, oldC := vmList, vms.Runner, vmConfirm
	defer func() { vmList, vms.Runner, vmConfirm = oldL, oldR, oldC }()
	vmList = func(context.Context) ([]vms.VM, map[string]error) {
		return []vms.VM{{Kind: vms.VBox, Name: "lab", ID: "u-1", State: "Running"}}, nil
	}
	var mu sync.Mutex
	var calls, asked []string
	vms.Runner = func(_ context.Context, name string, args ...string) ([]byte, error) {
		mu.Lock()
		calls = append(calls, strings.Join(args, " "))
		mu.Unlock()
		return nil, nil
	}
	vmConfirm = func(_ fyne.Window, title, _, _ string, cb func(bool)) { asked = append(asked, title); cb(true) }
	a := duApp(t, t.TempDir())
	var v *vmView
	uiDoWait(func() { v = a.showVMs() })
	waitFor(t, func() bool {
		n := 0
		uiDoWait(func() { n = len(v.items) })
		return n == 1
	})
	uiDoWait(func() { v.startStop() })
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(calls) == 1 })
	uiDoWait(func() { // the note is in the view's own status line, not under it
		if !strings.Contains(v.status.Text, "lab was asked to shut down") {
			t.Errorf("status %q", v.status.Text)
		}
	})
	uiDoWait(func() { v.connect() }) // Enter on a running one: no second startvm
	uiDoWait(func() {
		if !strings.Contains(v.status.Text, "lab is already running") {
			t.Errorf("status %q", v.status.Text)
		}
	})
	uiDoWait(func() { v.startStop() }) // still listed as running
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(calls) == 2 })
	mu.Lock()
	defer mu.Unlock()
	if calls[0] != "controlvm u-1 acpipowerbutton" || calls[1] != "controlvm u-1 poweroff" {
		t.Errorf("calls %q", calls)
	}
	if len(asked) != 2 || asked[0] != tr("Stop the machine") || asked[1] != tr("Turn the machine off") {
		t.Errorf("asked %q", asked)
	}
}

func TestVMInfoText(t *testing.T) {
	if got := vmInfoText("2048 MB · Ubuntu_64, 12 MB"); got != "2048 "+tr("MB")+" · Ubuntu_64, 12 "+tr("MB") {
		t.Errorf("%q", got)
	}
}
