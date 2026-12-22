//go:build !linux

package sandbox

import "context"

// Available says whether programs can be run in a sandbox here.
func Available() bool { return false }

// CanTrace says whether a run can be traced.
func CanTrace() bool { return false }

// Run runs o.Command in a sandbox.
func Run(ctx context.Context, o Options) (*Result, error) { return nil, ErrNoSandbox }
