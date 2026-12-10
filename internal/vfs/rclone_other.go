//go:build !linux && !windows

package vfs

import "os/exec"

func rcloneProcAttr(*exec.Cmd) {}
