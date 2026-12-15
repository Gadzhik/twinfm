// Package vms lists virtual machines and WSL distributions and starts or
// stops them: Hyper-V and WSL on Windows, VirtualBox where VBoxManage is,
// libvirt (virsh), Incus and LXD on Linux; Multipass, Vagrant and Podman's
// machines where they are installed (more.go).
package vms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"os/user"
	"sort"
	"strings"
	"unicode/utf16"
)

// Kinds.
const (
	HyperV  = "Hyper-V"
	WSL     = "WSL"
	VBox    = "VirtualBox"
	Libvirt = "libvirt"
	Incus   = "Incus"
	LXD     = "LXD"
)

// Bin is the command of an Incus or LXD instance's kind.
func Bin(kind string) string {
	if kind == LXD {
		return "lxc"
	}
	return "incus"
}

// VM is a virtual machine or a WSL distribution.
type VM struct {
	Kind    string
	Name    string
	State   string // Running, Stopped, Saved, Paused…
	Info    string // WSL version, memory, uptime
	Default bool   // the default WSL distribution
	URI     string // libvirt: the connection (qemu:///system or qemu:///session)
	ID      string // VirtualBox: the machine's UUID (names may repeat)
}

// Key tells the machine apart from others of the same name.
func (v VM) Key() string { return v.Kind + "/" + v.URI + "/" + v.ID + "/" + v.Name }

// Running tells whether it runs.
func (v VM) Running() bool { return strings.EqualFold(v.State, "running") }

// Runner runs a command and returns its output; tests replace it.
var Runner = func(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	hide(cmd)
	out, err := cmd.Output()
	if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
		return out, fmt.Errorf("%s: %s", name, strings.TrimSpace(string(ee.Stderr)))
	}
	return out, err
}

// Have tells whether a program is on PATH (tests replace it).
var Have = func(name string) bool { _, err := exec.LookPath(name); return err == nil }

