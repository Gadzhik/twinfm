//go:build !windows

package platform

import (
	"os/exec"
	"syscall"
)

func hideWindow(*exec.Cmd) {}

// Drives returns mount roots for the drive menu.
func Drives() []string { return []string{"/"} }

// FreeSpace returns free and total bytes on the volume containing path.
func FreeSpace(path string) (free, total uint64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, false
	}
	return st.Bavail * uint64(st.Bsize), st.Blocks * uint64(st.Bsize), true
}
