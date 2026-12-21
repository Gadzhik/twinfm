// Package autostart lists what starts by itself on this computer — the
// places programs, wanted or not, use to stay ("persistence"): on Linux
// the desktop's autostart files, enabled systemd units, cron, the
// window manager's start lines, shell start files, authorized SSH keys
// and ld.so.preload; on Windows the Run keys and the Startup folders.
//
// Each entry gets hints worth a look (a program in /tmp, a download
// piped to a shell…). Hints are not verdicts: most entries are the
// system's own.
package autostart

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Entry is one thing that starts by itself.
type Entry struct {
	Source  string    // where it is set: "XDG autostart", "systemd (user)"…
	Name    string    // its name there
	Command string    // what it runs
	File    string    // the file that sets it (to open or reveal)
	Enabled bool      // false: present but turned off
	Local   bool      // added on this computer (not installed with a package)
	Mod     time.Time // when File last changed
	Hints   []string  // reasons to look closer
}

// Env says where to look: real folders, or a test's.
type Env struct {
	Home string    // the user's home
	Root string    // "/" (tests: a folder standing for it)
	Now  time.Time // for "changed recently"
	// Crontab is the user's crontab ("crontab -l"); nil: not asked
	Crontab func() (string, error)
}

// recent is how new a change makes it worth a look.
const recent = 7 * 24 * time.Hour

// List lists the entries, by source then name.
func List(env Env) []Entry {
	if env.Now.IsZero() {
		env.Now = time.Now()
	}
	es := list(env)
	for i := range es {
		e := &es[i]
		e.Hints = append(e.Hints, Hints(e.Command)...)
		if e.File != "" && e.Mod.IsZero() {
			if info, err := os.Stat(e.File); err == nil {
				e.Mod = info.ModTime()
			}
		}
		if e.Enabled && !e.Mod.IsZero() && env.Now.Sub(e.Mod) < recent && e.Mod.Before(env.Now.Add(time.Hour)) {
			e.Hints = append(e.Hints, HintRecent)
		}
	}
	for i := range es {
		es[i].Hints = dedupe(es[i].Hints)
	}
	sort.SliceStable(es, func(i, j int) bool {
		if es[i].Source != es[j].Source {
			return es[i].Source < es[j].Source
		}
		return strings.ToLower(es[i].Name) < strings.ToLower(es[j].Name)
	})
	return es
}

// The hints, in English; the UI translates them.
const (
	HintTemp      = "runs from a temporary folder"
	HintDownloads = "runs from Downloads"
	HintHidden    = "runs a hidden file or one in a hidden folder"
	HintPipeShell = "pipes a download into a shell"
	HintEncoded   = "decodes and runs hidden text (base64, eval)"
	HintNetShell  = "opens a shell over the network"
	HintPreload   = "loads a library into every program (LD_PRELOAD)"
	HintMissing   = "the program it runs is missing"
	HintRecent    = "changed in the last 7 days"
	HintPowerShel = "runs hidden or encoded PowerShell"
	HintCommand   = "the key is limited to a command"
)

var (
	reTemp = regexp.MustCompile(`(?i)^(/tmp/|/var/tmp/|/dev/shm/|%temp%|.*\\temp\\|.*\\appdata\\local\\temp\\)`)
	reDown = regexp.MustCompile(`(?i)[/\\]downloads[/\\]`)
	rePipe = regexp.MustCompile(`(?i)\b(curl|wget|fetch)\b[^|;&]*\|\s*(sudo\s+)?(ba|z|da|k)?sh\b|\b(iwr|invoke-webrequest|downloadstring)\b.*\b(iex|invoke-expression)\b`)
	// eval alone is common (eval "$(fzf --bash)"); with a decoder or a
	// download it hides what runs
	reEncoded  = regexp.MustCompile(`(?i)base64\s+(-d|--decode)|\beval\b.*\b(base64|xxd|openssl\s+enc|curl|wget|rev)\b|frombase64string|\bpython[23]?\s+-c\s+["']?\s*import\s+base64`)
	reNetShell = regexp.MustCompile(`(?i)/dev/tcp/|\bnc(at)?\b[^|;&]*\s-[a-z]*e\s|\bsocat\b[^|;&]*exec:|\bbash\s+-i\b[^|;&]*>&`)
	rePreload  = regexp.MustCompile(`\bLD_PRELOAD\s*=`)
	rePSHidden = regexp.MustCompile(`(?i)powershell(\.exe)?\b.*\s-(w(indowstyle)?\s+hid|enc(odedcommand)?\s|e\s+[A-Za-z0-9+/=]{20,})`)
)

