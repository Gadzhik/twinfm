//go:build !windows

package vfs

import "os"

// replaceFile renames src over dst (atomic on POSIX, even if dst is open).
func replaceFile(src, dst string) error { return os.Rename(src, dst) }
