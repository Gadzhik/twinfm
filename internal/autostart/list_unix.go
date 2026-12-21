//go:build !windows

package autostart

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func list(env Env) []Entry {
	var es []Entry
	es = append(es, xdg(env)...)
	es = append(es, systemd(env)...)
	es = append(es, cron(env)...)
	es = append(es, hyprland(env)...)
	es = append(es, shells(env)...)
	es = append(es, sshKeys(env)...)
	es = append(es, preload(env)...)
	return es
}

func (env Env) sys(p string) string {
	if env.Root == "" {
		return p
	}
	return filepath.Join(env.Root, p)
}

// readLines reads a text file's lines; nil if it cannot.
func readLines(p string) []string {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out
}

// iniValues reads "Key=value" lines (desktop files, systemd units); a key
// given again adds a value. Section headers are ignored.
func iniValues(lines []string) map[string][]string {
	m := map[string][]string{}
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' || l[0] == ';' || l[0] == '[' {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		m[k] = append(m[k], strings.TrimSpace(v))
	}
	return m
}

func last(m map[string][]string, k string) string {
	if v := m[k]; len(v) > 0 {
		return v[len(v)-1]
	}
	return ""
}

// ---- XDG autostart (.desktop files)

func xdg(env Env) []Entry {
	type found struct {
		file string
		vals map[string][]string
	}
	sys := map[string]found{}
	user := map[string]found{}
	read := func(dir string, into map[string]found) {
		ms, _ := filepath.Glob(filepath.Join(dir, "*.desktop"))
		for _, m := range ms {
			into[filepath.Base(m)] = found{m, iniValues(readLines(m))}
		}
	}
	read(env.sys("/etc/xdg/autostart"), sys)
	read(filepath.Join(env.Home, ".config", "autostart"), user)
	var es []Entry
	names := map[string]bool{}
	for n := range sys {
		names[n] = true
	}
	for n := range user {
		names[n] = true
	}
	for n := range names {
		f, local := user[n] // the user's file overrides the system's
		if !local {
			f = sys[n]
		}
		cmd := last(f.vals, "Exec")
		if cmd == "" {
			if s, ok := sys[n]; ok {
				cmd = last(s.vals, "Exec") // a user file only hiding it
			}
		}
		enabled := !strings.EqualFold(last(f.vals, "Hidden"), "true") && !strings.EqualFold(last(f.vals, "X-GNOME-Autostart-enabled"), "false")
		name := last(f.vals, "Name")
		if name == "" {
			name = strings.TrimSuffix(n, ".desktop")
		}
		e := Entry{Source: "XDG autostart", Name: name, Command: cmd, File: f.file, Enabled: enabled, Local: local}
		if enabled && missing(cmd, env) {
			e.Hints = append(e.Hints, HintMissing)
		}
		es = append(es, e)
	}
	return es
}

// ---- systemd: the units enabled in *.wants folders

func systemd(env Env) []Entry {
	type place struct {
		source string
		dirs   []string // where *.wants folders and drop-ins are
	}
	places := []place{
		{"systemd (user)", []string{filepath.Join(env.Home, ".config", "systemd", "user"), env.sys("/etc/systemd/user")}},
		{"systemd (system)", []string{env.sys("/etc/systemd/system")}},
	}
	var es []Entry
	for _, pl := range places {
		seen := map[string]bool{}
		for _, d := range pl.dirs {
			wants, _ := filepath.Glob(filepath.Join(d, "*.wants", "*"))
			for _, w := range wants {
				unit := filepath.Base(w)
				if seen[unit] {
					continue
				}
				seen[unit] = true
				file := resolveLink(w, env)
				if file == "" || file == "/dev/null" { // masked
					continue
				}
				e := unitEntry(pl.source, unit, file, pl.dirs, env)
				es = append(es, e)
			}
		}
	}
	return es
}

// resolveLink follows a *.wants link to the unit file; "" if broken.
func resolveLink(p string, env Env) string {
	t, err := os.Readlink(p)
	if err != nil {
		return p // a copy, not a link
	}
	if t == "/dev/null" {
		return t
	}
	if !filepath.IsAbs(t) {
		t = filepath.Join(filepath.Dir(p), t)
	}
	if _, err := os.Stat(t); err != nil && env.Root != "" && env.Root != "/" {
		t = env.sys(t)
	}
	if _, err := os.Stat(t); err != nil {
		return ""
	}
	return t
}

// packaged tells a unit installed with the system's packages.
func packaged(file string, env Env) bool {
	for _, d := range []string{"/usr/lib/", "/lib/", "/usr/share/"} {
		if strings.HasPrefix(file, env.sys(d)) || strings.HasPrefix(file, d) {
			return true
		}
	}
	return false
}

