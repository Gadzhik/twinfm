package procs

import (
	"context"
	"errors"
)

var errNoSignals = errors.New("signals and priorities are for Linux and other Unix systems")

func Signal(context.Context, int32, string, bool) error { return errNoSignals }
func Nice(int32) (int, error)                           { return 0, errNoSignals }
func Renice(context.Context, int32, int, bool) error    { return errNoSignals }
