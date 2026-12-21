package verify

import "golang.org/x/sys/unix"

// Origin is where a file was downloaded from, as the program that saved
// it recorded (curl --xattr, wget --xattr, some browsers): the
// user.xdg.origin.url and user.xdg.referrer.url attributes.
func Origin(p string) (url, referrer string) {
	return xattr(p, "user.xdg.origin.url"), xattr(p, "user.xdg.referrer.url")
}

func xattr(p, name string) string {
	buf := make([]byte, 4096)
	n, err := unix.Getxattr(p, name, buf)
	if err != nil || n <= 0 {
		return ""
	}
	return string(buf[:n])
}
