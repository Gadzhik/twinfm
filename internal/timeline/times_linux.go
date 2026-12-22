//go:build linux

package timeline

import (
	"time"

	"golang.org/x/sys/unix"
)

func ts(t unix.StatxTimestamp) time.Time { return time.Unix(t.Sec, int64(t.Nsec)) }

func stat(p string) (*File, error) {
	var sx unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, p, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BASIC_STATS|unix.STATX_BTIME, &sx); err != nil {
		return nil, err
	}
	fi, err := lstat(p)
	if err != nil {
		return nil, err
	}
	f := &File{Path: p, Size: int64(sx.Size), Mode: fi.Mode()}
	f.Times = Stamps{M: ts(sx.Mtime), A: ts(sx.Atime), C: ts(sx.Ctime), Inode: sx.Ino, UID: int64(sx.Uid), GID: int64(sx.Gid)}
	if sx.Mask&unix.STATX_BTIME != 0 {
		f.Times.B = ts(sx.Btime)
	}
	return f, nil
}
