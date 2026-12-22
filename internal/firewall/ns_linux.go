package firewall

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// private loads a rule file into a new user and network namespace of
// this user and lists it as JSON: the computer's own rules stay as
// they are.
func private(ctx context.Context, path string, iptables, v6 bool) ([]byte, error) {
	// a rule may name an interface by its index (iif eth0), which must
	// exist to load: such names, from nft's errors, are made there as
	// dummy interfaces and the loading tried again
	var ifaces []string
	for range 32 {
		out, err := privateOnce(ctx, path, iptables, v6, ifaces)
		if err == nil || iptables {
			return out, err
		}
		n := missingIface(path, err.Error())
		if n == "" || slices.Contains(ifaces, n) {
			return nil, err
		}
		ifaces = append(ifaces, n)
	}
	return nil, errors.New("too many interfaces are named in the rules")
}

var (
	ifaceErr  = regexp.MustCompile(`:(\d+):(\d+)-(\d+): Error: Interface does not exist`)
	ifaceName = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,15}$`)
)

// missingIface finds the interface nft could not find, where its error
// points in the file.
func missingIface(path, msg string) string {
	m := ifaceErr.FindStringSubmatch(msg)
	if m == nil {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	ln, _ := strconv.Atoi(m[1])
	c1, _ := strconv.Atoi(m[2])
	c2, _ := strconv.Atoi(m[3])
	lines := strings.Split(string(b), "\n")
	if ln < 1 || ln > len(lines) || c1 < 1 || c2 > len(lines[ln-1]) || c1 > c2 {
		return ""
	}
	n := strings.Trim(lines[ln-1][c1-1:c2], `"`)
	if !ifaceName.MatchString(n) || n == "lo" {
		return ""
	}
	return n
}

func privateOnce(ctx context.Context, path string, iptables, v6 bool, ifaces []string) ([]byte, error) {
	load := `nft -f "$1"`
	if iptables {
		load = `iptables-restore < "$1"`
		if v6 {
			load = `ip6tables-restore < "$1"`
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	script := `f=$1; shift; for n; do ip link add "$n" type dummy 2>/dev/null; done; set -- "$f"; ` + load + ` >&2 && nft -j list ruleset`
	cmd := exec.CommandContext(ctx, "sh", append([]string{"-c", script, "sh", abs}, ifaces...)...)
	cmd.Dir = filepath.Dir(abs)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if errors.Is(err, syscall.EPERM) || strings.Contains(err.Error(), "operation not permitted") {
			return nil, errors.New("this system does not let programs make a private network namespace (user namespaces are off), where the rules would be loaded to be read")
		}
		if denied(msg) {
			// made, but without the rights to load rules in it: Ubuntu
			// 24.04 and later give unprivileged user namespaces no
			// capabilities (AppArmor's restrict_unprivileged_userns)
			return nil, errors.New("this system makes the private network namespace, where the rules would be loaded to be read, without the right to load rules in it (Ubuntu does so through AppArmor for programs that are not allowed user namespaces): " + msg)
		}
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return out.Bytes(), nil
}

// denied tells nft's and iptables' answers when they were not allowed to
// touch the namespace's rules, as opposed to a mistake in the file
func denied(msg string) bool {
	return strings.Contains(msg, "cache initialization failed: Operation not permitted") ||
		strings.Contains(msg, "Permission denied (you must be root)")
}
