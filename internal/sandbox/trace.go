package sandbox

import (
	"bufio"
	"bytes"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"twinfm/internal/maldoc"
)

// What a program did, from strace's trace (Linux, strace installed): the
// programs it started, the files it read, wrote, deleted and renamed, the
// connections it tried. Only what the trace shows is told; a finding is
// made only of what plain programs do not do (reading private keys and
// browser profiles, writing where programs start at login, tracing other
// processes).

// traceCalls are the system calls traced; "?" lets strace skip a call the
// processor does not have (open on arm64).
var traceCalls = []string{"execve", "execveat", "open", "openat", "openat2", "creat", "unlink", "unlinkat",
	"rename", "renameat", "renameat2", "mkdir", "mkdirat", "rmdir", "chdir", "fchdir", "connect",
	"clone", "clone3", "fork", "vfork", "ptrace"}

// straceArgs are strace's words before the command: fd 3 is the trace,
// closed by a shell before the program starts so it cannot write there.
func straceArgs(strace string) []string {
	var calls []string
	for _, c := range traceCalls {
		calls = append(calls, "?"+c)
	}
	return []string{strace, "-f", "-qq", "-y", "-s", "256", "-o", "/dev/fd/3", "-e", "trace=" + strings.Join(calls, ","),
		"--", "/bin/sh", "-c", `exec 3>&-; exec "$@"`, "sh"}
}

// Exec is a program the traced one started.
type Exec struct {
	Path string
	Args []string
	OK   bool
}

// Connect is a connection tried.
type Connect struct {
	To  string // 192.0.2.1:80, [2001:db8::1]:443, /run/x.sock
	OK  bool
	Err string // ENETUNREACH…
}

// Trace is what the program did.
type Trace struct {
	Execs     []Exec
	Read      []string // files opened to read (not the system's)
	System    int      // files of /usr, /etc, /proc, /dev read
	Written   []string // files opened to write or made
	Deleted   []string
	Renamed   [][2]string
	Refused   []string // writes the sandbox refused
	Connects  []Connect
	Processes int // processes and threads started
	Findings  []maldoc.Finding
	Events    int
}

var (
	lineRe   = regexp.MustCompile(`^(\d+)\s+(.*)$`)
	callRe   = regexp.MustCompile(`^([a-z0-9_]+)\((.*)\)\s+=\s+(-?\d+|\?|0x[0-9a-f]+)(.*)$`)
	resumeRe = regexp.MustCompile(`^<\.\.\. ([a-z0-9_]+) resumed>(.*)$`)
	errnoRe  = regexp.MustCompile(`^(?:<[^>]*>)?\s*([A-Z][A-Z0-9_]+)`)
	fdPathRe = regexp.MustCompile(`^-?\d+<(.*)>$`)
)

// splitArgs splits strace's arguments at the commas outside quotes,
// brackets and braces.
func splitArgs(s string) []string {
	var out []string
	depth, start, inq := 0, 0, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inq:
			if c == '\\' {
				i++
			} else if c == '"' {
				inq = false
			}
		case c == '"':
			inq = true
		case c == '[' || c == '{' || c == '(':
			depth++
		case c == ']' || c == '}' || c == ')':
			depth--
		case c == ',' && depth == 0:
			out = append(out, strings.TrimSpace(s[start:i]))
			start = i + 1
		}
	}
	if t := strings.TrimSpace(s[start:]); t != "" {
		out = append(out, t)
	}
	return out
}

// str is the text of a quoted argument ("…" cut by strace is kept cut).
func str(a string) string {
	a = strings.TrimSuffix(a, "...")
	if i := strings.LastIndex(a, `"`); i > 0 && strings.HasPrefix(a, `"`) {
		a = a[:i+1]
	}
	if s, err := strconv.Unquote(a); err == nil {
		return s
	}
	return strings.Trim(a, `"`)
}

