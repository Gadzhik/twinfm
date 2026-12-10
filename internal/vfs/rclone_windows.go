package vfs

import (
	"os/exec"
	"syscall"
)

// rcloneProcAttr keeps rclone from opening a console window.
func rcloneProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
