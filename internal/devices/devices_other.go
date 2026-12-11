//go:build !windows

package devices

import (
	"context"
	"errors"
)

const native = false

var errNative = errors.New("not on this system")

func listNative(context.Context) ([]Device, error)        { return nil, errNative }
func ejectNative(context.Context, []Device, string) error { return errNative }
func mountNative(context.Context, string) (string, error) { return "", errNative }
func unmountNative(context.Context, string) error         { return errNative }
