package vfs

import (
	"os/exec"
	"syscall"
)

// rcloneProcAttr ends rclone together with TwinFM, even after a crash.
func rcloneProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
}
