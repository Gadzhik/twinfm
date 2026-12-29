//go:build !windows

package musictags

import "os/exec"

func hide(*exec.Cmd) {}
