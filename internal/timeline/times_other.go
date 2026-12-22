//go:build !linux && !windows

package timeline

import (
	"syscall"
	"time"
)

func stat(p string) (*File, error) {
	fi, err := lstat(p)
	if err != nil {
		return nil, err
	}
	f := &File{Path: p, Size: fi.Size(), Mode: fi.Mode(), Times: Stamps{M: fi.ModTime()}}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		f.Times.Inode, f.Times.UID, f.Times.GID = uint64(st.Ino), int64(st.Uid), int64(st.Gid)
		f.Times.A = time.Unix(st.Atimespec.Unix())
		f.Times.C = time.Unix(st.Ctimespec.Unix())
		f.Times.B = time.Unix(st.Birthtimespec.Unix())
	}
	return f, nil
}