// dirOf is the folder an *at call works in: AT_FDCWD, or an fd strace
// gave the path of (-y).
func dirOf(a, cwd string) string {
	if m := fdPathRe.FindStringSubmatch(a); m != nil {
		return m[1]
	}
	return cwd
}

func abs(dir, p string) string {
	if p == "" || strings.HasPrefix(p, "/") {
		return path.Clean(p)
	}
	return path.Join(dir, p)
}

// quietDevice: /dev/null and the terminal, where output goes away.
func quietDevice(p string) bool {
	switch p {
	case "/dev/null", "/dev/zero", "/dev/full", "/dev/tty", "/dev/stdout", "/dev/stderr", "/dev/stdin":
		return true
	}
	return strings.HasPrefix(p, "/dev/fd/") || strings.HasPrefix(p, "/proc/self/fd/")
}

func systemPath(p string) bool {
	for _, pre := range []string{"/usr/", "/etc/", "/proc/", "/dev/", "/sys/", "/lib", "/bin/", "/sbin/"} {
		if strings.HasPrefix(p, pre) {
			return true
		}
	}
	return false
}

// secrets are paths of what thieving programs look for; a plain program
// does not open them.
var secrets = []struct{ part, what string }{
	{"/.ssh/id_", "an SSH private key"},
	{"/.gnupg/", "GnuPG keys"},
	{"/.aws/credentials", "Amazon cloud keys"},
	{"/.config/gcloud/", "Google cloud keys"},
	{"/.kube/config", "Kubernetes keys"},
	{"/.docker/config.json", "Docker registry passwords"},
	{"/.netrc", "saved passwords (.netrc)"},
	{"/.git-credentials", "git passwords"},
	{"/.password-store/", "a password store"},
	{"/.local/share/keyrings/", "the system keyring"},
	{"/.mozilla/firefox/", "a Firefox profile (passwords, cookies)"},
	{"/.config/google-chrome/", "a Chrome profile (passwords, cookies)"},
	{"/.config/chromium/", "a Chromium profile (passwords, cookies)"},
	{"/.config/BraveSoftware/", "a Brave profile (passwords, cookies)"},
	{"/.config/discord/", "Discord's session"},
	{"/.local/share/TelegramDesktop/", "Telegram's session"},
	{"/.electrum/", "a Bitcoin wallet (Electrum)"},
	{"/.bitcoin/", "a Bitcoin wallet"},
	{"/.ethereum/keystore", "an Ethereum wallet"},
	{"/.config/Exodus/", "a crypto wallet (Exodus)"},
	{"/etc/shadow", "the system's password hashes"},
}

// startup are places where a program written makes it start again.
var startup = []string{"/.bashrc", "/.bash_profile", "/.profile", "/.zshrc", "/.zprofile", "/.config/autostart/",
	"/.config/systemd/user/", "/.ssh/authorized_keys", "/etc/cron", "/var/spool/cron", "/etc/systemd/",
	"/etc/profile.d/", "/etc/rc.local", "/etc/ld.so.preload", "/etc/xdg/autostart/"}

func secretOf(p string) string {
	for _, s := range secrets {
		if strings.Contains(p, s.part) {
			return s.what
		}
	}
	return ""
}

func startupPlace(p string) bool {
	for _, s := range startup {
		if strings.Contains(p, s) {
			return true
		}
	}
	return false
}

var (
	inetRe  = regexp.MustCompile(`sin_port=htons\((\d+)\).*sin_addr=inet_addr\("([^"]+)"\)`)
	inet6Re = regexp.MustCompile(`sin6_port=htons\((\d+)\).*inet_pton\(AF_INET6,\s*"([^"]+)"`)
	unixRe  = regexp.MustCompile(`sun_path=(@?"[^"]*")`)
)

func sockAddr(a string) string {
	if m := inetRe.FindStringSubmatch(a); m != nil {
		return m[2] + ":" + m[1]
	}
	if m := inet6Re.FindStringSubmatch(a); m != nil {
		return "[" + m[2] + "]:" + m[1]
	}
	if m := unixRe.FindStringSubmatch(a); m != nil {
		return strings.ReplaceAll(m[1], `"`, "")
	}
	return ""
}

