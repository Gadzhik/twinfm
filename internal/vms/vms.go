// Package vms lists virtual machines and WSL distributions and starts or
// stops them: Hyper-V and WSL on Windows, VirtualBox where VBoxManage is,
// libvirt (virsh) on Linux.
package vms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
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
)

// VM is a virtual machine or a WSL distribution.
type VM struct {
	Kind    string
	Name    string
	State   string // Running, Stopped, Saved, Paused…
	Info    string // WSL version, memory, uptime
	Default bool   // the default WSL distribution
}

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
		all, err := Runner(ctx, "VBoxManage", "list", "vms")
		run, _ := Runner(ctx, "VBoxManage", "list", "runningvms")
		add(VBox, ParseVBox(string(all), string(run)), err)
	}
	if !windows && Have("virsh") {
		out, err := Runner(ctx, "virsh", "list", "--all")
		add(Libvirt, ParseVirsh(string(out)), err)
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Kind != list[j].Kind {
			return list[i].Kind < list[j].Kind
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	return list, errs
}

// ErrNeedsAdmin is Hyper-V refusing a user without the rights.
var ErrNeedsAdmin = errors.New("Hyper-V lists machines only for administrators and the Hyper-V Administrators group")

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

// ParseVBox reads `VBoxManage list vms` and `list runningvms`.
func ParseVBox(all, running string) []VM {
	name := func(line string) string {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, `"`) {
			return ""
		}
		if i := strings.LastIndex(line, `" {`); i > 0 {
			return line[1:i]
		}
		return ""
	}
	on := map[string]bool{}
	for _, l := range strings.Split(running, "\n") {
		if n := name(l); n != "" {
			on[n] = true
		}
	}
	var out []VM
	for _, l := range strings.Split(all, "\n") {
		if n := name(l); n != "" {
			st := "Stopped"
			if on[n] {
				st = "Running"
			}
			out = append(out, VM{Kind: VBox, Name: n, State: st})
		}
	}
	return out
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

// psQuote is s as a PowerShell single-quoted string.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// Do starts, stops ("stop": a clean shutdown; WSL: terminate) or saves a
// machine. Hyper-V asks Windows for the administrator (UAC).
func Do(ctx context.Context, v VM, verb string) error {
	switch v.Kind {
	case WSL:
		switch verb {
		case "start":
			_, err := Runner(ctx, "wsl.exe", "-d", v.Name, "--exec", "true")
			return err
		case "stop":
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
		case "save":
			return elevated(ctx, "Save-VM -Name "+n)
		}
	case VBox:
		switch verb {
		case "start":
			_, err := Runner(ctx, "VBoxManage", "startvm", v.Name, "--type", "gui")
			return err
		case "stop":
			_, err := Runner(ctx, "VBoxManage", "controlvm", v.Name, "acpipowerbutton")
			return err
		case "save":
			_, err := Runner(ctx, "VBoxManage", "controlvm", v.Name, "savestate")
			return err
		}
	case Libvirt:
		switch verb {
		case "start":
			_, err := Runner(ctx, "virsh", "start", v.Name)
			return err
		case "stop":
			_, err := Runner(ctx, "virsh", "shutdown", v.Name)
			return err
		case "save":
			_, err := Runner(ctx, "virsh", "managedsave", v.Name)
			return err
		}
	}
	return fmt.Errorf("%s: %s is not possible for %s", v.Name, verb, v.Kind)
}

// CanSave tells whether the kind keeps the machine's state on "save".
func CanSave(kind string) bool { return kind != WSL }
