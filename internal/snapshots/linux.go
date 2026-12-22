//go:build linux

package snapshots

func forOS(p string) ([]Snap, error) {
	m, err := mountOf(p)
	if err != nil {
		return nil, err
	}
	if m.fstype != "btrfs" {
		return nil, &Problem{Err: ErrNoSupport, Where: m.point, Hint: hintNoBtrfs}
	}
	return snapper(m.point)
}
