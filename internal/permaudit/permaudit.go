// Package permaudit looks for loose permissions and weak keys: an SSH
// folder or key others can read, private keys without a passphrase, old
// key types, credential files others can read, folders in PATH others
// can write to, world-writable files in the home folder, and setuid
// programs in unusual places.
package permaudit

import (
	"bytes"
	"crypto/dsa"
	"crypto/rsa"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Severity orders findings.
type Severity int

const (
	Info Severity = iota
	Medium
	High
)

// The problems, in English; the UI translates them.
const (
	SSHDirOpen      = "the SSH folder can be read or changed by others"
	KeyReadable     = "a private key others can read"
	KeyNoPassphrase = "a private key without a passphrase"
	KeyWeakDSA      = "a DSA key: no longer accepted by OpenSSH"
	KeyWeakRSA      = "an RSA key shorter than 2048 bits"
	AuthKeysOpen    = "authorized_keys can be changed by others"
	CredReadable    = "a file with credentials others can read"
	PathWritable    = "a folder in PATH others can write to: they could put programs there you would run"
	PathRelative    = "PATH has a relative entry (. or empty): programs in the current folder are run"
	HomeOpen        = "your home folder can be changed by others"
	WorldWritable   = "a file anyone can change"
	SetuidOdd       = "a setuid or setgid program in an unusual place"

	// ClosedHome explains a lowered finding
	ClosedHome = "others cannot reach it now: your home folder is closed to them"
)

// Finding is one problem.
type Finding struct {
	Path     string
	Problem  string
	Detail   string
	Severity Severity
	Mode     fs.FileMode
	Fix      fs.FileMode // the mode that fixes it; 0: no fix by chmod
}

// Env says where to look.
type Env struct {
	Home string
	Path string // the PATH value
	// SetuidDirs are searched for setuid programs (nil: none); a program
	// outside Usual is reported
	SetuidDirs []string
	Usual      []string
	// Limit caps how many entries of the home folder are walked
	Limit int
}

// Default is the real environment.
func Default() Env {
	home, _ := os.UserHomeDir()
	env := Env{Home: home, Path: os.Getenv("PATH"), Limit: 300000}
	if runtime.GOOS != "windows" {
		env.SetuidDirs = []string{"/usr/local", "/opt", "/tmp", "/var/tmp", "/dev/shm", home}
		env.Usual = []string{"/usr/bin", "/usr/sbin", "/usr/lib", "/usr/libexec", "/bin", "/sbin"}
	}
	return env
}

// Audit runs every check.
func Audit(env Env) []Finding {
	var out []Finding
	out = append(out, sshChecks(env)...)
	out = append(out, credChecks(env)...)
	out = append(out, pathChecks(env)...)
	if runtime.GOOS != "windows" {
		out = append(out, homeChecks(env)...)
		out = append(out, setuidChecks(env)...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Severity != out[j].Severity {
			return out[i].Severity > out[j].Severity
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// unix tells whether modes mean anything (not on Windows).
var unix = runtime.GOOS != "windows"

func sshChecks(env Env) []Finding {
	var out []Finding
	dir := filepath.Join(env.Home, ".ssh")
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil
	}
	if unix && info.Mode().Perm()&0o077 != 0 {
		out = append(out, Finding{Path: dir, Problem: SSHDirOpen, Severity: High, Mode: info.Mode().Perm(), Fix: 0o700})
	}
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		p := filepath.Join(dir, e.Name())
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			continue
		}
		perm := info.Mode().Perm()
		if e.Name() == "authorized_keys" || e.Name() == "authorized_keys2" || e.Name() == "config" {
			if unix && perm&0o022 != 0 {
				prob := AuthKeysOpen
				if e.Name() == "config" {
					prob = SSHDirOpen
				}
				out = append(out, Finding{Path: p, Problem: prob, Severity: High, Mode: perm, Fix: perm &^ 0o022})
			}
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil || !bytes.Contains(data, []byte("PRIVATE KEY-----")) {
			continue
		}
		if unix && perm&0o077 != 0 {
			out = append(out, Finding{Path: p, Problem: KeyReadable, Severity: High, Mode: perm, Fix: 0o600})
		}
		out = append(out, keyChecks(p, data)...)
	}
	return out
}

// keyChecks looks at a private key: passphrase, type, size.
func keyChecks(p string, data []byte) []Finding {
	var out []Finding
	key, err := ssh.ParseRawPrivateKey(data)
	var missing *ssh.PassphraseMissingError
	switch {
	case errors.As(err, &missing):
		if missing.PublicKey != nil {
			out = append(out, weakPublic(p, missing.PublicKey)...)
		}
		return out // protected: good
	case err != nil:
		return nil // not a key ssh reads
	}
	out = append(out, Finding{Path: p, Problem: KeyNoPassphrase, Severity: Medium,
		Detail: "ssh-keygen -p -f " + p})
	switch k := key.(type) {
	case *dsa.PrivateKey:
		out = append(out, Finding{Path: p, Problem: KeyWeakDSA, Severity: Medium})
	case *rsa.PrivateKey:
		if bits := k.N.BitLen(); bits < 2048 {
			out = append(out, Finding{Path: p, Problem: KeyWeakRSA, Severity: Medium, Detail: fmt.Sprintf("%d bits", bits)})
		}
	}
	return out
}

func weakPublic(p string, pub ssh.PublicKey) []Finding {
	switch pub.Type() {
	case ssh.KeyAlgoDSA: //nolint:staticcheck // reported, not used
		return []Finding{{Path: p, Problem: KeyWeakDSA, Severity: Medium}}
	case ssh.KeyAlgoRSA:
		if cp, ok := pub.(ssh.CryptoPublicKey); ok {
			if rk, ok := cp.CryptoPublicKey().(*rsa.PublicKey); ok && rk.N.BitLen() < 2048 {
				return []Finding{{Path: p, Problem: KeyWeakRSA, Severity: Medium, Detail: fmt.Sprintf("%d bits", rk.N.BitLen())}}
			}
		}
	}
	return nil
}

// credFiles hold passwords or tokens and should be the user's alone.
var credFiles = []string{".netrc", ".pgpass", ".my.cnf", ".aws/credentials", ".kube/config", ".docker/config.json",
	".config/gh/hosts.yml", ".git-credentials", ".npmrc", ".pypirc", ".config/rclone/rclone.conf", ".s3cfg", ".boto"}

func credChecks(env Env) []Finding {
	if !unix {
		return nil
	}
	var out []Finding
	for _, n := range credFiles {
		p := filepath.Join(env.Home, filepath.FromSlash(n))
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			sev := Medium
			if perm&0o004 != 0 {
				sev = High
			}
			out = append(out, Finding{Path: p, Problem: CredReadable, Severity: sev, Mode: perm, Fix: perm &^ 0o077})
		}
	}
	for _, n := range []string{".gnupg"} {
		p := filepath.Join(env.Home, n)
		if info, err := os.Stat(p); err == nil && info.IsDir() && info.Mode().Perm()&0o077 != 0 {
			out = append(out, Finding{Path: p, Problem: CredReadable, Severity: Medium, Mode: info.Mode().Perm(), Fix: 0o700})
		}
	}
	return out
}

func pathChecks(env Env) []Finding {
	var out []Finding
	seen := map[string]bool{}
	for _, d := range filepath.SplitList(env.Path) {
		if d == "" || d == "." || !filepath.IsAbs(d) {
			if !seen["."] {
				seen["."] = true
				out = append(out, Finding{Path: d, Problem: PathRelative, Severity: High})
			}
			continue
		}
		if seen[d] || !unix {
			continue
		}
		seen[d] = true
		info, err := os.Stat(d) // a link's target counts
		if err != nil || !info.IsDir() {
			continue
		}
		perm := info.Mode().Perm()
		// the sticky bit does not help here: others can still add files
		if perm&0o002 != 0 || (perm&0o020 != 0 && groupShared(info)) {
			out = append(out, Finding{Path: d, Problem: PathWritable, Severity: High, Mode: perm, Fix: perm &^ 0o022})
		}
	}
	return out
}

func homeChecks(env Env) []Finding {
	var out []Finding
	closed := false // others cannot pass through the home folder
	if info, err := os.Stat(env.Home); err == nil {
		perm := info.Mode().Perm()
		if perm&0o002 != 0 || (perm&0o020 != 0 && groupShared(info)) {
			out = append(out, Finding{Path: env.Home, Problem: HomeOpen, Severity: High, Mode: perm, Fix: perm &^ 0o022})
		}
		closed = perm&0o001 == 0 && (perm&0o010 == 0 || !groupShared(info))
	}
	skip := map[string]bool{".cache": true, "node_modules": true, ".git": true, ".npm": true, ".cargo": true, "go": true, ".rustup": true, ".local/share/containers": true, ".local/share/Steam": true, ".var": true, ".gradle": true, ".m2": true}
	n := 0
	limit := env.Limit
	if limit == 0 {
		limit = 300000
	}
	_ = filepath.WalkDir(env.Home, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if n++; n > limit {
			return filepath.SkipAll
		}
		rel, _ := filepath.Rel(env.Home, p)
		if d.IsDir() && (skip[d.Name()] || skip[filepath.ToSlash(rel)]) {
			return filepath.SkipDir
		}
		if d.Type()&fs.ModeSymlink != 0 || rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		perm := info.Mode().Perm()
		if perm&0o002 != 0 && !(d.IsDir() && info.Mode()&fs.ModeSticky != 0) {
			f := Finding{Path: p, Problem: WorldWritable, Severity: Medium, Mode: perm, Fix: perm &^ 0o002}
			if closed {
				f.Severity, f.Detail = Info, ClosedHome
			}
			out = append(out, f)
		}
		if info.Mode()&(fs.ModeSetuid|fs.ModeSetgid) != 0 && info.Mode().IsRegular() {
			out = append(out, Finding{Path: p, Problem: SetuidOdd, Severity: High, Mode: info.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid), Fix: perm})
		}
		return nil
	})
	return out
}

func setuidChecks(env Env) []Finding {
	var out []Finding
	for _, root := range env.SetuidDirs {
		if root == env.Home || root == "" {
			continue // done with the home folder
		}
		n := 0
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if n++; n > 200000 {
				return filepath.SkipAll
			}
			if !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if err != nil || info.Mode()&(fs.ModeSetuid|fs.ModeSetgid) == 0 {
				return nil
			}
			for _, u := range env.Usual {
				if strings.HasPrefix(p, u+string(filepath.Separator)) {
					return nil
				}
			}
			out = append(out, Finding{Path: p, Problem: SetuidOdd, Severity: High, Mode: info.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid)})
			return nil
		})
	}
	return out
}

// Fix sets a finding's mode. Only what is the user's own can be fixed.
func Fix(f Finding) error {
	if f.Fix == 0 {
		return errors.New("no fix by permissions")
	}
	return os.Chmod(f.Path, f.Fix)
}
