//go:build !linux

package logins

import "time"

// ReadWtmp: Linux only.
func ReadWtmp(string, time.Time) ([]Event, error) { return nil, nil }
