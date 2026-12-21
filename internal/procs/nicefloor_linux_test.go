package procs

import "golang.org/x/sys/unix"

// niceFloor is the lowest nice value this user may set without root:
// 20 − RLIMIT_NICE (a limit of 30, as some desktops set, allows −10).
func niceFloor() int {
	var r unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NICE, &r); err != nil || r.Cur > 40 {
		return 0
	}
	return 20 - int(r.Cur)
}
