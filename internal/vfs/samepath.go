package vfs

import (
	"runtime"
	"strings"
)

// foldsCase tells whether f's names are the same in any case: the local
// disk on Windows and macOS (as they are usually formatted).
func foldsCase(f FS) bool {
	_, local := f.(*Local)
	return local && (runtime.GOOS == "windows" || runtime.GOOS == "darwin")
}

// FoldsCase tells whether f's names are the same in any case.
func FoldsCase(f FS) bool { return foldsCase(f) }

// SamePath tells whether a and b name the same place in f: on Windows and
// macOS C:/Data/a.txt and c:/data/A.TXT are one file.
func SamePath(f FS, a, b string) bool {
	a, b = strings.TrimSuffix(a, "/"), strings.TrimSuffix(b, "/")
	if foldsCase(f) {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// Below tells whether p is inside dir (not dir itself), in f's way of
// comparing names.
func Below(f FS, p, dir string) bool {
	dir = strings.TrimSuffix(dir, "/") + "/"
	if len(p) <= len(dir) {
		return false
	}
	return SamePath(f, p[:len(dir)], dir)
}
