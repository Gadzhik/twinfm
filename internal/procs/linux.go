package procs

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

// ProcRoot is where the processes' folders are (tests point it elsewhere).
var ProcRoot = "/proc"

// Unit is the systemd service a process runs in, from its cgroup: user
// tells a service of the user's own manager. "" when it is in none (a
// terminal's or a desktop app's scope) or there is no systemd.
func Unit(pid int32) (unit string, user bool) {
	b, err := os.ReadFile(fmt.Sprintf("%s/%d/cgroup", ProcRoot, pid))
	if err != nil {
		return "", false
	}
	return parseCgroup(string(b))
}

func parseCgroup(s string) (unit string, user bool) {
	for _, l := range strings.Split(s, "\n") {
		// cgroup v2: "0::/path"; v1 has the systemd hierarchy "1:name=systemd:/path"
		i := strings.LastIndex(l, ":")
		if i < 0 || !(strings.HasPrefix(l, "0::") || strings.Contains(l, "name=systemd:")) {
			continue
		}
		inUser := false
		for _, p := range strings.Split(l[i+1:], "/") {
			if strings.HasPrefix(p, "user@") && strings.HasSuffix(p, ".service") {
				inUser = true
				continue
			}
			if strings.HasSuffix(p, ".service") {
				unit, user = p, inUser
			}
		}
		if unit != "" {
			return unit, user
		}
	}
	return "", false
}

// OpenFile is a file a process holds open.
type OpenFile struct {
	FD     int
	Target string // a path, or socket:[…], pipe:[…], anon_inode:…
}

// OpenFiles lists the files process pid holds open (its fd folder), by
// number; it needs the right to read it (the user's own processes).
func OpenFiles(pid int32) ([]OpenFile, error) {
	dir := fmt.Sprintf("%s/%d/fd", ProcRoot, pid)
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []OpenFile
	for _, e := range es {
		n, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		t, err := os.Readlink(dir + "/" + e.Name())
		if err != nil {
			continue
		}
		out = append(out, OpenFile{FD: n, Target: t})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FD < out[j].FD })
	return out, nil
}

// IsPath tells an open file that is a file or folder, not a socket or a pipe.
func (o OpenFile) IsPath() bool { return strings.HasPrefix(o.Target, "/") }
