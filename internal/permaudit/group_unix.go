//go:build !windows

package permaudit

import (
	"io/fs"
	"os/user"
	"strconv"
	"syscall"
)

// groupShared tells whether a file's group has members other than its
// owner: a group-writable file in a private group (the usual one named
// after the user) is not open to others.
func groupShared(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}
	g, err := user.LookupGroupId(strconv.Itoa(int(st.Gid)))
	if err != nil {
		return true
	}
	owner, err := user.LookupId(strconv.Itoa(int(st.Uid)))
	if err != nil {
		return true
	}
	// a private group: named as the owner and the owner's own
	return !(g.Name == owner.Username && owner.Gid == g.Gid)
}
