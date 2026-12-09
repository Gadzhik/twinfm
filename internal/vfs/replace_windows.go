//go:build windows

package vfs

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// replaceFile renames src over dst. On Windows a file cannot be replaced
// while another process has it open without FILE_SHARE_DELETE, and virus
// scanners and Explorer previews open freshly written files for a moment,
// so busy errors are retried for a short while.
func replaceFile(src, dst string) error {
	const (
		errAccessDenied     = syscall.Errno(5)
		errSharingViolation = syscall.Errno(32)
		errLockViolation    = syscall.Errno(33)
	)
	var err error
	for delay := 10 * time.Millisecond; ; delay *= 2 {
		err = os.Rename(src, dst)
		busy := errors.Is(err, errAccessDenied) || errors.Is(err, errSharingViolation) || errors.Is(err, errLockViolation)
		if !busy || delay > 1280*time.Millisecond {
			return err
		}
		time.Sleep(delay)
	}
}
