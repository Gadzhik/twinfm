package prochunt

import (
	"strings"
	"testing"
)

func TestLookalike(t *testing.T) {
	for in, want := range map[string]string{"scvhost.exe": "svchost.exe", "svhost.exe": "sihost.exe / svchost.exe", "lsasss.exe": "lsass.exe", "expl0rer.exe": "explorer.exe"} {
		if got, ok := lookalike(in); !ok || got != want {
			t.Errorf("%s: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"svchost.exe", "chrome.exe", "code.exe", "steam.exe"} {
		if got, ok := lookalike(in); ok {
			t.Errorf("%s looks like %s", in, got)
		}
	}
	root := `C:\Windows`
	for _, c := range []struct {
		name, exe string
		want      string
	}{
		{"svchost.exe", `C:\Windows\System32\svchost.exe`, ""},
		{"svchost.exe", `C:\Windows\SysWOW64\svchost.exe`, ""},
		{"explorer.exe", `C:\Windows\explorer.exe`, ""},
		{"svchost.exe", `C:\Users\me\AppData\Roaming\svchost.exe`, "Named like a Windows program"},
		{"scvhost.exe", `C:\Windows\System32\scvhost.exe`, "Named almost like a Windows program"},
		{"setup.exe", `C:\Users\me\AppData\Local\Temp\x\setup.exe`, "Runs from a temporary folder"},
		{"code.exe", `C:\Program Files\VS Code\code.exe`, ""},
		// two signs at once
		{"svhost.exe", `C:\Users\me\AppData\Local\Temp\svhost.exe`, "Named almost like a Windows program+Runs from a temporary folder"},
	} {
		var kinds []string
		for _, f := range winPlace(c.name, c.exe, root) {
			kinds = append(kinds, f.Kind)
		}
		if got := strings.Join(kinds, "+"); got != c.want {
			t.Errorf("%s %s: %q", c.name, c.exe, got)
		}
	}
}
