//go:build linux || darwin

package tags

import (
	"errors"

	"golang.org/x/sys/unix"
)

func unsupported(err error) error {
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) {
		return ErrUnsupported
	}
	return err
}

func get(path string) (string, error) {
	buf := make([]byte, 256)
	for {
		n, err := unix.Getxattr(path, Attr, buf)
		if errors.Is(err, unix.ERANGE) {
			buf = make([]byte, len(buf)*4)
			continue
		}
		if errors.Is(err, noAttr) {
			return "", nil
		}
		if err != nil {
			return "", unsupported(err)
		}
		return string(buf[:n]), nil
	}
}

func set(path, v string) error {
	return unsupported(unix.Setxattr(path, Attr, []byte(v), 0))
}

func remove(path string) error {
	err := unix.Removexattr(path, Attr)
	if errors.Is(err, noAttr) {
		return nil
	}
	return unsupported(err)
}
