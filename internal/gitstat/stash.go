package gitstat

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// StashEntry is one stash.
type StashEntry struct {
	Ref     string // stash@{0}
	Subject string // "On main: message" or "WIP on main: abc subject"
	Date    time.Time
}

// Stashes lists the stashes, newest first.
func Stashes(ctx context.Context, root string) ([]StashEntry, error) {
	out, err := run(ctx, root, "stash", "list", "--format=%gd%x1f%gs%x1f%ct")
	if err != nil {
		return nil, err
	}
	var list []StashEntry
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(l, "\x1f")
		if len(f) != 3 {
			continue
		}
		ts, _ := strconv.ParseInt(f[2], 10, 64)
		list = append(list, StashEntry{Ref: f[0], Subject: f[1], Date: time.Unix(ts, 0)})
	}
	return list, nil
}

// ErrNothingToStash is returned when the working tree has no changes.
var ErrNothingToStash = errors.New("there are no changes to stash")

// StashPush puts the changes aside (with the untracked files when asked)
// and leaves the working tree as at the last commit.
func StashPush(ctx context.Context, root, msg string, untracked bool) error {
	args := []string{"stash", "push"}
	if untracked {
		args = append(args, "--include-untracked")
	}
	if msg = strings.TrimSpace(msg); msg != "" {
		args = append(args, "-m", msg)
	}
	out, err := run(ctx, root, args...)
	if err == nil && strings.Contains(string(out), "No local changes to save") {
		return ErrNothingToStash
	}
	return err
}

// StashDo runs apply, pop or drop on a stash.
func StashDo(ctx context.Context, root, verb, ref string) error {
	switch verb {
	case "apply", "pop", "drop":
	default:
		return errors.New("unknown stash action " + verb)
	}
	_, err := run(ctx, root, "stash", verb, "-q", ref)
	return err
}

// StashPatch is what a stash holds, untracked files included.
func StashPatch(ctx context.Context, root, ref string) (string, error) {
	out, err := run(ctx, root, "stash", "show", "-p", "--include-untracked", ref)
	if err != nil { // git older than 2.32: without the untracked files
		out, err = run(ctx, root, "stash", "show", "-p", ref)
	}
	return string(out), err
}
