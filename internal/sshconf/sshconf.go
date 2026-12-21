// Package sshconf reads OpenSSH's client configuration (~/.ssh/config)
// the way ssh does: for each setting the first value found wins, going
// through the Host blocks whose patterns match the name in file order,
// so "Host *" defaults written at the end fill in what is not set above.
package sshconf

import (
	"bufio"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// Forward is one port forwarding: LocalForward (-L) or RemoteForward (-R).
type Forward struct {
	Bind   string // [address:]port listened on: here for -L, on the server for -R
	Target string // host:port connected to: from the server for -L, from here for -R
}

// Host is what the configuration says for one name.
type Host struct {
	Alias          string
	HostName       string // the name or address to connect to (the alias when not set)
	User           string
	Port           int
	IdentityFiles  []string
	ProxyJump      string // [user@]host[:port][,…]
	LocalForwards  []Forward
	RemoteForwards []Forward
}

type block struct {
	patterns []string
	opts     [][2]string // keyword (lower case), value, in order
}

// Config is a parsed configuration.
type Config struct {
	blocks []block
	order  []string // concrete Host names in file order
}

// Default is ~/.ssh/config; a missing file gives an empty Config.
func Default() (*Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return &Config{}, nil
	}
	return Parse(filepath.Join(home, ".ssh", "config"))
}

// Parse reads a configuration file and the files it includes.
func Parse(file string) (*Config, error) {
	c := &Config{blocks: []block{{patterns: []string{"*"}}}} // before any Host: for all
	if err := c.read(file, filepath.Dir(file), 0); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return c, nil
}

func (c *Config) read(file, sshDir string, depth int) error {
	if depth > 8 {
		return nil // Include loops
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	skip := false // inside a Match block: its conditions are not checked here
	for sc.Scan() {
		key, args := split(sc.Text())
		if key == "" {
			continue
		}
		switch key {
		case "host":
			skip = false
			c.blocks = append(c.blocks, block{patterns: args})
			for _, p := range args {
				if !strings.ContainsAny(p, "*?!") && !c.has(p) {
					c.order = append(c.order, p)
				}
			}
			continue
		case "match":
			skip = true
			continue
		case "include":
			for _, a := range args {
				a = expandHome(a)
				if !filepath.IsAbs(a) {
					a = filepath.Join(sshDir, a)
				}
				ms, _ := filepath.Glob(a)
				for _, m := range ms {
					c.read(m, sshDir, depth+1)
				}
			}
			continue
		}
		if skip || len(args) == 0 {
			continue
		}
		b := &c.blocks[len(c.blocks)-1]
		b.opts = append(b.opts, [2]string{key, strings.Join(args, " ")})
	}
	return sc.Err()
}

func (c *Config) has(name string) bool {
	for _, n := range c.order {
		if n == name {
			return true
		}
	}
	return false
}

// split reads "Keyword value…" or "Keyword=value", with double quotes.
func split(line string) (string, []string) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return "", nil
	}
	i := strings.IndexAny(line, " \t=")
	if i < 0 {
		return strings.ToLower(line), nil
	}
	key := strings.ToLower(line[:i])
	rest := strings.TrimLeft(line[i:], " \t")
	rest = strings.TrimLeft(strings.TrimPrefix(rest, "="), " \t")
	var args []string
	var cur strings.Builder
	quoted, have := false, false
	for _, r := range rest {
		switch {
		case r == '"':
			quoted = !quoted
			have = true
		case (r == ' ' || r == '\t') && !quoted:
			if have {
				args = append(args, cur.String())
				cur.Reset()
				have = false
			}
		case r == '#' && !quoted && !have:
			return key, args // a comment after the values
		default:
			cur.WriteRune(r)
			have = true
		}
	}
	if have {
		args = append(args, cur.String())
	}
	return key, args
}

// match tells whether a Host line's patterns take name: one pattern
// matches and no negated one does.
func match(patterns []string, name string) bool {
	ok := false
	for _, p := range patterns {
		neg := strings.HasPrefix(p, "!")
		p = strings.TrimPrefix(p, "!")
		m, _ := path.Match(strings.ToLower(p), strings.ToLower(name))
		if m && neg {
			return false
		}
		ok = ok || m
	}
	return ok
}

// Hosts are the names written in Host lines (no patterns), in file order.
func (c *Config) Hosts() []string { return append([]string(nil), c.order...) }

// Resolve gives the settings for a name.
func (c *Config) Resolve(alias string) Host {
	h := Host{Alias: alias}
	seen := map[string]bool{}
	for _, b := range c.blocks {
		if !match(b.patterns, alias) {
			continue
		}
		for _, o := range b.opts {
			key, val := o[0], o[1]
			switch key {
			case "identityfile":
				h.IdentityFiles = append(h.IdentityFiles, val) // these add up
				continue
			case "localforward", "remoteforward":
				if fw, ok := forward(val); ok {
					if key == "localforward" {
						h.LocalForwards = append(h.LocalForwards, fw)
					} else {
						h.RemoteForwards = append(h.RemoteForwards, fw)
					}
				}
				continue
			}
			if seen[key] {
				continue // the first value wins
			}
			seen[key] = true
			switch key {
			case "hostname":
				h.HostName = val
			case "user":
				h.User = val
			case "port":
				h.Port, _ = strconv.Atoi(val)
			case "proxyjump":
				if !strings.EqualFold(val, "none") {
					h.ProxyJump = val
				}
			}
		}
	}
	if h.HostName == "" {
		h.HostName = alias
	} else {
		h.HostName = strings.ReplaceAll(h.HostName, "%h", alias)
	}
	for i, f := range h.IdentityFiles {
		h.IdentityFiles[i] = tokens(f, h)
	}
	return h
}

// forward reads "[bind_address:]port host:hostport" (also with brackets
// for IPv6, and "port" alone with a target).
func forward(val string) (Forward, bool) {
	f := strings.Fields(val)
	if len(f) != 2 {
		return Forward{}, false
	}
	bind := f[0]
	if _, err := strconv.Atoi(bind); err == nil {
		bind = "localhost:" + bind
	}
	return Forward{Bind: bind, Target: f[1]}, true
}

// tokens expands ~ and %d (home), %u (local user), %h (host name), %r
// (remote user) of an IdentityFile.
func tokens(s string, h Host) string {
	s = expandHome(s)
	home, _ := os.UserHomeDir()
	user := os.Getenv("USER")
	if user == "" {
		user = os.Getenv("USERNAME")
	}
	r := strings.NewReplacer("%d", home, "%u", user, "%h", h.HostName, "%r", h.User, "%%", "%")
	return r.Replace(s)
}

func expandHome(s string) string {
	if s == "~" || strings.HasPrefix(s, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, s[1:])
		}
	}
	return s
}
