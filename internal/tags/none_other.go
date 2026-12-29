//go:build !linux && !darwin && !windows

package tags

func get(string) (string, error) { return "", nil }
func set(string, string) error   { return ErrUnsupported }
func remove(string) error        { return nil }
