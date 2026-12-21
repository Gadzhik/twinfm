package logins

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func rec(typ int16, line, user, host string, t time.Time) []byte {
	r := make([]byte, utmpSize)
	binary.LittleEndian.PutUint16(r[0:], uint16(typ))
	binary.LittleEndian.PutUint32(r[4:], 4242)
	copy(r[8:40], line)
	copy(r[40:44], strings.TrimPrefix(line, "pts/"))
	copy(r[44:76], user)
	copy(r[76:332], host)
	binary.LittleEndian.PutUint32(r[340:], uint32(t.Unix()))
	return r
}

// A wtmp written here is read back, and the system's last reads it the
// same way.
func TestWtmp(t *testing.T) {
	base := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	var data []byte
	data = append(data, rec(utBootTime, "~", "reboot", "6.1.0-test", base)...)
	data = append(data, rec(utUserProcess, "tty1", "alice", "", base.Add(time.Minute))...)
	data = append(data, rec(utUserProcess, "pts/3", "bob", "203.0.113.5", base.Add(time.Hour))...)
	data = append(data, rec(utDeadProcess, "pts/3", "", "", base.Add(2*time.Hour))...)
	p := filepath.Join(t.TempDir(), "wtmp")
	os.WriteFile(p, data, 0o644)
	es, err := ReadWtmp(p, time.Time{})
	if err != nil || len(es) != 3 {
		t.Fatalf("%+v %v", es, err)
	}
	if es[0].Kind != Boot || es[0].Detail != "6.1.0-test" {
		t.Errorf("%+v", es[0])
	}
	bob := es[2]
	if bob.User != "bob" || bob.Service != "pts/3" || bob.From != "203.0.113.5" || !bob.Time.Equal(base.Add(time.Hour)) || !bob.End.Equal(base.Add(2*time.Hour)) || !bob.Remote() {
		t.Errorf("%+v", bob)
	}
	if !es[1].End.IsZero() || es[1].Remote() {
		t.Errorf("%+v", es[1])
	}
	if es, _ := ReadWtmp(p, base.Add(30*time.Minute)); len(es) != 1 {
		t.Errorf("since: %+v", es)
	}
	last, err := exec.LookPath("last")
	if err != nil {
		return
	}
	c := exec.Command(last, "-f", p, "-w", "--time-format", "iso")
	c.Env = append(os.Environ(), "TZ=UTC")
	out, err := c.Output()
	if err != nil {
		t.Skipf("last: %v", err)
	}
	s := string(out)
	for _, want := range []string{"bob", "pts/3", "203.0.113.5", "2026-12-20T10:00:00", "alice", "tty1", "reboot", "6.1.0-test"} {
		if !strings.Contains(s, want) {
			t.Errorf("last shows no %q:\n%s", want, s)
		}
	}
}
