//go:build !windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
