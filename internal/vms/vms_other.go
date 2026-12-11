//go:build !windows

package vms

import (
	"context"
	"errors"
	"os/exec"
)

const windows = false

func hide(*exec.Cmd)                         {}
func hyperVPresent() bool                    { return false }
func elevated(context.Context, string) error { return errors.New("not on this system") }

// ListHyperVElevated is for Windows only.
func ListHyperVElevated(context.Context) ([]VM, error) { return nil, errors.New("not on this system") }
