//go:build !windows

package containers

import "os/exec"

func hideWindow(*exec.Cmd) {}
