package vms

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"unicode/utf16"
)

func utf16le(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	return b
}

func TestParseWSL(t *testing.T) {
	out := utf16le("  NAME              STATE           VERSION\r\n* Ubuntu-26.04      Stopped         2\r\n  kali-linux        Running         2\r\n  docker-desktop    Stopped         2\r\n")
	vs := ParseWSL(out)
	if len(vs) != 3 || vs[0].Name != "Ubuntu-26.04" || !vs[0].Default || vs[1].State != "Running" || vs[1].Info != "WSL 2" || vs[2].Default {
		t.Fatalf("%+v", vs)
	}
	if vs := ParseWSL([]byte("NAME STATE VERSION\n* Debian Running 1\n")); len(vs) != 1 || vs[0].Name != "Debian" {
		t.Errorf("plain %+v", vs)
	}
}

func TestParseHyperV(t *testing.T) {
	vs, err := ParseHyperV([]byte("\ufeff" + `[{"Name":"Test VM","State":"Running","MemoryMB":2048,"Uptime":"01:02:03.4560000"},{"Name":"Off","State":"Off","MemoryMB":0,"Uptime":"00:00:00"}]`))
	if err != nil || len(vs) != 2 || vs[0].Info != "2048 MB, up 01:02:03" || vs[1].Info != "" || !vs[0].Running() {
		t.Fatalf("%+v %v", vs, err)
	}
	if vs, err := ParseHyperV([]byte(`{"Name":"One","State":"Saved","MemoryMB":0,"Uptime":""}`)); err != nil || len(vs) != 1 {
		t.Errorf("single %+v %v", vs, err)
	}
	if vs, err := ParseHyperV([]byte("")); err != nil || vs != nil {
		t.Error("empty")
	}
}

func TestParseVBoxVirsh(t *testing.T) {
	vs := ParseVBox("\"Win 11\" {1111}\n\"lab\" {2222}\n", "\"lab\" {2222}\n")
	if len(vs) != 2 || vs[0].Name != "Win 11" || vs[0].Running() || !vs[1].Running() {
		t.Fatalf("%+v", vs)
	}
	vs = ParseVirsh(" Id   Name     State\n-----------------------\n 1    web      running\n -    db       shut off\n")
	if len(vs) != 2 || vs[0].State != "Running" || vs[1].State != "Stopped" || vs[1].Name != "db" {
		t.Fatalf("%+v", vs)
	}
}

func TestDo(t *testing.T) {
	var got [][]string
	old := Runner
	defer func() { Runner = old }()
	Runner = func(_ context.Context, name string, args ...string) ([]byte, error) {
		got = append(got, append([]string{name}, args...))
		return nil, nil
	}
	ctx := context.Background()
	_ = Do(ctx, VM{Kind: WSL, Name: "kali"}, "stop")
	_ = Do(ctx, VM{Kind: VBox, Name: "lab"}, "save")
	if len(got) != 2 || got[0][1] != "--terminate" || got[0][2] != "kali" || got[1][2] != "lab" || got[1][3] != "savestate" {
		t.Fatalf("%v", got)
	}
	if Do(ctx, VM{Kind: WSL, Name: "x"}, "save") == nil {
		t.Error("WSL saved")
	}
	if psQuote("it's") != "'it''s'" {
		t.Error("quote")
	}
}

// TestListLive lists this machine's machines (only reads): TWINFM_LIVE_VMS=1.
func TestListLive(t *testing.T) {
	if os.Getenv("TWINFM_LIVE_VMS") == "" {
		t.Skip("TWINFM_LIVE_VMS not set")
	}
	vs, errs := List(context.Background())
	for _, v := range vs {
		t.Logf("%s %q %s %s default=%v", v.Kind, v.Name, v.State, v.Info, v.Default)
	}
	t.Logf("errors %v", errs)
}

