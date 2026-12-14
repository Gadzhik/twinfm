//go:build windows

package platform

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

// TestRegisterAppID: a notification's header shows this name, not the
// bare id ("io.twinfm.app"); a key of its own for the test, removed after.
func TestRegisterAppID(t *testing.T) {
	id := "io.twinfm.test-appid"
	defer registry.DeleteKey(registry.CURRENT_USER, appIDKey+id)
	for range 2 { // the second time nothing is to change
		if err := RegisterAppID(id, "TwinFM test", `C:\nowhere\icon.png`); err != nil {
			t.Fatal(err)
		}
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, appIDKey+id, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	for name, want := range map[string]string{"DisplayName": "TwinFM test", "IconUri": `C:\nowhere\icon.png`} {
		if got, _, err := k.GetStringValue(name); err != nil || got != want {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}
