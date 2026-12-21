//go:build !windows

package netcap

import "os/exec"

func hideWindow(*exec.Cmd) {}
