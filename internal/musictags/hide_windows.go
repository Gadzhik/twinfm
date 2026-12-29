package musictags

import (
	"os/exec"
	"syscall"
)

// hide keeps ffmpeg from opening a console window.
func hide(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
