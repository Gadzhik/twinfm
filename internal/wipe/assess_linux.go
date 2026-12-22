package wipe

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// Assess finds the file system of a path and the disks under it, from
// /proc/self/mountinfo and /sys/class/block.
func Assess(path string) Place {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		path = p
	}
	path, _ = filepath.Abs(path)
	fsType, source := mountOf("/proc/self/mountinfo", path)
	pl := Place{FS: fsType, CopyOnW: cowFS[fsType], Network: netFS[fsType] || strings.HasPrefix(source, "//"), Memory: fsType == "tmpfs" || fsType == "ramfs"}
	if pl.Memory || pl.Network || !strings.HasPrefix(source, "/dev/") {
		return pl
	}
	dev, err := filepath.EvalSymlinks(source)
	if err != nil {
		return pl
	}
	pl.Flash, pl.Encrypted = disks("/sys/class/block", filepath.Base(dev))
	return pl
}

// mountOf gives the type and source of the mount a path is on (the
// longest mount point it lies under).
func mountOf(mountinfo, path string) (fsType, source string) {
	f, err := os.Open(mountinfo)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	best := -1
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		// 36 35 98:0 /mnt1 /mnt/x rw,noatime master:1 - ext3 /dev/root rw
		l := sc.Text()
		i := strings.Index(l, " - ")
		if i < 0 {
			continue
		}
		left, right := strings.Fields(l[:i]), strings.Fields(l[i+3:])
		if len(left) < 5 || len(right) < 2 {
			continue
		}
		mp := unescape(left[4])
		if !under(path, mp) || len(mp) <= best {
			continue
		}
		best, fsType, source = len(mp), right[0], unescape(right[1])
	}
	return fsType, source
}

func under(path, dir string) bool {
	return dir == "/" || path == dir || strings.HasPrefix(path, dir+"/")
}

// mountinfo writes a space as \040
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] >= '0' && s[i+1] <= '3' {
			b.WriteByte((s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0'))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// disks follows a block device down to the disks it is made of: flash
// when none of them spins, encrypted when one layer is LUKS (dm-crypt).
func disks(sys, name string) (flash, encrypted Tri) {
	spins, found, crypt := false, false, false
	var walk func(name string, depth int)
	walk = func(name string, depth int) {
		if depth > 8 {
			return
		}
		dir, err := filepath.EvalSymlinks(filepath.Join(sys, name))
		if err != nil {
			return
		}
		if uuid, err := os.ReadFile(filepath.Join(dir, "dm", "uuid")); err == nil && strings.HasPrefix(string(uuid), "CRYPT-") {
			crypt = true
		}
		slaves, _ := os.ReadDir(filepath.Join(dir, "slaves"))
		if len(slaves) > 0 {
			for _, s := range slaves {
				walk(s.Name(), depth+1)
			}
			return
		}
		// a partition has its queue in the disk's folder above it
		for _, d := range []string{dir, filepath.Dir(dir)} {
			if r, err := os.ReadFile(filepath.Join(d, "queue", "rotational")); err == nil {
				found = true
				if strings.TrimSpace(string(r)) == "1" {
					spins = true
				}
				break
			}
		}
	}
	walk(name, 0)
	flash, encrypted = Unknown, No
	if found {
		flash = Yes
		if spins {
			flash = No
		}
	}
	if crypt {
		encrypted = Yes
	}
	return flash, encrypted
}
