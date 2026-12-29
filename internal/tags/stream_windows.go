package tags

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// On Windows the tags are an NTFS stream, path:user.xdg.tags. Writing a
// stream changes the file's time, so it is put back.

func stream(path string) string { return path + ":" + Attr }

func unsupported(err error) error {
	var en syscall.Errno
	// ERROR_INVALID_NAME (123), ERROR_NOT_SUPPORTED (50): FAT, exFAT, shares
	if errors.As(err, &en) && (en == 123 || en == 50) {
		return ErrUnsupported
	}
	return err
}

func get(path string) (string, error) {
	b, err := os.ReadFile(stream(path))
	if errors.Is(err, fs.ErrNotExist) {
		if _, serr := os.Stat(path); serr != nil {
			return "", serr // the file itself is missing
		}
		return "", nil
	}
	if err != nil {
		return "", unsupported(err)
	}
	return string(b), nil
}

func keepTime(path string, f func() error) error {
	fi, serr := os.Stat(path)
	err := f()
	if serr == nil {
		_ = os.Chtimes(path, fi.ModTime(), fi.ModTime())
	}
	return err
}

func set(path, v string) error {
	return keepTime(path, func() error { return unsupported(os.WriteFile(stream(path), []byte(v), 0o644)) })
}

func remove(path string) error {
	return keepTime(path, func() error {
		err := os.Remove(stream(path))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return unsupported(err)
	})
}
