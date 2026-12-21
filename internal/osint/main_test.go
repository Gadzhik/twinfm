package osint

import (
	"os"
	"testing"
)

// TestMain keeps the tests off the services that the user's lookups ask
// about a person (a closed port: "not checked"), but for the live tests
// that are asked for.
func TestMain(m *testing.M) {
	if os.Getenv("TWINFM_LIVE_ACCOUNTS") == "" {
		AccountsBase = "http://127.0.0.1:9"
	}
	if os.Getenv("TWINFM_LIVE_PROFILES") == "" {
		GravatarBase, OpenPGPBase = "http://127.0.0.1:9", "http://127.0.0.1:9"
	}
	os.Exit(m.Run())
}