// libvirt: both connections listed; without the group the system's is
// read through the read-only socket and managed through pkexec.
func TestLibvirt(t *testing.T) {
	if windows {
		t.Skip("libvirt is listed on Linux")
	}
	oldR, oldH, oldG := Runner, Have, InGroup
	defer func() { Runner, Have, InGroup = oldR, oldH, oldG }()
	var got [][]string
	Have = func(n string) bool { return n == "virsh" }
	Runner = func(_ context.Context, name string, args ...string) ([]byte, error) {
		got = append(got, append([]string{name}, args...))
		all := strings.Join(args, " ")
		switch {
		case strings.Contains(all, "session list"):
			return []byte(" Id   Name   State\n---\n -    boxes-vm   shut off\n"), nil
		case strings.Contains(all, "system list"):
			return []byte(" Id   Name   State\n---\n 3    web   running\n -    boxes-vm   shut off\n"), nil
		}
		return nil, nil
	}
	ctx := context.Background()
	for _, group := range []bool{false, true} {
		InGroup = func(string) bool { return group }
		got = nil
		vs, errs := List(ctx)
		if len(vs) != 3 || vs[0].Key() == vs[1].Key() {
			t.Fatalf("group %v: %+v", group, vs)
		}
		ro := strings.Contains(strings.Join(got[1], " "), " -r ")
		if ro == group {
			t.Errorf("group %v: system listed with %v", group, got[1])
		}
		if (errs[Libvirt] != nil) == group || (!group && !errors.Is(errs[Libvirt], ErrNotInLibvirtGroup)) {
			t.Errorf("group %v: errs %v", group, errs)
		}
		var web VM
		for _, v := range vs {
			if v.Name == "web" {
				web = v
			}
		}
		if web.URI != LibvirtSystem || !web.Running() || web.Info != "system" {
			t.Fatalf("web %+v", web)
		}
		got = nil
		_ = Do(ctx, web, "stop")
		want := "virsh -c qemu:///system shutdown web"
		if !group {
			want = "pkexec " + want
		}
		if g := strings.Join(got[0], " "); g != want {
			t.Errorf("group %v: %q", group, g)
		}
	}
	// no system daemon: nothing to say
	Runner = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "system") {
			return nil, errors.New("virsh: failed to connect to socket '/run/libvirt/libvirt-sock-ro': No such file or directory")
		}
		return nil, nil
	}
	if _, errs := List(ctx); errs[Libvirt] != nil {
		t.Errorf("no daemon: %v", errs)
	}
}

func TestIncus(t *testing.T) {
	vs, err := ParseIncus(Incus, []byte(`[{"name":"web","status":"Running","type":"container","state":{"memory":{"usage":104857600}}},{"name":"win","status":"Stopped","type":"virtual-machine","state":null},{"name":"ice","status":"Frozen","type":"container"}]`))
	if err != nil || len(vs) != 3 || vs[0].Info != "container, 100 MB" || !vs[0].Running() || vs[1].Info != "VM" || vs[2].State != "Paused" {
		t.Fatalf("%+v %v", vs, err)
	}
	if windows {
		return // Incus and LXD are listed on Linux
	}
	oldR, oldH := Runner, Have
	defer func() { Runner, Have = oldR, oldH }()
	var got []string
	Have = func(n string) bool { return n == "lxc" }
	Runner = func(_ context.Context, name string, args ...string) ([]byte, error) {
		got = append(got, name+" "+strings.Join(args, " "))
		return []byte(`[{"name":"c1","status":"Stopped","type":"container"}]`), nil
	}
	list, errs := List(context.Background())
	if len(list) != 1 || list[0].Kind != LXD || len(errs) != 0 || got[0] != "lxc list --format json" {
		t.Fatalf("%+v %v %v", list, errs, got)
	}
	got = nil
	_ = Do(context.Background(), list[0], "start")
	if got[0] != "lxc start c1" || CanSave(LXD) {
		t.Errorf("%v", got)
	}
}

func TestLooked(t *testing.T) {
	old := Have
	defer func() { Have = old }()
	Have = func(name string) bool { return name == "virsh" }
	got := strings.Join(Looked(), "\n")
	if !strings.Contains(got, "VirtualBox: not installed") {
		t.Errorf("Looked:\n%s", got)
	}
	if !windows && (!strings.Contains(got, "libvirt: listed with `virsh -c qemu:///session list --all`") || !strings.Contains(got, "Incus: not installed")) {
		t.Errorf("Looked:\n%s", got)
	}
}

