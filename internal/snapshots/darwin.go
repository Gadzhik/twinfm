//go:build darwin

package snapshots

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Time Machine's backups (on a connected backup disk): each holds the
// volumes it kept ("Macintosh HD - Data"…), with the paths under them as
// on the disk.
func forOS(p string) ([]Snap, error) {
	b, err := exec.Command("tmutil", "listbackups").Output()
	if err != nil {
		return nil, &Problem{Err: ErrNoAccess, Where: "/", Hint: hintTimeMachine}
	}
	var snaps []Snap
	for _, line := range strings.Split(string(b), "\n") {
		dir := strings.TrimSpace(line)
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		name := strings.TrimSuffix(filepath.Base(dir), ".backup")
		t, err := time.ParseInLocation("2006-01-02-150405", name, time.Local)
		if err != nil {
			continue
		}
		es, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		s := Snap{ID: name, Time: t, Kind: "timemachine", vol: "/"}
		for _, e := range es {
			if e.IsDir() {
				s.alts = append(s.alts, filepath.Join(dir, e.Name()))
			}
		}
		if len(s.alts) > 0 {
			snaps = append(snaps, s)
		}
	}
	if len(snaps) == 0 {
		return nil, &Problem{Err: ErrNone, Where: "/", Hint: hintTimeMachine}
	}
	return snaps, nil
}
