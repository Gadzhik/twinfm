//go:build !windows

package logins

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strconv"
	"time"
)

// Idents are the journal's programs read.
var Idents = []string{"sshd", "sshd-session", "sudo", "su", "pkexec", "polkit-agent-helper-1", "login", "gdm-password", "sddm-helper", "lightdm", "greetd"}

// ReadJournal reads the events of the last days from journalctl. A user
// not in the systemd-journal, adm or wheel group sees only their own.
func ReadJournal(ctx context.Context, since time.Time) ([]Event, error) {
	bin, err := exec.LookPath("journalctl")
	if err != nil {
		return nil, errors.New("journalctl is not here: no systemd journal")
	}
	args := []string{"--no-pager", "-q", "-o", "json", "-S", since.Format("2006-01-02 15:04:05")}
	for i, id := range Idents {
		if i > 0 {
			args = append(args, "+")
		}
		args = append(args, "SYSLOG_IDENTIFIER="+id)
	}
	c := exec.CommandContext(ctx, bin, args...)
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	var es []Event
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var rec map[string]any
		if json.Unmarshal(sc.Bytes(), &rec) != nil {
			continue
		}
		msg := field(rec["MESSAGE"])
		ident := field(rec["SYSLOG_IDENTIFIER"])
		us, _ := strconv.ParseInt(field(rec["__REALTIME_TIMESTAMP"]), 10, 64)
		if ident == "sshd-session" {
			ident = "sshd"
		}
		if e, ok := Parse(time.UnixMicro(us), ident, msg); ok {
			es = append(es, e)
		}
	}
	if err := c.Wait(); err != nil && len(es) == 0 {
		return nil, err
	}
	return es, nil
}

// field: a journal field, a string, or bytes when it is not UTF-8.
func field(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case []any:
		b := make([]byte, 0, len(v))
		for _, x := range v {
			if f, ok := x.(float64); ok {
				b = append(b, byte(f))
			}
		}
		return string(b)
	}
	return ""
}
