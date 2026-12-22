//go:build !windows

package memdump

func dumpWindows(int, string) (string, error) { return "", ErrUnsupported }
