package autostart

import (
	"strings"
	"testing"
)

func TestUnquotedFound(t *testing.T) {
	files := map[string]bool{
		`C:\Program Files\Docker\Docker\Docker Desktop.exe`: true,
		`C:\Program Files\OpenVPN\bin\openvpn-gui.exe`:      true,
		`C:\Tools\run.exe`: true,
	}
	there := func(p string) bool { return files[p] }
	for cmd, want := range map[string]bool{
		`C:\Program Files\Docker\Docker\Docker Desktop.exe`:        true,
		`C:\Program Files\OpenVPN\bin\openvpn-gui.exe --connect x`: true,
		`C:\Tools\run -quiet`:                                 true, // .exe added, as Windows does
		`C:\Program Files\Gone\gone.exe`:                      false,
		`"C:\Program Files\Docker\Docker\Docker Desktop.exe"`: false, // quoted: read as written
	} {
		if got := unquotedFound(cmd, there); got != want {
			t.Errorf("%s: %v", cmd, got)
		}
	}
}

// Task Manager notes an entry off with an odd first byte
func TestOffFlag(t *testing.T) {
	for b, want := range map[string]bool{"\x02": false, "\x06": false, "\x03": true, "\x07": true, "": false} {
		if offFlag([]byte(b)) != want {
			t.Errorf("%q", b)
		}
	}
	// the listing itself reads on this computer without failing
	for _, e := range List(Env{}) {
		if strings.Contains(e.Source, "Startup folder") && e.File == "" {
			t.Error("no file:", e.Name)
		}
	}
}
