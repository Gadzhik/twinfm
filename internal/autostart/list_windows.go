package autostart

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// On Windows: the Run and RunOnce keys of the user and the machine, and
// the Startup folders. (Scheduled tasks and services are not listed.)
func list(env Env) []Entry {
	var es []Entry
	keys := []struct {
		root     registry.Key
		source   string
		path     string
		approved string // where Task Manager notes it turned off
	}{
		{registry.CURRENT_USER, `Run (user)`, `Software\Microsoft\Windows\CurrentVersion\Run`, "Run"},
		{registry.CURRENT_USER, `RunOnce (user)`, `Software\Microsoft\Windows\CurrentVersion\RunOnce`, ""},
		{registry.LOCAL_MACHINE, `Run (machine)`, `Software\Microsoft\Windows\CurrentVersion\Run`, "Run"},
		{registry.LOCAL_MACHINE, `RunOnce (machine)`, `Software\Microsoft\Windows\CurrentVersion\RunOnce`, ""},
		{registry.LOCAL_MACHINE, `Run (machine, 32-bit)`, `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Run`, "Run32"},
	}
	for _, k := range keys {
		key, err := registry.OpenKey(k.root, k.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		names, _ := key.ReadValueNames(-1)
		for _, n := range names {
			v, _, err := key.GetStringValue(n)
			if err != nil {
				continue
			}
			e := Entry{Source: k.source, Name: n, Command: v, Enabled: k.approved == "" || !turnedOff(k.root, k.approved, n), Local: true}
			if missing(v, env) && !unquotedFound(v, fileThere) {
				e.Hints = append(e.Hints, HintMissing)
			}
			es = append(es, e)
		}
		key.Close()
	}
	dirs := []struct {
		source, dir string
		root        registry.Key
	}{
		{"Startup folder (user)", filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs\Startup`), registry.CURRENT_USER},
		{"Startup folder (all users)", filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs\StartUp`), registry.LOCAL_MACHINE},
	}
	for _, d := range dirs {
		ms, _ := os.ReadDir(d.dir)
		for _, m := range ms {
			if m.IsDir() || strings.EqualFold(m.Name(), "desktop.ini") {
				continue
			}
			p := filepath.Join(d.dir, m.Name())
			es = append(es, Entry{Source: d.source, Name: m.Name(), Command: p, File: p, Enabled: !turnedOff(d.root, "StartupFolder", m.Name()), Local: true})
		}
	}
	return es
}

// turnedOff: Task Manager's Startup tab (and Settings → Apps → Startup)
// keeps an entry where it is and notes it off under StartupApproved: a
// value whose first byte is odd.
func turnedOff(root registry.Key, kind, name string) bool {
	k, err := registry.OpenKey(root, `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\`+kind, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	b, _, err := k.GetBinaryValue(name)
	return err == nil && offFlag(b)
}

func offFlag(b []byte) bool { return len(b) > 0 && b[0]&1 == 1 }

func fileThere(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// unquotedFound: a path with spaces and no quotes, as Windows reads it:
// C:\Program Files\A B\c.exe -x tries "C:\Program", "C:\Program Files\A",
// … each with and without .exe, until one is a file.
func unquotedFound(cmd string, there func(string) bool) bool {
	cmd = strings.TrimSpace(cmd)
	if strings.HasPrefix(cmd, `"`) {
		return false
	}
	for i := 0; i <= len(cmd); i++ {
		if i < len(cmd) && cmd[i] != ' ' {
			continue
		}
		p := cmd[:i]
		if there(p) || !strings.EqualFold(filepath.Ext(p), ".exe") && there(p+".exe") {
			return true
		}
	}
	return false
}
