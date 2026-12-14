//go:build windows

package platform

import "golang.org/x/sys/windows/registry"

// appIDKey is where Windows looks up an unpackaged program's name and
// icon for its notifications, by the AppUserModelID it sends them with.
const appIDKey = `Software\Classes\AppUserModelId\`

func registerAppID(id, name, icon string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, appIDKey+id, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	for _, v := range [][2]string{{"DisplayName", name}, {"IconUri", icon}} {
		if v[1] == "" {
			continue
		}
		if old, _, err := k.GetStringValue(v[0]); err == nil && old == v[1] {
			continue
		}
		if err := k.SetStringValue(v[0], v[1]); err != nil {
			return err
		}
	}
	return nil
}
