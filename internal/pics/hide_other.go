//go:build !windows

package pics

import "os/exec"

func hideWindow(*exec.Cmd) {}
