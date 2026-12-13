package ui

import (
	"errors"
	"strings"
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
