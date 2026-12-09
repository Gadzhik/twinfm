//go:build !windows

package vfs

import "io/fs"

// fileAttrs: only Windows has file attributes; elsewhere the mode is shown.
func fileAttrs(fs.FileInfo) string { return "" }
