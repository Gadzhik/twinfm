//go:build !windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func device(p string) (uint64, bool) {
	var st syscall.Stat_t
	if err := syscall.Lstat(p, &st); err != nil {
		return 0, false
	}
	return uint64(st.Dev), true
}

// otherDevice tells whether abs is on another device than the home trash's
// folder data, and if so the top folder of abs's device.
func otherDevice(abs, data string) (string, bool) {
	home := data
	for { // data may not exist yet: its nearest existing parent
		if _, err := os.Stat(home); err == nil || home == filepath.Dir(home) {
			break
		}
		home = filepath.Dir(home)
	}
	dh, ok1 := device(home)
	da, ok2 := device(abs)
	if !ok1 || !ok2 || dh == da {
		return "", false
	}
	top := abs
	for {
		up := filepath.Dir(top)
		if up == top {
			break
		}
		if d, ok := device(up); !ok || d != da {
			break
		}
		top = up
	}
	return top, true
}

// topTrash is the trash of a drive's top folder: $top/.Trash/$uid when an
// administrator made $top/.Trash (a real folder with the sticky bit), else
// $top/.Trash-$uid, made for this user only.
func topTrash(top string) (string, error) {
	uid := os.Getuid()
	shared := filepath.Join(top, ".Trash")
	if fi, err := os.Lstat(shared); err == nil && fi.IsDir() && fi.Mode()&os.ModeSticky != 0 {
		t := filepath.Join(shared, fmt.Sprint(uid))
		if err := os.MkdirAll(t, 0o700); err == nil {
			return t, nil
		}
	}
	t := filepath.Join(top, fmt.Sprintf(".Trash-%d", uid))
	fi, err := os.Lstat(t)
	if os.IsNotExist(err) {
		if err := os.Mkdir(t, 0o700); err != nil {
			return "", err
		}
		return t, nil
	}
	if err != nil {
		return "", err
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return "", errors.New(t + " is not a folder")
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != uid {
		return "", errors.New(t + " belongs to another user")
	}
	return t, nil
}

// mountInfo lists the mounts (a test points it elsewhere).
var mountInfo = "/proc/self/mountinfo"

// systemFS and systemPaths are the drives the desktop keeps no trash on
// (GLib: "Trashing on system internal mounts is not supported"): memory
// and kernel file systems, and the system's own folders.
var systemFS = map[string]bool{
	"tmpfs": true, "ramfs": true, "devtmpfs": true, "proc": true, "sysfs": true,
	"overlay": true, "cgroup": true, "cgroup2": true, "devpts": true, "debugfs": true,
	"securityfs": true, "pstore": true, "efivarfs": true, "hugetlbfs": true,
	"mqueue": true, "configfs": true, "fusectl": true, "bpf": true, "autofs": true,
	"rootfs": true, "tracefs": true, "binfmt_misc": true,
}

var systemPaths = map[string]bool{
	"/": true, "/boot": true, "/boot/efi": true, "/efi": true, "/dev": true,
	"/etc": true, "/opt": true, "/proc": true, "/root": true, "/run": true,
	"/srv": true, "/sys": true, "/tmp": true, "/usr": true, "/usr/local": true,
	"/var": true, "/var/tmp": true, "/var/log": true, "/var/cache": true, "/var/lib": true,
}

// systemMount tells whether the drive whose top folder is top is one the
// desktop keeps no trash on.
func systemMount(top string) bool {
	if systemPaths[top] {
		return true
	}
	for _, p := range []string{"/proc/", "/sys/", "/dev/"} {
		if strings.HasPrefix(top, p) {
			return true
		}
	}
	return systemFS[fsTypeAt(top)]
}

// fsTypeAt is the file system of the mount that holds p ("" when unknown).
func fsTypeAt(p string) string {
	b, err := os.ReadFile(mountInfo)
	if err != nil {
		return ""
	}
	best, typ := "", ""
	for _, l := range strings.Split(string(b), "\n") {
		i := strings.Index(l, " - ")
		if i < 0 {
			continue
		}
		f, rest := strings.Fields(l[:i]), strings.Fields(l[i+3:])
		if len(f) < 5 || len(rest) < 1 {
			continue
		}
		mp := unescapeMount(f[4])
		if (mp == "/" || p == mp || strings.HasPrefix(p, mp+"/")) && len(mp) >= len(best) {
			best, typ = mp, rest[0]
		}
	}
	return typ
}

// unescapeMount turns mountinfo's octal escapes (\040 for a space) back
// into characters.
func unescapeMount(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && isOct(s[i+1]) && isOct(s[i+2]) && isOct(s[i+3]) {
			b.WriteByte((s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0'))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOct(c byte) bool { return c >= '0' && c <= '7' }

func driveType(root string) uint32 { return 0 }

func recycleBinOff(root string) bool { return false }
