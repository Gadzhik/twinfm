//go:build !windows

package wipe

import (
	"os"
	"syscall"
)

func links(_ string, fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}
