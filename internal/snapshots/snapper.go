package snapshots

import (
	"bufio"
	"encoding/xml"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// mountinfo is the list of mounts (tests set their own).
var mountinfo = "/proc/self/mountinfo"

type mount struct{ point, fstype string }

// mountOf is the mount p is on: its folder and its file system.
func mountOf(p string) (mount, error) {
	f, err := os.Open(mountinfo)
	if err != nil {
		return mount{}, err
	}
	defer f.Close()
	var best mount
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		// id parent major:minor root point options ... - fstype source super
		fields := strings.Fields(sc.Text())
		if len(fields) < 10 {
			continue
		}
		point := unescape(fields[4])
		sep := -1
		for i, x := range fields {
			if x == "-" {
				sep = i
				break
			}
		}
		if sep < 0 || sep+1 >= len(fields) {
			continue
		}
		if (p == point || point == "/" || strings.HasPrefix(p, point+"/")) && len(point) >= len(best.point) {
			best = mount{point: point, fstype: fields[sep+1]}
		}
	}
	if best.point == "" {
		return best, errors.New("no mount found")
	}
	return best, nil
}

// unescape undoes the octal escapes of mountinfo (\040 for a space).
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			v := 0
			ok := true
			for _, c := range s[i+1 : i+4] {
				if c < '0' || c > '7' {
					ok = false
				}
				v = v*8 + int(c-'0')
			}
			if ok {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

type snapperInfo struct {
	Num  string `xml:"num"`
	Date string `xml:"date"`
	Desc string `xml:"description"`
	Type string `xml:"type"`
}

// snapper reads the snapshots snapper keeps in <volume>/.snapshots.
func snapper(vol string) ([]Snap, error) {
	dir := filepath.Join(vol, ".snapshots")
	es, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, &Problem{Err: ErrNone, Where: vol, Hint: hintSnapperConfig}
	case errors.Is(err, fs.ErrPermission):
		return nil, &Problem{Err: ErrNoAccess, Where: dir, Hint: hintSnapperUsers}
	case err != nil:
		return nil, err
	}
	var out []Snap
	for _, e := range es {
		if !e.IsDir() {
			continue
		}
		base := filepath.Join(dir, e.Name(), "snapshot")
		if fi, err := os.Stat(base); err != nil || !fi.IsDir() {
			continue
		}
		s := Snap{ID: e.Name(), Kind: "snapper", vol: vol, base: base}
		if b, err := os.ReadFile(filepath.Join(dir, e.Name(), "info.xml")); err == nil {
			var in snapperInfo
			if xml.Unmarshal(b, &in) == nil {
				if t, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(in.Date), time.UTC); err == nil {
					s.Time = t.Local() // snapper writes UTC
				}
				s.Note = strings.TrimSpace(in.Desc)
			}
		}
		if s.Time.IsZero() {
			if fi, err := os.Stat(base); err == nil {
				s.Time = fi.ModTime()
			}
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, &Problem{Err: ErrNone, Where: dir, Hint: hintSnapperEmpty}
	}
	return out, nil
}

// The hints (fixed sentences, translated by the UI).
const (
	hintSnapperConfig = "snapper keeps no snapshots of this subvolume. As root: snapper -c home create-config /home, then in /etc/snapper/configs/home set ALLOW_USERS=\"your name\", SYNC_ACL=\"yes\" and TIMELINE_CREATE=\"yes\"."
	hintSnapperUsers  = "Only root may read the snapshots. As root, in the snapper config of this disk (/etc/snapper/configs/…): ALLOW_USERS=\"your name\" and SYNC_ACL=\"yes\"; then your own files in them can be read."
	hintSnapperEmpty  = "snapper has made no snapshot of this subvolume yet."
	hintNoBtrfs       = "Snapshots are read on btrfs disks (with snapper) here; this disk is not btrfs. TwinFM's own versions (Ctrl+Alt+V) work on any disk."
	hintShadowAdmin   = "Windows lists its shadow copies only to administrators: run TwinFM as administrator to see them. Explorer shows them too: the file's Properties → Previous Versions."
	hintShadowNone    = "Windows keeps no shadow copies of this disk. They come with System Protection (restore points), which can be turned on for a disk in the System Properties."
	hintTimeMachine   = "No Time Machine backup can be read. The backup disk must be connected; TwinFM needs Full Disk Access (System Settings → Privacy & Security). Local snapshots are mounted only by the system, so they are not shown."
)

// Hints lists the hints, for the translations.
var Hints = []string{hintSnapperConfig, hintSnapperUsers, hintSnapperEmpty, hintNoBtrfs, hintShadowAdmin, hintShadowNone, hintTimeMachine}
