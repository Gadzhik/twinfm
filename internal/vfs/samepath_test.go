package vfs

import (
	"runtime"
	"testing"
)

func TestSamePath(t *testing.T) {
	l := NewLocal()
	fold := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	if SamePath(l, "C:/Data/a.txt", "c:/data/A.TXT") != fold || !SamePath(l, "/x/y/", "/x/y") {
		t.Error("SamePath")
	}
	if Below(l, "C:/DATA/sub", "c:/data") != fold || !Below(l, "/x/y/z", "/x/y") || Below(l, "/x/y2", "/x/y") || Below(l, "/x/y", "/x/y") {
		t.Error("Below")
	}
}
