// Package logins reads who signed in, who failed to, and who used sudo,
// pkexec or su: from the system journal and the login records (wtmp).
package logins

import (
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Kind of an event.
type Kind string

const (
	Login    Kind = "login"    // a session opened (a console, a desktop, ssh)
	Failed   Kind = "failed"   // a wrong password or an unknown user
	Sudo     Kind = "sudo"     // a command run as another user
	Refused  Kind = "refused"  // sudo asked for a password where none could be given (sudo -n)
	Elevated Kind = "elevated" // pkexec or su
	Boot     Kind = "boot"
)

// Event is one thing that happened.
type Event struct {
	Time    time.Time
	Kind    Kind
	Service string // sshd, sudo, su, polkit-1, a terminal…
	User    string
	As      string // the user it ran as (sudo, pkexec, su)
	From    string // a remote address or host
	Detail  string // the command, the method
	End     time.Time
}

// Remote tells an event that came over the network.
func (e Event) Remote() bool {
	if e.From == "" || strings.HasPrefix(e.From, ":") {
		return false
	}
	if a, err := netip.ParseAddr(e.From); err == nil {
		return !a.IsLoopback()
	}
	return strings.Contains(e.From, ".")
}

var (
	reSudo      = regexp.MustCompile(`^\s*(\S+) : (?:TTY=\S+ ; )?PWD=.*? ; USER=(\S+) ; COMMAND=(.*)$`)
	reSudoNeed  = regexp.MustCompile(`^\s*(\S+) : a password is required ;.*?USER=(\S+) ; COMMAND=(.*)$`)
	reSudoWrong = regexp.MustCompile(`^\s*(\S+) : (\d+) incorrect password attempts?`)
	reAuthFail  = regexp.MustCompile(`^pam_unix\(([^:]+):auth\): authentication failure;.*?\buser=(\S*)`)
	reSession   = regexp.MustCompile(`^pam_unix\(([^:]+):session\): session opened for user ([^(\s]+)(?:\(uid=\d+\))?(?: by ([^(\s]*))?`)
	rePkexec    = regexp.MustCompile(`^(\S+): Executing command \[USER=([^\]]+)\].*?\[COMMAND=(.*)\]$`)
	reAccepted  = regexp.MustCompile(`^Accepted (\S+) for (\S+) from (\S+) port \d+`)
	reSSHFail   = regexp.MustCompile(`^Failed (\S+) for (?:invalid user )?(\S+) from (\S+) port \d+`)
	reSSHInv    = regexp.MustCompile(`^Invalid user (\S*) from (\S+)(?: port \d+)?`)
)

// sessions of these are logins worth listing (sudo and polkit sessions
// repeat their own lines; systemd-user ones open with every login)
var loginServices = map[string]bool{"su": true, "su-l": true, "login": true, "sshd": true, "gdm-password": true,
	"gdm-autologin": true, "sddm": true, "sddm-autologin": true, "lightdm": true, "greetd": true, "lxdm": true, "xrdp-sesman": true, "cockpit": true}

// Parse reads one journal line of an identifier (sshd, sudo, su, pkexec…).
func Parse(t time.Time, ident, msg string) (Event, bool) {
	e := Event{Time: t, Service: ident}
	switch {
	case strings.Contains(msg, "(command continued)"):
		return e, false
	case ident == "sudo" && reSudoNeed.MatchString(msg):
		m := reSudoNeed.FindStringSubmatch(msg)
		e.Kind, e.User, e.As, e.Detail = Refused, m[1], m[2], m[3]
	case ident == "sudo" && reSudo.MatchString(msg):
		m := reSudo.FindStringSubmatch(msg)
		e.Kind, e.User, e.As, e.Detail = Sudo, m[1], m[2], m[3]
	case ident == "sudo" && reSudoWrong.MatchString(msg):
		m := reSudoWrong.FindStringSubmatch(msg)
		e.Kind, e.User, e.Detail = Failed, m[1], m[2]+" wrong passwords"
	case reAuthFail.MatchString(msg):
		m := reAuthFail.FindStringSubmatch(msg)
		e.Kind, e.Service, e.User = Failed, m[1], m[2]
		if i := strings.Index(msg, "rhost="); i >= 0 {
			if f := strings.Fields(msg[i+len("rhost="):]); len(f) > 0 && !strings.Contains(f[0], "=") {
				e.From = f[0]
			}
		}
	case reSession.MatchString(msg):
		m := reSession.FindStringSubmatch(msg)
		if !loginServices[m[1]] {
			return e, false
		}
		e.Service, e.User = m[1], m[2]
		e.Kind = Login
		if strings.HasPrefix(m[1], "su") {
			e.Kind, e.As, e.User = Elevated, m[2], m[3]
		}
	case rePkexec.MatchString(msg):
		m := rePkexec.FindStringSubmatch(msg)
		e.Kind, e.Service, e.User, e.As, e.Detail = Elevated, "pkexec", m[1], m[2], m[3]
	case ident == "sshd" && reAccepted.MatchString(msg):
		m := reAccepted.FindStringSubmatch(msg)
		e.Kind, e.Detail, e.User, e.From = Login, m[1], m[2], m[3]
	case ident == "sshd" && reSSHFail.MatchString(msg):
		m := reSSHFail.FindStringSubmatch(msg)
		e.Kind, e.Detail, e.User, e.From = Failed, m[1], m[2], m[3]
	case ident == "sshd" && reSSHInv.MatchString(msg):
		m := reSSHInv.FindStringSubmatch(msg)
		e.Kind, e.Detail, e.User, e.From = Failed, "unknown user", m[1], m[2]
	default:
		return e, false
	}
	return e, true
}

// Summary counts.
type Summary struct {
	Failed, Remote, Sudo, Elevated, Logins int
	FailedBy                               map[string]int // user or address → failures
}

// Summarize counts the events.
func Summarize(es []Event) Summary {
	s := Summary{FailedBy: map[string]int{}}
	for _, e := range es {
		switch e.Kind {
		case Failed:
			s.Failed++
			k := e.User
			if e.From != "" {
				k = e.From
			}
			s.FailedBy[k]++
		case Sudo:
			s.Sudo++
		case Elevated:
			s.Elevated++
		case Login:
			s.Logins++
		}
		if e.Remote() && e.Kind == Login {
			s.Remote++
		}
	}
	return s
}

// Sort puts the newest first.
func Sort(es []Event) {
	sort.SliceStable(es, func(i, j int) bool { return es[i].Time.After(es[j].Time) })
}
