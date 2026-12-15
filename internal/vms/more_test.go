package vms

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The samples follow the formats in the tools' sources (see more.go);
// the names and paths are made up.

func TestParseMultipass(t *testing.T) {
	out := `{
    "list": [
        {
            "ipv4": ["10.20.30.40", "172.17.0.1"],
            "name": "primary",
            "release": "Ubuntu 26.04 LTS",
            "state": "Running",
            "zone": null
        },
        {
            "ipv4": [],
            "name": "lab",
            "release": "Not Available",
            "state": "Suspended",
            "zone": {"available": true, "name": "zone1"}
        }
    ]
}`
	vs, err := ParseMultipass([]byte(out))
	if err != nil || len(vs) != 2 {
		t.Fatalf("%+v %v", vs, err)
	}
	if vs[0].Kind != Multipass || !vs[0].Running() || vs[0].Info != "Ubuntu 26.04 LTS · 10.20.30.40, 172.17.0.1" {
		t.Errorf("%+v", vs[0])
	}
	if vs[1].Running() || vs[1].State != "Suspended" || vs[1].Info != "" {
		t.Errorf("%+v", vs[1])
	}
	if _, err := ParseMultipass([]byte("multipassd is not running")); err == nil {
		t.Error("not JSON read")
	}
}

func TestParseVagrant(t *testing.T) {
	out := strings.Join([]string{
		"1765800000,,metadata,machine-count,3",
		"1765800000,default,machine-id,a1b2c3d",
		"1765800000,default,provider-name,virtualbox",
		"1765800000,default,machine-home,/home/u/projects/web",
		"1765800000,default,state,running",
		"1765800000,default,machine-id,e4f5a6b",
		"1765800000,default,provider-name,libvirt",
		"1765800000,default,machine-home,/home/u/a%!(VAGRANT_COMMA)b",
		"1765800000,default,state,shutoff",
		"1765800000,db,machine-id,0c1d2e3",
		"1765800000,db,provider-name,docker",
		"1765800000,db,machine-home,/srv/x",
		"1765800000,db,state,stopped",
		"1765800000,,ui,info,id       name    provider   state   directory",
	}, "\r\n")
	vs := ParseVagrant([]byte(out))
	if len(vs) != 3 {
		t.Fatalf("%+v", vs)
	}
	if vs[0].ID != "a1b2c3d" || !vs[0].Running() || vs[0].Info != "virtualbox · /home/u/projects/web" {
		t.Errorf("%+v", vs[0])
	}
	// two machines named "default" in two projects stay apart
	if vs[1].ID != "e4f5a6b" || vs[1].State != "Stopped" || vs[1].Info != "libvirt · /home/u/a,b" || vs[0].Key() == vs[1].Key() {
		t.Errorf("%+v", vs[1])
	}
	if vs[2].Name != "db" || vs[2].Running() {
		t.Errorf("%+v", vs[2])
	}
	if vs := ParseVagrant([]byte("1765800000,,metadata,machine-count,0\n")); len(vs) != 0 {
		t.Errorf("empty %+v", vs)
	}
}

func TestVagrantPluginError(t *testing.T) {
	msg := "vagrant: Vagrant failed to initialize at a very early stage:\n\nThe plugins failed to initialize correctly. ...\n\n  vagrant plugin repair\n\n" +
		"Error message given during initialization: Unable to resolve dependency: user requested 'vagrant-libvirt (= 0.12.2)'"
	err := vagrantErr(errors.New(msg))
	if !errors.Is(err, ErrVagrantPlugins) || !strings.Contains(err.Error(), "(Unable to resolve dependency: user requested 'vagrant-libvirt (= 0.12.2)')") || strings.Contains(err.Error(), "\n") {
		t.Errorf("%v", err)
	}
	other := errors.New("vagrant: something else")
	if vagrantErr(other) != other || vagrantErr(nil) != nil {
		t.Error("other errors kept")
	}
}

func TestParsePodmanMachines(t *testing.T) {
	out := `[
    {"Name": "podman-machine-default", "Default": true, "Created": "2026-12-01T10:00:00Z", "Running": true, "Starting": false,
     "LastUp": "Currently running", "Stream": "", "VMType": "qemu", "CPUs": 4, "Memory": "4294967296", "Swap": "0",
     "DiskSize": "107374182400", "Port": 41000, "RemoteUsername": "core", "IdentityPath": "/x", "UserModeNetworking": false},
    {"Name": "other", "Default": false, "Running": false, "Starting": true, "VMType": "wsl", "CPUs": 2, "Memory": "2147483648"},
    {"Name": "off", "Running": false, "Starting": false, "VMType": "applehv", "CPUs": 0, "Memory": ""}
]`
	vs, err := ParsePodmanMachines([]byte(out))
	if err != nil || len(vs) != 3 {
		t.Fatalf("%+v %v", vs, err)
	}
	if !vs[0].Running() || !vs[0].Default || vs[0].Info != "qemu · 4 CPU · 4096 MB" || vs[0].Kind != PodmanM {
		t.Errorf("%+v", vs[0])
	}
	if vs[1].State != "Starting" || vs[2].State != "Stopped" || vs[2].Info != "applehv" {
		t.Errorf("%+v %+v", vs[1], vs[2])
	}
	if vs, err := ParsePodmanMachines([]byte("[]")); err != nil || len(vs) != 0 {
		t.Errorf("none %+v %v", vs, err)
	}
}

