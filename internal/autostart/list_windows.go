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
		root   registry.Key
		source string
		path   string
	}{
		{registry.CURRENT_USER, `Run (user)`, `Software\Microsoft\Windows\CurrentVersion\Run`},
		{registry.CURRENT_USER, `RunOnce (user)`, `Software\Microsoft\Windows\CurrentVersion\RunOnce`},
		{registry.LOCAL_MACHINE, `Run (machine)`, `Software\Microsoft\Windows\CurrentVersion\Run`},
		{registry.LOCAL_MACHINE, `RunOnce (machine)`, `Software\Microsoft\Windows\CurrentVersion\RunOnce`},
		{registry.LOCAL_MACHINE, `Run (machine, 32-bit)`, `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Run`},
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
			e := Entry{Source: k.source, Name: n, Command: v, Enabled: true, Local: true}
			if missing(v, env) {
				e.Hints = append(e.Hints, HintMissing)
			}
			es = append(es, e)
		}
		key.Close()
	}
	dirs := []struct{ source, dir string }{
		{"Startup folder (user)", filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs\Startup`)},
		{"Startup folder (all users)", filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs\StartUp`)},
	}
	for _, d := range dirs {
		ms, _ := os.ReadDir(d.dir)
		for _, m := range ms {
			if m.IsDir() || strings.EqualFold(m.Name(), "desktop.ini") {
				continue
			}
			p := filepath.Join(d.dir, m.Name())
			es = append(es, Entry{Source: d.source, Name: m.Name(), Command: p, File: p, Enabled: true, Local: true})
		}
	}
	return es
}
