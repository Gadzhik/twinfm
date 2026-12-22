// Package osv reads the dependencies a project pins (go.mod, Cargo.lock,
// package-lock.json, requirements.txt) and asks OSV.dev which of those
// versions have known vulnerabilities. Only package names and versions
// are sent.
package osv

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// Package is one pinned dependency.
type Package struct {
	Ecosystem string // as OSV names them: Go, crates.io, npm, PyPI
	Name      string
	Version   string
	From      string // the file
	Raw       string // the version as the file writes it, when OSV's differs (Go: v1.2.3+incompatible)
}

// Lockfiles are the files read, by name.
var Lockfiles = []string{"go.mod", "Cargo.lock", "package-lock.json", "requirements.txt"}

// Read reads one lockfile (by its name).
func Read(p string) ([]Package, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var out []Package
	switch filepath.Base(p) {
	case "go.mod":
		out = goMod(string(data))
	case "Cargo.lock":
		out, err = cargoLock(data)
	case "package-lock.json":
		out, err = npmLock(data)
	case "requirements.txt":
		out = requirements(string(data))
	}
	for i := range out {
		out[i].From = p
	}
	return dedupe(out), err
}

// Find gives the lockfiles in a folder and the folders below it (not in
// node_modules, vendor, .git or target).
func Find(root string, limit int) []string {
	var out []string
	want := map[string]bool{}
	for _, n := range Lockfiles {
		want[n] = true
	}
	n := 0
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", "vendor", ".git", "target", ".venv", "venv":
				if p != root {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if n++; n > limit {
			return filepath.SkipAll
		}
		if want[d.Name()] {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func dedupe(ps []Package) []Package {
	seen := map[string]bool{}
	var out []Package
	for _, p := range ps {
		k := p.Ecosystem + "\x00" + p.Name + "\x00" + p.Version
		if p.Name == "" || p.Version == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// goMod: the require lines, replaced modules followed. OSV's Go versions
// have no "v".
func goMod(s string) []Package {
	var out []Package
	type mv struct{ name, version string }
	replace := map[string]mv{}
	block := ""
	for _, l := range strings.Split(s, "\n") {
		if i := strings.Index(l, "//"); i >= 0 {
			l = l[:i]
		}
		f := strings.Fields(l)
		if len(f) == 0 {
			continue
		}
		if f[0] == ")" {
			block = ""
			continue
		}
		if len(f) >= 2 && f[len(f)-1] == "(" && (f[0] == "require" || f[0] == "replace") {
			block = f[0]
			continue
		}
		kind := block
		if f[0] == "require" || f[0] == "replace" {
			kind, f = f[0], f[1:]
		}
		switch kind {
		case "require":
			if len(f) >= 2 {
				out = append(out, Package{Ecosystem: "Go", Name: f[0], Version: f[1]})
			}
		case "replace":
			// old [v] => new v
			for i, w := range f {
				if w == "=>" && i+2 < len(f) && !strings.HasPrefix(f[i+1], ".") && !strings.HasPrefix(f[i+1], "/") {
					replace[f[0]] = mv{f[i+1], f[i+2]}
				}
			}
		}
	}
	for i := range out {
		if r, ok := replace[out[i].Name]; ok {
			out[i].Name, out[i].Version = r.name, r.version
		}
		out[i].Raw = out[i].Version
		out[i].Version = strings.TrimPrefix(strings.TrimSuffix(out[i].Version, "+incompatible"), "v")
	}
	return out
}

func cargoLock(data []byte) ([]Package, error) {
	var lock struct {
		Package []struct {
			Name    string `toml:"name"`
			Version string `toml:"version"`
			Source  string `toml:"source"`
		} `toml:"package"`
	}
	if _, err := toml.Decode(string(data), &lock); err != nil {
		return nil, err
	}
	var out []Package
	for _, p := range lock.Package {
		if strings.HasPrefix(p.Source, "registry+") { // the project's own crates are not on crates.io
			out = append(out, Package{Ecosystem: "crates.io", Name: p.Name, Version: p.Version})
		}
	}
	return out, nil
}

func npmLock(data []byte) ([]Package, error) {
	var lock struct {
		Packages map[string]struct {
			Version string `json:"version"`
			Link    bool   `json:"link"`
		} `json:"packages"`
		Dependencies map[string]json.RawMessage `json:"dependencies"`
	}
	if err := json.Unmarshal(data, &lock); err != nil {
		return nil, err
	}
	var out []Package
	if len(lock.Packages) > 0 { // lockfileVersion 2 and 3
		for path, p := range lock.Packages {
			i := strings.LastIndex(path, "node_modules/")
			if i < 0 || p.Link {
				continue // "" is the project itself
			}
			out = append(out, Package{Ecosystem: "npm", Name: path[i+len("node_modules/"):], Version: p.Version})
		}
		return out, nil
	}
	var walk func(map[string]json.RawMessage)
	walk = func(deps map[string]json.RawMessage) { // version 1
		for name, raw := range deps {
			var d struct {
				Version      string                     `json:"version"`
				Dependencies map[string]json.RawMessage `json:"dependencies"`
			}
			if json.Unmarshal(raw, &d) != nil {
				continue
			}
			out = append(out, Package{Ecosystem: "npm", Name: name, Version: d.Version})
			walk(d.Dependencies)
		}
	}
	walk(lock.Dependencies)
	return out, nil
}

var reqRe = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*)(?:\[[^\]]*\])?\s*===?\s*([A-Za-z0-9._+!-]+)`)

// requirements: only exact pins (name==version) say which version is used.
func requirements(s string) []Package {
	var out []Package
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if i := strings.Index(l, " #"); i >= 0 {
			l = l[:i]
		}
		if m := reqRe.FindStringSubmatch(l); m != nil {
			name := strings.ToLower(regexp.MustCompile(`[-_.]+`).ReplaceAllString(m[1], "-"))
			out = append(out, Package{Ecosystem: "PyPI", Name: name, Version: m[2]})
		}
	}
	return out
}
