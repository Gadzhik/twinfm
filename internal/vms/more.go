package vms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// More kinds: Canonical's Multipass, HashiCorp's Vagrant and Podman's own
// machines (the virtual machine Podman runs containers in on Windows and
// macOS, and on Linux when asked for). The formats are from their sources:
// Multipass 1.17 (json_formatter.cpp), Vagrant 2.4 (global-status,
// ui.rb's machine-readable lines), Podman 6.2 (entities.ListReporter).
const (
	Multipass = "Multipass"
	Vagrant   = "Vagrant"
	PodmanM   = "Podman machine"
)

// ParseMultipass reads `multipass list --format json`:
// {"list":[{"name","state","ipv4":[…],"release"}]}.
func ParseMultipass(b []byte) ([]VM, error) {
	var raw struct {
		List []struct {
			Name    string   `json:"name"`
			State   string   `json:"state"`
			IPv4    []string `json:"ipv4"`
			Release string   `json:"release"`
		} `json:"list"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("Multipass list: %w", err)
	}
	var out []VM
	for _, r := range raw.List {
		var info []string
		if r.Release != "" && r.Release != "Not Available" {
			info = append(info, r.Release)
		}
		if len(r.IPv4) > 0 {
			info = append(info, strings.Join(r.IPv4, ", "))
		}
		out = append(out, VM{Kind: Multipass, Name: r.Name, State: r.State, Info: strings.Join(info, " · ")})
	}
	return out, nil
}

// ParseVagrant reads `vagrant global-status --machine-readable`: lines
// "time,target,type,data" where a comma in data is %!(VAGRANT_COMMA).
// The state is the last one Vagrant noted, not asked of the machine now.
func ParseVagrant(b []byte) []VM {
	byName := map[string]*VM{}
	var order []string
	unq := func(s string) string {
		s = strings.ReplaceAll(s, "%!(VAGRANT_COMMA)", ",")
		return strings.NewReplacer(`\n`, " ", `\r`, "").Replace(s)
	}
	prov, home := map[string]string{}, map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.SplitN(strings.TrimRight(line, "\r"), ",", 4)
		if len(f) < 4 || f[1] == "" {
			continue
		}
		target, typ, data := f[1], f[2], unq(f[3])
		key := target + "\x00" + fmt.Sprint(len(order))
		if typ == "machine-id" {
			// a new entry begins with its id: names repeat across projects
			order = append(order, key)
			byName[key] = &VM{Kind: Vagrant, Name: target, ID: data}
			continue
		}
		if len(order) == 0 {
			continue
		}
		last := order[len(order)-1]
		v := byName[last]
		if v.Name != target {
			continue
		}
		switch typ {
		case "provider-name":
			prov[last] = data
		case "machine-home":
			home[last] = data
		case "state":
			v.State = vagrantState(data)
		}
	}
	var out []VM
	for _, k := range order {
		v := byName[k]
		var info []string
		if p := prov[k]; p != "" {
			info = append(info, p)
		}
		if h := home[k]; h != "" {
			info = append(info, h)
		}
		v.Info = strings.Join(info, " · ")
		out = append(out, *v)
	}
	return out
}

// vagrantState names the providers' usual states as the other kinds do;
// others stay as the provider wrote them.
func vagrantState(s string) string {
	switch s {
	case "running":
		return "Running"
	case "poweroff", "shutoff", "stopped":
		return "Stopped"
	case "saved":
		return "Saved"
	case "paused":
		return "Paused"
	case "aborted":
		return "Aborted"
	case "not_created":
		return "Not created"
	}
	return s
}

// ErrVagrantPlugins is Vagrant failing before it starts, its plugins out
// of step with it (after an update, as a rule).
var ErrVagrantPlugins = errors.New("Vagrant's plugins do not load: run vagrant plugin repair, or vagrant plugin expunge --reinstall")

// vagrantErr shortens Vagrant's long message about its plugins to what
// failed and what to run.
func vagrantErr(err error) error {
	if err == nil {
		return nil
	}
	s := err.Error()
	if !strings.Contains(s, "vagrant plugin repair") {
		return err
	}
	const at = "Error message given during initialization:"
	if i := strings.Index(s, at); i >= 0 {
		detail := strings.TrimSpace(strings.SplitN(s[i+len(at):], "\n", 2)[0])
		return fmt.Errorf("%w (%s)", ErrVagrantPlugins, detail)
	}
	return ErrVagrantPlugins
}

// ParsePodmanMachines reads `podman machine list --format json`.
func ParsePodmanMachines(b []byte) ([]VM, error) {
	var raw []struct {
		Name     string
		Default  bool
		Running  bool
		Starting bool
		VMType   string
		CPUs     uint64
		Memory   string // bytes, as a string
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("Podman machine list: %w", err)
	}
	var out []VM
	for _, r := range raw {
		st := "Stopped"
		switch {
		case r.Starting:
			st = "Starting"
		case r.Running:
			st = "Running"
		}
		var info []string
		if r.VMType != "" {
			info = append(info, r.VMType)
		}
		if r.CPUs > 0 {
			info = append(info, fmt.Sprintf("%d CPU", r.CPUs))
		}
		if n, err := strconv.ParseUint(r.Memory, 10, 64); err == nil && n > 0 {
			info = append(info, fmt.Sprintf("%d MB", n>>20))
		}
		out = append(out, VM{Kind: PodmanM, Name: r.Name, State: st, Info: strings.Join(info, " · "), Default: r.Default})
	}
	return out, nil
}

// listMore lists the kinds of this file that are installed.
func listMore(ctx context.Context, add func(string, []VM, error)) {
	if Have("multipass") {
		out, err := Runner(ctx, "multipass", "list", "--format", "json")
		if err != nil {
			add(Multipass, nil, err)
		} else {
			vs, err := ParseMultipass(out)
			add(Multipass, vs, err)
		}
	}
	if Have("vagrant") {
		out, err := Runner(ctx, "vagrant", "global-status", "--machine-readable")
		if err != nil {
			add(Vagrant, nil, vagrantErr(err))
		} else {
			add(Vagrant, ParseVagrant(out), nil)
		}
	}
	if Have("podman") {
		out, err := Runner(ctx, "podman", "machine", "list", "--format", "json")
		if err != nil {
			add(PodmanM, nil, err)
		} else {
			vs, err := ParsePodmanMachines(out)
			add(PodmanM, vs, err)
		}
	}
}

// lookedMore is Looked's lines for these kinds.
func lookedMore(note func(what, bin, cmd string)) {
	note(Multipass, "multipass", "`multipass list` (stopped instances included)")
	note(Vagrant, "vagrant", "`vagrant global-status` (the state Vagrant last noted, stopped machines included)")
	note(PodmanM, "podman", "`podman machine list` (Podman's own machines only; its containers are in the Containers view)")
}

// doMore starts, stops, turns off or saves one of these; ok is false for
// another kind.
func doMore(ctx context.Context, v VM, verb string) (err error, ok bool) {
	run := func(name string, args ...string) error { _, err := Runner(ctx, name, args...); return err }
	switch v.Kind {
	case Multipass:
		switch verb {
		case "start":
			return run("multipass", "start", v.Name), true
		case "stop":
			return run("multipass", "stop", v.Name), true
		case "poweroff":
			return run("multipass", "stop", "--force", v.Name), true
		case "save":
			return run("multipass", "suspend", v.Name), true
		}
	case Vagrant:
		ref := v.ID
		if ref == "" {
			ref = v.Name
		}
		args := map[string][]string{"start": {"up", ref}, "stop": {"halt", ref}, "poweroff": {"halt", "--force", ref}, "save": {"suspend", ref}}[verb]
		if args != nil {
			return vagrantErr(run("vagrant", args...)), true
		}
	case PodmanM:
		switch verb {
		case "start":
			return run("podman", "machine", "start", v.Name), true
		case "stop", "poweroff":
			return run("podman", "machine", "stop", v.Name), true
		}
	default:
		return nil, false
	}
	return fmt.Errorf("%s: %s is not possible for %s", v.Name, verb, v.Kind), true
}

// ShellCommand is the command that opens a shell in a running machine of
// these kinds, for the terminal; "" for another kind.
func ShellCommand(v VM, quote func(string) string) string {
	switch v.Kind {
	case Multipass:
		return "multipass shell " + quote(v.Name)
	case Vagrant:
		ref := v.ID
		if ref == "" {
			ref = v.Name
		}
		return "vagrant ssh " + quote(ref)
	case PodmanM:
		return "podman machine ssh " + quote(v.Name)
	}
	return ""
}