// Hints lists what in a command is worth a look.
func Hints(cmd string) []string {
	if strings.TrimSpace(cmd) == "" {
		return nil
	}
	var h []string
	add := func(ok bool, s string) {
		if ok {
			h = append(h, s)
		}
	}
	run, sourced := executed(cmd)
	add(reTemp.MatchString(run), HintTemp)
	add(reDown.MatchString(run), HintDownloads)
	add(hiddenPath(run, sourced), HintHidden)
	add(rePipe.MatchString(cmd), HintPipeShell)
	add(reEncoded.MatchString(cmd), HintEncoded)
	add(reNetShell.MatchString(cmd), HintNetShell)
	add(rePreload.MatchString(cmd), HintPreload)
	add(rePSHidden.MatchString(cmd), HintPowerShel)
	return h
}

// words splits a command line, keeping "quoted parts" whole.
func words(s string) []string {
	var out []string
	var cur strings.Builder
	quote := rune(0)
	in := false
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			quote, in = r, true
		case quote == 0 && (r == ' ' || r == '\t'):
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if in {
		out = append(out, cur.String())
	}
	return out
}

var reAssign = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// interpreters run the file named after them: that file is what runs.
var interpreters = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "fish": true, "python": true, "python3": true, "perl": true, "ruby": true, "node": true, "php": true, ".": true, "source": true, "exec": true, "nohup": true, "setsid": true}

// executed is the file a command runs: its program, or the script an
// interpreter is given; sourced is true for ". file" and "source file".
func executed(cmd string) (run string, sourced bool) {
	f := words(strings.TrimLeft(strings.TrimSpace(cmd), "-@+!:"))
	for i := 0; i < len(f); i++ {
		w := f[i]
		if reAssign.MatchString(w) || w == "export" || w == "local" { // VAR=x [prog]
			continue
		}
		base := w
		if j := strings.LastIndexAny(base, "/\\"); j >= 0 {
			base = base[j+1:]
		}
		if (interpreters[base] || base == "env") && i+1 < len(f) && !strings.HasPrefix(f[i+1], "-") {
			sourced = sourced || base == "." || base == "source"
			continue
		}
		return w, sourced
	}
	return "", sourced
}

// okHidden are the hidden folders programs are installed in on purpose
// (~/.local/bin, ~/.cargo/bin…): not a hint.
var okHidden = []string{"/.local/", "/.cargo/", "/.nvm/", "/.npm-global/", "/.deno/", "/.bun/", "/.volta/", "/.lmstudio/", "/.config/", "/.dotnet/", "/.pyenv/", "/.rbenv/", "/.sdkman/", "/.nix-profile/"}

// hiddenPath tells a hidden file, or one in a hidden folder, other than
// the usual ones; a sourced dotfile right in the home folder (. ~/.bashrc)
// is normal.
func hiddenPath(p string, sourced bool) bool {
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.TrimPrefix(strings.TrimPrefix(p, "~/"), "$HOME/")
	p = "/" + strings.TrimPrefix(p, "/")
	for _, ok := range okHidden {
		p = strings.ReplaceAll(p, ok, "/")
	}
	parts := strings.Split(p, "/")
	for i, c := range parts {
		if len(c) > 1 && c[0] == '.' && c != ".." {
			if sourced && i == len(parts)-1 {
				continue // . ~/.bashrc, . /etc/.something: read, not run
			}
			return true
		}
	}
	return false
}

// program is the first word of a command: the program it runs.
func program(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	for _, p := range []string{"env ", "/usr/bin/env "} {
		cmd = strings.TrimPrefix(cmd, p)
	}
	cmd = strings.TrimLeft(cmd, "-@+!:") // systemd's ExecStart prefixes
	if f := words(cmd); len(f) > 0 {
		return f[0]
	}
	return ""
}

// missing tells a command whose program, given by a full path, is not
// there.
func missing(cmd string, env Env) bool {
	p := program(cmd)
	if !filepath.IsAbs(p) || strings.ContainsAny(p, "$%*") {
		return false
	}
	if strings.HasPrefix(p, "/") && env.Root != "" && env.Root != "/" && !strings.HasPrefix(p, env.Home) {
		p = filepath.Join(env.Root, p)
	}
	_, err := os.Stat(p)
	return os.IsNotExist(err)
}

func dedupe(s []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range s {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
