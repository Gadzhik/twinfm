package semindex

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// networkFS are the file systems of mounted network folders: reading
// them is slow and may wake a server.
var networkFS = map[string]bool{
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true,
	"fuse.sshfs": true, "sshfs": true, "fuse.rclone": true, "9p": true,
	"fuse.gvfsd-fuse": true, "davfs": true, "fuse.davfs2": true, "afs": true,
}

// mountInfo is where the mounts are listed (a test points it elsewhere).
var mountInfo = "/proc/self/mountinfo"

// networkMounts lists the mount points of network folders; nothing where
// there is no /proc.
func networkMounts() map[string]bool {
	f, err := os.Open(mountInfo)
	if err != nil {
		return nil
	}
	defer f.Close()
	return parseMountInfo(f)
}

// parseMountInfo reads the lines of /proc/self/mountinfo: field 5 is the
// mount point, the file system follows the " - " separator.
func parseMountInfo(r io.Reader) map[string]bool {
	out := map[string]bool{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		l := sc.Text()
		i := strings.Index(l, " - ")
		if i < 0 {
			continue
		}
		f, rest := strings.Fields(l[:i]), strings.Fields(l[i+3:])
		if len(f) < 5 || len(rest) < 1 || !networkFS[rest[0]] {
			continue
		}
		out[unescapeMount(f[4])] = true
	}
	return out
}

// unescapeMount turns the octal escapes of mountinfo (\040 for a space)
// back into characters.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && isOct(s[i+1]) && isOct(s[i+2]) && isOct(s[i+3]) {
			b.WriteByte((s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0'))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOct(c byte) bool { return c >= '0' && c <= '7' }

// trashDirs are the desktop's trash folders of this user.
func trashDirs() map[string]bool {
	out := map[string]bool{}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		if h, err := os.UserHomeDir(); err == nil {
			data = filepath.Join(h, ".local", "share")
		}
	}
	if data != "" {
		out[filepath.Join(data, "Trash")] = true
	}
	return out
}