func TestDoMore(t *testing.T) {
	var got []string
	old := Runner
	defer func() { Runner = old }()
	Runner = func(_ context.Context, name string, args ...string) ([]byte, error) {
		got = append(got, name+" "+strings.Join(args, " "))
		return nil, nil
	}
	ctx := context.Background()
	cases := []struct {
		v    VM
		verb string
		want string
	}{
		{VM{Kind: Multipass, Name: "lab"}, "start", "multipass start lab"},
		{VM{Kind: Multipass, Name: "lab"}, "stop", "multipass stop lab"},
		{VM{Kind: Multipass, Name: "lab"}, "poweroff", "multipass stop --force lab"},
		{VM{Kind: Multipass, Name: "lab"}, "save", "multipass suspend lab"},
		{VM{Kind: Vagrant, Name: "default", ID: "a1b2c3d"}, "start", "vagrant up a1b2c3d"},
		{VM{Kind: Vagrant, Name: "default", ID: "a1b2c3d"}, "stop", "vagrant halt a1b2c3d"},
		{VM{Kind: Vagrant, Name: "default", ID: "a1b2c3d"}, "poweroff", "vagrant halt --force a1b2c3d"},
		{VM{Kind: Vagrant, Name: "default", ID: "a1b2c3d"}, "save", "vagrant suspend a1b2c3d"},
		{VM{Kind: PodmanM, Name: "pm"}, "start", "podman machine start pm"},
		{VM{Kind: PodmanM, Name: "pm"}, "stop", "podman machine stop pm"},
	}
	for _, c := range cases {
		got = nil
		if err := Do(ctx, c.v, c.verb); err != nil || len(got) != 1 || got[0] != c.want {
			t.Errorf("%s %s: %v %v", c.v.Kind, c.verb, got, err)
		}
	}
	if Do(ctx, VM{Kind: PodmanM, Name: "pm"}, "save") == nil || CanSave(PodmanM) || !CanSave(Multipass) || !CanSave(Vagrant) {
		t.Error("a Podman machine keeps no saved state")
	}
	q := func(s string) string { return "'" + s + "'" }
	if ShellCommand(VM{Kind: Vagrant, Name: "default", ID: "a1b2c3d"}, q) != "vagrant ssh 'a1b2c3d'" ||
		ShellCommand(VM{Kind: Multipass, Name: "lab"}, q) != "multipass shell 'lab'" ||
		ShellCommand(VM{Kind: PodmanM, Name: "pm"}, q) != "podman machine ssh 'pm'" ||
		ShellCommand(VM{Kind: WSL, Name: "x"}, q) != "" {
		t.Error("shell commands")
	}
}

// List asks the three only when installed, and Looked names them.
func TestListMore(t *testing.T) {
	oldR, oldH := Runner, Have
	defer func() { Runner, Have = oldR, oldH }()
	Have = func(name string) bool { return name == "multipass" || name == "vagrant" || name == "podman" }
	Runner = func(_ context.Context, name string, args ...string) ([]byte, error) {
		switch name {
		case "multipass":
			return []byte(`{"list":[{"name":"lab","state":"Stopped","ipv4":[],"release":"Ubuntu 26.04 LTS"}]}`), nil
		case "vagrant":
			return nil, errors.New("vagrant: x\n  vagrant plugin repair\nError message given during initialization: boom")
		case "podman":
			return []byte(`[]`), nil
		}
		return nil, errors.New("not asked: " + name)
	}
	vs, errs := List(context.Background())
	if len(vs) != 1 || vs[0].Kind != Multipass || !errors.Is(errs[Vagrant], ErrVagrantPlugins) || errs[PodmanM] != nil || errs[Multipass] != nil {
		t.Fatalf("%+v %v", vs, errs)
	}
	got := strings.Join(Looked(), "\n")
	for _, w := range []string{"Multipass: listed with `multipass list`", "Vagrant: listed with `vagrant global-status`", "Podman machine: listed with `podman machine list`"} {
		if !strings.Contains(got, w) {
			t.Errorf("Looked lacks %q:\n%s", w, got)
		}
	}
	Have = func(string) bool { return false }
	if got := strings.Join(Looked(), "\n"); !strings.Contains(got, "Vagrant: not installed (vagrant not found)") {
		t.Errorf("Looked:\n%s", got)
	}
}
