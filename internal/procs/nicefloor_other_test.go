//go:build !linux && !windows

package procs

// niceFloor: without root a process's nice value can only go up.
func niceFloor() int { return 20 }
