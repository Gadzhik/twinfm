//go:build !linux

package firewall

import "context"

func private(context.Context, string, bool, bool) ([]byte, error) { return nil, ErrUnsupported }