// List lists what the system has; errs tells the kinds that could not be
// listed (Hyper-V without administrator rights, for one).
func List(ctx context.Context) (list []VM, errs map[string]error) {
	errs = map[string]error{}
	add := func(kind string, vs []VM, err error) {
		if err != nil {
			errs[kind] = err
		}
		list = append(list, vs...)
	}
	if windows {
		if Have("wsl.exe") {
			out, err := Runner(ctx, "wsl.exe", "-l", "-v")
			if err == nil || len(out) > 0 {
				add(WSL, ParseWSL(out), nil)
			} else {
				add(WSL, nil, err)
			}
		}
		if hyperVPresent() {
			out, err := Runner(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", hyperVList)
			if err != nil {
				add(HyperV, nil, errHyperV(err))
			} else {
				vs, err := ParseHyperV(out)
				add(HyperV, vs, err)
			}
		}
	}
	if Have("VBoxManage") {
		vs, err := listVBox(ctx)
		add(VBox, vs, err)
	}
	if !windows && Have("virsh") {
		vs, err := listLibvirt(ctx)
		add(Libvirt, vs, err)
	}
	if !windows {
		for _, kind := range []string{Incus, LXD} {
			if !Have(Bin(kind)) {
				continue
			}
			out, err := Runner(ctx, Bin(kind), "list", "--format", "json")
			if err != nil {
				add(kind, nil, err)
				continue
			}
			vs, err := ParseIncus(kind, out)
			add(kind, vs, err)
		}
	}
	listMore(ctx, add)
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Kind != list[j].Kind {
			return list[i].Kind < list[j].Kind
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	return list, errs
}

// Looked says where List looks on this system, one line each, and which
// of those programs are not installed (for the AI: "none found" means
// these were asked).
func Looked() []string {
	var out []string
	note := func(what, bin, cmd string) {
		if Have(bin) {
			out = append(out, what+": listed with "+cmd)
		} else {
			out = append(out, what+": not installed ("+bin+" not found)")
		}
	}
	if windows {
		note(WSL, "wsl.exe", "`wsl -l -v`")
		if hyperVPresent() {
			out = append(out, HyperV+": listed with PowerShell's Get-VM")
		} else {
			out = append(out, HyperV+": not enabled")
		}
	}
	note(VBox, "VBoxManage", "`VBoxManage list vms` and `VBoxManage list runningvms`")
	if !windows {
		note(Libvirt, "virsh", "`virsh -c qemu:///session list --all` and `virsh -c qemu:///system list --all` (stopped machines included)")
		note(Incus, Bin(Incus), "`incus list` (stopped instances included)")
		note(LXD, Bin(LXD), "`lxc list` (stopped instances included)")
	}
	lookedMore(note)
	return out
}

// ErrNeedsAdmin is Hyper-V refusing a user without the rights.
var ErrNeedsAdmin = errors.New("machines are listed only for administrators and the Hyper-V Administrators group")

func errHyperV(err error) error {
	s := strings.ToLower(err.Error())
	if strings.Contains(s, "permission") || strings.Contains(s, "authorization") || strings.Contains(s, "access") {
		return ErrNeedsAdmin
	}
	return err
}

// hyperVList is the PowerShell that lists Hyper-V machines as JSON.
const hyperVList = `$ErrorActionPreference = 'Stop'; @(Get-VM | Select-Object Name,@{n='State';e={[string]$_.State}},@{n='MemoryMB';e={[int]($_.MemoryAssigned/1MB)}},@{n='Uptime';e={[string]$_.Uptime}}) | ConvertTo-Json -Compress`

// ParseHyperV reads hyperVList's output.
func ParseHyperV(b []byte) ([]VM, error) {
	s := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
	if s == "" {
		return nil, nil
	}
	if !strings.HasPrefix(s, "[") {
		s = "[" + s + "]"
	}
	var raw []struct {
		Name     string
		State    string
		MemoryMB int
		Uptime   string
	}
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return nil, fmt.Errorf("Hyper-V list: %w", err)
	}
	var out []VM
	for _, r := range raw {
		v := VM{Kind: HyperV, Name: r.Name, State: r.State}
		if r.MemoryMB > 0 {
			v.Info = fmt.Sprintf("%d MB", r.MemoryMB)
			if r.Uptime != "" && !strings.HasPrefix(r.Uptime, "00:00:00") {
				v.Info += ", up " + strings.SplitN(r.Uptime, ".", 2)[0]
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// decodeUTF16 reads wsl.exe's UTF-16LE output (or plain text).
func decodeUTF16(b []byte) string {
	if len(b) >= 2 && (b[1] == 0 || (b[0] == 0xff && b[1] == 0xfe)) {
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
		return strings.TrimPrefix(string(utf16.Decode(u)), "\ufeff")
	}
	return string(b)
}

// ParseWSL reads `wsl -l -v`.
func ParseWSL(b []byte) []VM {
	var out []VM
	for i, line := range strings.Split(decodeUTF16(b), "\n") {
		line = strings.TrimRight(line, "\r\x00 ")
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		def := strings.HasPrefix(strings.TrimSpace(line), "*")
		f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "*"))
		if len(f) < 3 {
			continue
		}
		n := len(f)
		out = append(out, VM{Kind: WSL, Name: strings.Join(f[:n-2], " "), State: f[n-2], Info: "WSL " + f[n-1], Default: def})
	}
	return out
}

// ParseVBox reads `VBoxManage list vms` and `list runningvms`: lines
// "name" {uuid}.
func ParseVBox(all, running string) []VM {
	parse := func(line string) (string, string) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, `"`) {
			return "", ""
		}
		if i := strings.LastIndex(line, `" {`); i > 0 {
			return line[1:i], strings.TrimSuffix(line[i+3:], "}")
		}
		return "", ""
	}
	on := map[string]bool{}
	for _, l := range strings.Split(running, "\n") {
		if n, id := parse(l); n != "" {
			on[id+"/"+n] = true
		}
	}
	var out []VM
	for _, l := range strings.Split(all, "\n") {
		if n, id := parse(l); n != "" {
			st := "Stopped"
			if on[id+"/"+n] {
				st = "Running"
			}
			out = append(out, VM{Kind: VBox, Name: n, ID: id, State: st})
		}
	}
	return out
}

// listVBox lists VirtualBox's machines with their state (saved and
// paused too), memory and guest system from showvminfo.
func listVBox(ctx context.Context) ([]VM, error) {
	all, err := Runner(ctx, "VBoxManage", "list", "vms")
	if err != nil {
		return nil, vboxErr(err)
	}
	run, _ := Runner(ctx, "VBoxManage", "list", "runningvms")
	vs := ParseVBox(string(all), string(run))
	for i, v := range vs {
		ref := v.ID
		if ref == "" {
			ref = v.Name
		}
		if b, err := Runner(ctx, "VBoxManage", "showvminfo", ref, "--machinereadable"); err == nil {
			vs[i] = ParseVBoxInfo(string(b), v)
		}
	}
	return vs, nil
}

// ParseVBoxInfo reads `VBoxManage showvminfo --machinereadable` (key=value
// lines) into v: the state, the memory and the guest system.
func ParseVBoxInfo(s string, v VM) VM {
	kv := map[string]string{}
	for _, l := range strings.Split(s, "\n") {
		k, val, ok := strings.Cut(strings.TrimSpace(l), "=")
		if ok {
			kv[strings.Trim(k, `"`)] = strings.Trim(val, `"`)
		}
	}
	switch st := kv["VMState"]; st {
	case "":
	case "poweroff":
		v.State = "Stopped"
	case "aborted":
		v.State = "Aborted"
	case "saved", "aborted-saved":
		v.State = "Saved"
	default: // running, paused, starting, saving…
		v.State = strings.ToUpper(st[:1]) + st[1:]
	}
	var info []string
	if m := kv["memory"]; m != "" {
		info = append(info, m+" MB")
	}
	if o := kv["ostype"]; o != "" {
		info = append(info, o)
	}
	v.Info = strings.Join(info, " · ")
	return v
}

// ErrVBoxDriver and ErrVBoxKVM are VirtualBox failing to start a machine
// on Linux: its kernel module is not loaded, or KVM (QEMU, libvirt) holds
// the processor's virtualization.
var (
	ErrVBoxDriver = errors.New("VirtualBox's kernel driver is not loaded: sudo modprobe vboxdrv (it comes with the virtualbox-host-modules or virtualbox-host-dkms package; after a kernel update reboot or rebuild it)")
	ErrVBoxKVM    = errors.New("KVM holds the processor's virtualization (QEMU, libvirt, GNOME Boxes): VirtualBox cannot start a machine at the same time; stop the KVM machines and unload kvm_intel or kvm_amd (sudo modprobe -r kvm_intel), or boot with kvm.enable_virt_at_load=0")
	ErrVBoxSaved  = errors.New("the machine is saved: start it (Ctrl+S) to restore it, then stop it")
)

// vboxErr names VirtualBox's usual failures on Linux.
func vboxErr(err error) error {
	if err == nil {
		return nil
	}
	s := err.Error()
	switch {
	case strings.Contains(s, "VERR_VM_DRIVER_NOT_INSTALLED") || strings.Contains(s, "VERR_VM_DRIVER_NOT_ACCESSIBLE") ||
		strings.Contains(s, "Kernel driver not installed") || strings.Contains(s, "vboxdrv"):
		return fmt.Errorf("%w (%s)", ErrVBoxDriver, s)
	case strings.Contains(s, "VERR_VMX_IN_VMX_ROOT_MODE") || strings.Contains(s, "VERR_SVM_IN_USE"):
		return fmt.Errorf("%w (%s)", ErrVBoxKVM, s)
	}
	return err
}

// libvirt's connections: the system's machines (virt-manager's) and the
// user's own (GNOME Boxes').
const (
	LibvirtSystem  = "qemu:///system"
	LibvirtSession = "qemu:///session"
)

// InGroup tells whether the user is in a group (tests replace it).
var InGroup = func(name string) bool {
	u, err := user.Current()
	if err != nil {
		return false
	}
	if u.Uid == "0" {
		return true
	}
	g, err := user.LookupGroup(name)
	if err != nil {
		return false
	}
	ids, _ := u.GroupIds()
	for _, id := range ids {
		if id == g.Gid {
			return true
		}
	}
	return false
}

// ErrNotInLibvirtGroup says why the system's machines are started and
// stopped only with the administrator's password.
var ErrNotInLibvirtGroup = errors.New("you are not in the libvirt group: the system's machines are listed read-only and starting or stopping them asks for the administrator's password (sudo usermod -aG libvirt $USER, then log in again, to manage them freely)")

// listLibvirt lists the machines of both connections. Without the libvirt
// group the system's are read through libvirt's read-only socket, which
// asks for no password.
func listLibvirt(ctx context.Context) ([]VM, error) {
	var out []VM
	var errs []error
	sess, err := Runner(ctx, "virsh", "-c", LibvirtSession, "list", "--all")
	if err != nil && !noDaemon(err) {
		errs = append(errs, fmt.Errorf("%s: %w", LibvirtSession, err))
	}
	for _, v := range ParseVirsh(string(sess)) {
		v.URI, v.Info = LibvirtSession, "session"
		out = append(out, v)
	}
	group := InGroup("libvirt")
	args := []string{"-c", LibvirtSystem, "list", "--all"}
	if !group {
		args = append([]string{"-r"}, args...)
	}
	sys, err := Runner(ctx, "virsh", args...)
	if err != nil && !noDaemon(err) {
		errs = append(errs, fmt.Errorf("%s: %w", LibvirtSystem, err))
	}
	n := 0
	for _, v := range ParseVirsh(string(sys)) {
		v.URI, v.Info = LibvirtSystem, "system"
		out = append(out, v)
		n++
	}
	if n > 0 && !group {
		errs = append(errs, ErrNotInLibvirtGroup)
	}
	return out, errors.Join(errs...)
}

// noDaemon tells an error of a libvirt daemon that is not there (not
// installed or not started): nothing to list, nothing to say.
func noDaemon(err error) bool {
	s := err.Error()
	return strings.Contains(s, "No such file or directory") || strings.Contains(s, "Connection refused")
}

// ParseVirsh reads `virsh list --all`.
func ParseVirsh(s string) []VM {
	var out []VM
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || f[0] == "Id" || strings.HasPrefix(f[0], "---") {
			continue
		}
		st := strings.Join(f[2:], " ")
		switch st {
		case "running":
			st = "Running"
		case "shut off":
			st = "Stopped"
		case "paused":
			st = "Paused"
		}
		out = append(out, VM{Kind: Libvirt, Name: f[1], State: st})
	}
	return out
}

