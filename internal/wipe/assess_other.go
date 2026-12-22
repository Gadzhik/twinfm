//go:build !linux

package wipe

import (
	"path/filepath"
	"strings"
)

// Assess knows less outside Linux: the file system's name where it can
// get it, and whether the drive is an SSD or encrypted stays unknown.
func Assess(path string) Place {
	fsType := strings.ToLower(fsName(path))
	pl := Place{FS: fsName(path), CopyOnW: cowFS[fsType], Network: netFS[fsType] || strings.HasPrefix(filepath.ToSlash(path), "//")}
	return pl
}
