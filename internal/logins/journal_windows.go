package logins

import (
	"context"
	"errors"
	"time"
)

// ErrWindows: the Security event log needs an administrator.
var ErrWindows = errors.New("on Windows sign-ins are in the Security event log, which only an administrator can read: open Event Viewer → Windows Logs → Security (events 4624 and 4625)")

// ReadJournal is not available on Windows.
func ReadJournal(context.Context, time.Time) ([]Event, error) { return nil, ErrWindows }
