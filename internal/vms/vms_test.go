package vms

import (
	"context"
	"os"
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