func unitEntry(source, unit, file string, dirs []string, env Env) Entry {
	vals := iniValues(readLines(file))
	e := Entry{Source: source, Name: unit, File: file, Enabled: true, Local: !packaged(file, env)}
	// template instances (getty@tty1.service) read their template's
	// drop-ins too; drop-ins in the user's and admin's folders override
	base := unit
	if i := strings.Index(unit, "@"); i >= 0 {
		base = unit[:i+1] + unit[strings.LastIndex(unit, "."):]
	}
	for _, d := range dirs {
		for _, u := range []string{base, unit} {
			ms, _ := filepath.Glob(filepath.Join(d, u+".d", "*.conf"))
			for _, m := range ms {
				dv := iniValues(readLines(m))
				if v, ok := dv["ExecStart"]; ok {
					vals["ExecStart"] = v // "ExecStart=" then a new one: replaced
					e.File, e.Local = m, true
				}
				for k, v := range dv {
					if k != "ExecStart" {
						vals[k] = append(vals[k], v...)
					}
				}
			}
		}
	}
	var cmds []string
	for _, c := range vals["ExecStart"] {
		if c != "" {
			cmds = append(cmds, c)
		}
	}
	switch {
	case strings.HasSuffix(unit, ".timer"):
		when := strings.Join(append(vals["OnCalendar"], vals["OnBootSec"]...), ", ")
		target := last(vals, "Unit")
		if target == "" {
			target = strings.TrimSuffix(unit, ".timer") + ".service"
		}
		e.Command = "→ " + target
		if when != "" {
			e.Command += "  (" + when + ")"
		}
	case strings.HasSuffix(unit, ".socket"):
		e.Command = "listens on " + strings.Join(append(vals["ListenStream"], vals["ListenDatagram"]...), ", ")
	default:
		e.Command = strings.Join(cmds, " ; ")
		for _, c := range cmds {
			if missing(c, env) {
				e.Hints = append(e.Hints, HintMissing)
				break
			}
		}
	}
	for _, env := range vals["Environment"] {
		if rePreload.MatchString(env) {
			e.Hints = append(e.Hints, HintPreload)
		}
	}
	return e
}

// ---- cron