func TestVBoxStates(t *testing.T) {
	vs := ParseVBox("\"lab\" {aaaa-1}\n\"lab\" {bbbb-2}\n", "\"lab\" {bbbb-2}\n")
	if len(vs) != 2 || vs[0].ID != "aaaa-1" || vs[0].Running() || !vs[1].Running() || vs[0].Key() == vs[1].Key() {
		t.Fatalf("two machines of one name: %+v", vs)
	}
	info := "name=\"lab\"\nUUID=\"aaaa-1\"\nostype=\"Ubuntu (64-bit)\"\nmemory=2048\nVMState=\"saved\"\nVMStateChangeTime=\"2026-12-13T09:00:00.000000000\"\n"
	v := ParseVBoxInfo(info, vs[0])
	if v.State != "Saved" || v.Info != "2048 MB · Ubuntu (64-bit)" {
		t.Errorf("%+v", v)
	}
	for st, want := range map[string]string{"poweroff": "Stopped", "paused": "Paused", "aborted": "Aborted", "running": "Running", "aborted-saved": "Saved"} {
		if got := ParseVBoxInfo("VMState=\""+st+"\"\n", VM{}).State; got != want {
			t.Errorf("%s: %s", st, got)
		}
	}

	var got []string
	old, oldHave := Runner, Have
	defer func() { Runner, Have = old, oldHave }()
	Have = func(name string) bool { return name == "VBoxManage" }
	Runner = func(_ context.Context, name string, args ...string) ([]byte, error) {
		got = append(got, strings.Join(args, " "))
		switch {
		case args[0] == "list" && args[1] == "vms":
			return []byte("\"lab\" {aaaa-1}\n"), nil
		case args[0] == "list":
			return nil, nil
		case args[0] == "showvminfo":
			return []byte("VMState=\"paused\"\nmemory=1024\n"), nil
		case args[0] == "startvm":
			return nil, errors.New("VBoxManage: error: VirtualBox can't operate in VMX root mode. Please disable the KVM kernel extension, recompile your kernel and reboot (VERR_VMX_IN_VMX_ROOT_MODE)")
		}
		return nil, nil
	}
	ctx := context.Background()
	list, _ := List(ctx)
	if len(list) != 1 || list[0].State != "Paused" || list[0].ID != "aaaa-1" {
		t.Fatalf("%+v", list)
	}
	got = nil
	_ = Do(ctx, list[0], "start") // paused: resume
	_ = Do(ctx, list[0], "stop")  // paused: resume, then the power button
	if strings.Join(got, "|") != "controlvm aaaa-1 resume|controlvm aaaa-1 resume|controlvm aaaa-1 acpipowerbutton" {
		t.Errorf("%q", got)
	}
	if err := Do(ctx, VM{Kind: VBox, Name: "x", ID: "c", State: "Saved"}, "stop"); !errors.Is(err, ErrVBoxSaved) {
		t.Errorf("stop a saved one: %v", err)
	}
	if err := Do(ctx, VM{Kind: VBox, Name: "x", ID: "c", State: "Stopped"}, "start"); !errors.Is(err, ErrVBoxKVM) {
		t.Errorf("KVM: %v", err)
	}
	if err := vboxErr(errors.New("Kernel driver not installed (rc=-1908)")); !errors.Is(err, ErrVBoxDriver) {
		t.Errorf("driver: %v", err)
	}
}

func TestPowerOff(t *testing.T) {
	var got []string
	old := Runner
	defer func() { Runner = old }()
	Runner = func(_ context.Context, name string, args ...string) ([]byte, error) {
		got = append(got, name+" "+strings.Join(args, " "))
		return nil, nil
	}
	ctx := context.Background()
	_ = Do(ctx, VM{Kind: VBox, Name: "a", ID: "u"}, "poweroff")
	_ = Do(ctx, VM{Kind: Libvirt, Name: "b", URI: LibvirtSession}, "poweroff")
	_ = Do(ctx, VM{Kind: Incus, Name: "c"}, "poweroff")
	want := []string{"VBoxManage controlvm u poweroff", "virsh -c qemu:///session destroy b", "incus stop --force c"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%q", got)
	}
}
