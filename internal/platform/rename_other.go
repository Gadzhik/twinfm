//go:build !linux && !windows

package platform

func renameNoReplace(from, to string) error { return renameChecked(from, to) }
