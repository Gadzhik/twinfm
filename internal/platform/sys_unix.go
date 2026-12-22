//go:build !windows

package platform

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func hideWindow(*exec.Cmd) {}

func registerAppID(string, string, string) error { return nil }

func setHidden(string, bool) error { return errors.ErrUnsupported }

func trash(path string) (Trashed, error) { return trashFreedesktopItem(path) }

func decodeOutput(b []byte) string { return string(b) }

// shellCommand runs cmdline with $SHELL (or /bin/sh) -c.
func shellCommand(cmdline string) *exec.Cmd {
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/sh"
	}
	return exec.Command(sh, "-c", cmdline)
}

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

// shellGroup puts the command in its own process group, and makes the
// context's end stop the whole group (a make and the compilers it runs).
func shellGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
}
