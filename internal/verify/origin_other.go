//go:build !linux && !windows

package verify

// Origin: not recorded in a way read here.
func Origin(string) (url, referrer string) { return "", "" }
