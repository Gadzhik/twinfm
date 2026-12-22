//go:build !linux && !windows

package wipe

import "golang.org/x/sys/unix"

func fsName(path string) string {
	var st unix.Statfs_t
	if unix.Statfs(path, &st) != nil {
		return ""
	}
	return unix.ByteSliceToString(st.Fstypename[:])
}
