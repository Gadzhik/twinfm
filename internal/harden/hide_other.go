//go:build !windows

package harden

import "os/exec"

func hideWindow(*exec.Cmd) {}
