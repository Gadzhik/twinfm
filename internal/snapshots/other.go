//go:build !linux && !windows && !darwin

package snapshots

func forOS(p string) ([]Snap, error) {
	return nil, &Problem{Err: ErrNoSupport, Where: p, Hint: hintNoBtrfs}
}