var reCronVar = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\s*=`)

// cronCommand is the command of a crontab line; user: system crontabs
// name a user before it.
func cronCommand(line string, user bool) (string, bool) {
	l := strings.TrimSpace(line)
	if l == "" || l[0] == '#' || reCronVar.MatchString(l) {
		return "", false
	}
	f := strings.Fields(l)
	n := 5
	if strings.HasPrefix(f[0], "@") {
		n = 1
	}
	if user {
		n++
	}
	if len(f) <= n {
		return "", false
	}
	// keep the original spacing of the command
	rest := l
	for i := 0; i < n; i++ {
		rest = strings.TrimSpace(rest)
		rest = rest[len(strings.Fields(rest)[0]):]
	}
	return strings.TrimSpace(rest), true
}

func cron(env Env) []Entry {
	var es []Entry
	add := func(source, file string, lines []string, user bool) {
		for _, l := range lines {
			if c, ok := cronCommand(l, user); ok {
				e := Entry{Source: source, Name: strings.Join(strings.Fields(l)[:min(len(strings.Fields(l)), 5)], " "), Command: c, File: file, Enabled: true, Local: true}
				if strings.HasPrefix(strings.TrimSpace(l), "@") {
					e.Name = strings.Fields(l)[0]
				}
				if missing(c, env) {
					e.Hints = append(e.Hints, HintMissing)
				}
				es = append(es, e)
			}
		}
	}
	if env.Crontab != nil {
		if text, err := env.Crontab(); err == nil {
			add("cron (yours)", "", strings.Split(text, "\n"), false)
		}
	}
	add("cron (system)", env.sys("/etc/crontab"), readLines(env.sys("/etc/crontab")), true)
	ms, _ := filepath.Glob(env.sys("/etc/cron.d/*"))
	for _, m := range ms {
		add("cron (system)", m, readLines(m), true)
	}
	for _, period := range []string{"hourly", "daily", "weekly", "monthly"} {
		ms, _ := filepath.Glob(env.sys("/etc/cron." + period + "/*"))
		for _, m := range ms {
			if info, err := os.Stat(m); err == nil && info.Mode().IsRegular() {
				es = append(es, Entry{Source: "cron (system)", Name: "cron." + period, Command: m, File: m, Enabled: info.Mode()&0o111 != 0, Local: true})
			}
		}
	}
	return es
}

// ---- Hyprland's start lines

var reLuaStart = regexp.MustCompile(`\b(launch_on_start|exec_on_start|exec_once|exec_on_startup)\s*\((.*)\)\s*$`)

func hyprland(env Env) []Entry {
	var es []Entry
	dir := filepath.Join(env.Home, ".config", "hypr")
	confs, _ := filepath.Glob(filepath.Join(dir, "*.conf"))
	for _, c := range confs {
		for _, l := range readLines(c) {
			l = strings.TrimSpace(l)
			k, v, ok := strings.Cut(l, "=")
			if !ok || strings.HasPrefix(l, "#") {
				continue
			}
			if k = strings.TrimSpace(k); k == "exec-once" || k == "exec" {
				es = append(es, Entry{Source: "Hyprland", Name: k, Command: strings.TrimSpace(v), File: c, Enabled: true, Local: true})
			}
		}
	}
	luas, _ := filepath.Glob(filepath.Join(dir, "*.lua"))
	for _, c := range luas {
		for _, l := range readLines(c) {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "--") {
				continue
			}
			if m := reLuaStart.FindStringSubmatch(t); m != nil {
				es = append(es, Entry{Source: "Hyprland", Name: m[1], Command: m[2], File: c, Enabled: true, Local: true})
			}
		}
	}
	return es
}

// ---- shell start files: listed, with their lines worth a look

func shells(env Env) []Entry {
	var es []Entry
	for _, n := range []string{".bashrc", ".bash_profile", ".bash_login", ".profile", ".zshrc", ".zprofile", ".zshenv", ".zlogin", ".config/fish/config.fish"} {
		p := filepath.Join(env.Home, filepath.FromSlash(n))
		lines := readLines(p)
		if lines == nil {
			continue
		}
		e := Entry{Source: "shell start", Name: n, File: p, Enabled: true, Local: true}
		for _, l := range lines {
			t := strings.TrimSpace(l)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			if h := Hints(t); len(h) > 0 {
				if e.Command == "" {
					e.Command = t
				}
				e.Hints = append(e.Hints, h...)
			}
		}
		e.Hints = dedupe(e.Hints)
		es = append(es, e)
	}
	// LD_PRELOAD set for the whole session
	ms, _ := filepath.Glob(filepath.Join(env.Home, ".config", "environment.d", "*.conf"))
	for _, m := range append(ms, filepath.Join(env.Home, ".pam_environment")) {
		for _, l := range readLines(m) {
			if strings.Contains(l, "LD_PRELOAD") && !strings.HasPrefix(strings.TrimSpace(l), "#") {
				es = append(es, Entry{Source: "session environment", Name: filepath.Base(m), Command: strings.TrimSpace(l), File: m, Enabled: true, Local: true, Hints: []string{HintPreload}})
			}
		}
	}
	return es
}

// ---- SSH keys that may log in as you

var reKeyType = regexp.MustCompile(`(^|\s)(ssh-(rsa|dss|ed25519)|ecdsa-sha2-\S+|sk-\S+@openssh\.com)\s+\S+`)

func sshKeys(env Env) []Entry {
	var es []Entry
	for _, n := range []string{"authorized_keys", "authorized_keys2"} {
		p := filepath.Join(env.Home, ".ssh", n)
		lines := readLines(p)
		if lines == nil {
			continue
		}
		for _, l := range lines {
			t := strings.TrimSpace(l)
			if t == "" || t[0] == '#' {
				continue
			}
			loc := reKeyType.FindStringIndex(t)
			if loc == nil {
				continue
			}
			opts := strings.TrimSpace(t[:loc[0]])
			keyType := strings.Fields(t[loc[0]:])[0]
			comment := strings.TrimSpace(t[loc[1]:])
			if comment == "" {
				comment = keyType
			}
			e := Entry{Source: "SSH keys", Name: comment, Command: keyType, File: p, Enabled: true, Local: true}
			if opts != "" {
				e.Command = opts + " " + keyType
				if c := regexp.MustCompile(`command="((?:[^"\\]|\\.)*)"`).FindStringSubmatch(opts); c != nil {
					e.Hints = append(e.Hints, HintCommand)
					e.Hints = append(e.Hints, Hints(c[1])...)
				}
			}
			es = append(es, e)
		}
	}
	return es
}

// ---- /etc/ld.so.preload: a library loaded into every program

func preload(env Env) []Entry {
	p := env.sys("/etc/ld.so.preload")
	var libs []string
	for _, l := range readLines(p) {
		if t := strings.TrimSpace(l); t != "" && t[0] != '#' {
			libs = append(libs, t)
		}
	}
	if len(libs) == 0 {
		return nil
	}
	return []Entry{{Source: "ld.so.preload", Name: "ld.so.preload", Command: strings.Join(libs, " "), File: p, Enabled: true, Local: true, Hints: []string{HintPreload}}}
}