type uniq struct {
	seen map[string]bool
	list *[]string
}

func (u uniq) add(s string) {
	if !u.seen[s] {
		u.seen[s] = true
		*u.list = append(*u.list, s)
	}
}

// ParseTrace reads strace's output (-f -y). Events before the program
// itself starts (the shell that closes the trace's fd) are left out.
func ParseTrace(out []byte, cwd string) *Trace {
	t := &Trace{}
	cwds := map[int]string{}
	pending := map[int]string{}
	read, written, deleted, refused := uniq{map[string]bool{}, &t.Read}, uniq{map[string]bool{}, &t.Written},
		uniq{map[string]bool{}, &t.Deleted}, uniq{map[string]bool{}, &t.Refused}
	systemSeen := map[string]bool{}
	secretSeen := map[string]bool{}
	root, started := -1, false
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		m := lineRe.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		pid, _ := strconv.Atoi(m[1])
		rest := m[2]
		if root < 0 {
			root = pid
		}
		if i := strings.Index(rest, " <unfinished ...>"); i >= 0 {
			pending[pid] = rest[:i]
			continue
		}
		if r := resumeRe.FindStringSubmatch(rest); r != nil {
			rest = pending[pid] + r[2]
			delete(pending, pid)
		}
		c := callRe.FindStringSubmatch(rest)
		if c == nil {
			continue
		}
		call, args, ret, tail := c[1], splitArgs(c[2]), c[3], c[4]
		ok := !strings.HasPrefix(ret, "-")
		errno := ""
		if !ok {
			if e := errnoRe.FindStringSubmatch(strings.TrimSpace(tail)); e != nil {
				errno = e[1]
			}
		}
		dir, has := cwds[pid]
		if !has {
			dir = cwd
		}
		// the wrapper shell: until it starts the program (its second execve)
		if !started {
			if pid == root && (call == "execve" || call == "execveat") && ok {
				if len(args) > 1 && !strings.Contains(args[1], `exec 3>&-`) {
					started = true
				}
			}
			if !started {
				continue
			}
		}
		t.Events++
		switch call {
		case "execve", "execveat":
			p, av := "", ""
			if call == "execve" && len(args) > 1 {
				p, av = str(args[0]), args[1]
			} else if len(args) > 2 {
				p, av = abs(dirOf(args[0], dir), str(args[1])), args[2]
			}
			var words []string
			for _, w := range splitArgs(strings.TrimSuffix(strings.TrimPrefix(av, "["), "]")) {
				words = append(words, str(w))
			}
			// a program looked for in the PATH folders where it is not is
			// left out: only one that ran, or that was there and failed
			if !ok && errno == "ENOENT" {
				continue
			}
			t.Execs = append(t.Execs, Exec{Path: abs(dir, p), Args: words, OK: ok})
		case "open", "openat", "openat2", "creat":
			var p, flags string
			switch call {
			case "open":
				if len(args) > 1 {
					p, flags = abs(dir, str(args[0])), args[1]
				}
			case "creat":
				if len(args) > 0 {
					p, flags = abs(dir, str(args[0])), "O_CREAT|O_WRONLY"
				}
			default:
				if len(args) > 2 {
					p, flags = abs(dirOf(args[0], dir), str(args[1])), args[2]
				}
			}
			if p == "" {
				continue
			}
			if what := secretOf(p); what != "" && !secretSeen[p] {
				secretSeen[p] = true
				res := "it was there"
				switch {
				case errno == "ENOENT":
					res = "it was not there"
				case !ok:
					res = errno
				}
				t.Findings = append(t.Findings, maldoc.Finding{Level: maldoc.Bad, Text: "it tried to open %s: %s (%s)", Args: []any{what, p, res}})
			}
			write := strings.Contains(flags, "O_WRONLY") || strings.Contains(flags, "O_RDWR") || strings.Contains(flags, "O_CREAT")
			switch {
			case strings.Contains(flags, "O_DIRECTORY"), quietDevice(p):
			case write && ok:
				written.add(p)
			case write && (errno == "EACCES" || errno == "EROFS" || errno == "EPERM"):
				refused.add(p)
			case !write && ok && systemPath(p):
				if !systemSeen[p] {
					systemSeen[p] = true
					t.System++
				}
			case !write && ok:
				read.add(p)
			}
			if write && startupPlace(p) {
				t.Findings = append(t.Findings, maldoc.Finding{Level: maldoc.Bad, Text: "it tried to write where programs start from at login or by schedule: %s", Args: []any{p}})
			}
		case "unlink", "unlinkat", "rmdir":
			var p string
			if call == "unlinkat" && len(args) > 1 {
				p = abs(dirOf(args[0], dir), str(args[1]))
			} else if len(args) > 0 {
				p = abs(dir, str(args[0]))
			}
			if ok {
				deleted.add(p)
			} else if errno == "EACCES" || errno == "EROFS" || errno == "EPERM" {
				refused.add(p)
			}
		case "rename", "renameat", "renameat2":
			var from, to string
			if call == "rename" && len(args) > 1 {
				from, to = abs(dir, str(args[0])), abs(dir, str(args[1]))
			} else if len(args) > 3 {
				from, to = abs(dirOf(args[0], dir), str(args[1])), abs(dirOf(args[2], dir), str(args[3]))
			}
			if ok {
				t.Renamed = append(t.Renamed, [2]string{from, to})
			} else if errno == "EACCES" || errno == "EROFS" || errno == "EPERM" {
				refused.add(from)
			}
		case "chdir", "fchdir":
			if ok && len(args) > 0 {
				if call == "chdir" {
					cwds[pid] = abs(dir, str(args[0]))
				} else if d := dirOf(args[0], ""); d != "" {
					cwds[pid] = d
				}
			}
		case "clone", "clone3", "fork", "vfork":
			if n, err := strconv.Atoi(ret); err == nil && n > 0 {
				t.Processes++
				cwds[n] = dir
			}
		case "connect":
			if len(args) > 1 {
				to := sockAddr(args[1])
				if to == "" {
					continue
				}
				t.Connects = append(t.Connects, Connect{To: to, OK: ok || errno == "EINPROGRESS", Err: errno})
			}
		case "ptrace":
			req := ""
			if len(args) > 0 {
				req = args[0]
			}
			t.Findings = append(t.Findings, maldoc.Finding{Level: maldoc.Bad, Text: "it tried to trace a process (%s): debuggers do, and programs that read or change other programs' memory", Args: []any{req}})
		}
	}
	// many files renamed to one new ending: what ransomware does
	ends := map[string]int{}
	for _, r := range t.Renamed {
		if e := path.Ext(r[1]); e != "" && e != path.Ext(r[0]) {
			ends[e]++
		}
	}
	for e, n := range ends {
		if n >= 10 {
			t.Findings = append(t.Findings, maldoc.Finding{Level: maldoc.Bad, Text: "it renamed %d files to the ending %s: ransomware does this to the files it encrypts", Args: []any{n, e}})
		}
	}
	var net []string
	for _, c := range t.Connects {
		if !strings.HasPrefix(c.To, "/") && !strings.HasPrefix(c.To, "@") {
			net = append(net, c.To)
		}
	}
	if len(net) > 0 {
		sort.Strings(net)
		t.Findings = append(t.Findings, maldoc.Finding{Level: maldoc.Warn, Text: "it tried to connect over the network: %s", Args: []any{strings.Join(compact(net), ", ")}})
	}
	return t
}

func compact(s []string) []string {
	var out []string
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}

// String is the trace in a few words (for tests and the log).
func (t *Trace) String() string {
	return fmt.Sprintf("%d programs, %d read, %d written, %d deleted, %d renamed, %d connections", len(t.Execs), len(t.Read), len(t.Written), len(t.Deleted), len(t.Renamed), len(t.Connects))
}