// ParseIncus reads `incus list --format json` (or LXD's `lxc list`).
func ParseIncus(kind string, b []byte) ([]VM, error) {
	var raw []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
		Type   string `json:"type"`
		State  *struct {
			Memory struct {
				Usage int64 `json:"usage"`
			} `json:"memory"`
		} `json:"state"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("%s list: %w", kind, err)
	}
	var out []VM
	for _, r := range raw {
		v := VM{Kind: kind, Name: r.Name, State: r.Status, Info: "container"}
		if r.Type == "virtual-machine" {
			v.Info = "VM"
		}
		if strings.EqualFold(v.State, "frozen") {
			v.State = "Paused"
		}
		if r.State != nil && r.State.Memory.Usage > 0 {
			v.Info += fmt.Sprintf(", %d MB", r.State.Memory.Usage>>20)
		}
		out = append(out, v)
	}
	return out, nil
}

// IsInstance tells an Incus or LXD instance, whose files and shell are
// reached through incus exec.
func IsInstance(kind string) bool { return kind == Incus || kind == LXD }

// psQuote is s as a PowerShell single-quoted string.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// Do starts, stops ("stop": a clean shutdown; WSL: terminate), turns off
// ("poweroff": at once, like pulling the plug, for a guest that does not
// shut down) or saves a machine. Hyper-V asks Windows for the administrator (UAC).
func Do(ctx context.Context, v VM, verb string) error {
	if err, ok := doMore(ctx, v, verb); ok {
		return err
	}
	switch v.Kind {
	case WSL:
		switch verb {
		case "start":
			_, err := Runner(ctx, "wsl.exe", "-d", v.Name, "--exec", "true")
			return err
		case "stop", "poweroff":
			_, err := Runner(ctx, "wsl.exe", "--terminate", v.Name)
			return err
		}
	case HyperV:
		n := psQuote(v.Name)
		switch verb {
		case "start":
			return elevated(ctx, "Start-VM -Name "+n)
		case "stop":
			return elevated(ctx, "Stop-VM -Name "+n)
		case "poweroff":
			return elevated(ctx, "Stop-VM -TurnOff -Name "+n)
		case "save":
			return elevated(ctx, "Save-VM -Name "+n)
		}
	case VBox:
		ref := v.ID
		if ref == "" {
			ref = v.Name
		}
		st := strings.ToLower(v.State)
		switch verb {
		case "start":
			if st == "paused" {
				_, err := Runner(ctx, "VBoxManage", "controlvm", ref, "resume")
				return vboxErr(err)
			}
			_, err := Runner(ctx, "VBoxManage", "startvm", ref, "--type", "gui")
			return vboxErr(err)
		case "stop":
			if st == "saved" {
				return ErrVBoxSaved
			}
			if st == "paused" { // a paused guest does not hear the power button
				if _, err := Runner(ctx, "VBoxManage", "controlvm", ref, "resume"); err != nil {
					return vboxErr(err)
				}
			}
			_, err := Runner(ctx, "VBoxManage", "controlvm", ref, "acpipowerbutton")
			return vboxErr(err)
		case "save":
			_, err := Runner(ctx, "VBoxManage", "controlvm", ref, "savestate")
			return vboxErr(err)
		case "poweroff":
			_, err := Runner(ctx, "VBoxManage", "controlvm", ref, "poweroff")
			return vboxErr(err)
		}
	case Incus, LXD:
		switch verb {
		case "start", "stop":
			_, err := Runner(ctx, Bin(v.Kind), verb, v.Name)
			return err
		case "poweroff":
			_, err := Runner(ctx, Bin(v.Kind), "stop", "--force", v.Name)
			return err
		}
	case Libvirt:
		cmd := map[string]string{"start": "start", "stop": "shutdown", "save": "managedsave", "poweroff": "destroy"}[verb]
		if cmd == "" {
			break
		}
		args := []string{"virsh", cmd, v.Name}
		if v.URI != "" {
			args = []string{"virsh", "-c", v.URI, cmd, v.Name}
		}
		if v.URI == LibvirtSystem && !InGroup("libvirt") {
			// the desktop's password dialog (polkit), as for systemctl;
			// without a polkit agent pkexec fails at once
			args = append([]string{"pkexec"}, args...)
		}
		_, err := Runner(ctx, args[0], args[1:]...)
		return err
	}
	return fmt.Errorf("%s: %s is not possible for %s", v.Name, verb, v.Kind)
}

// CanSave tells whether the kind keeps the machine's state on "save".
func CanSave(kind string) bool { return kind != WSL && kind != PodmanM && !IsInstance(kind) }
