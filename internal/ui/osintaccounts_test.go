package ui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"twinfm/internal/osint"
)

// A user name is looked up on the sites that answer yes or no themselves.
func TestOSINTAccounts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api.github.com/users/real_dev") {
			w.Write([]byte(`{"login":"real_dev"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	old := osint.AccountsBase
	osint.AccountsBase = srv.URL
	defer func() { osint.AccountsBase = old }()
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() { v.input.SetText("@real_dev"); v.lookup() })
	waitFor(t, func() bool {
		var s string
		uiDoWait(func() { s = v.text })
		return strings.Contains(s, "Lichess: ")
	})
	uiDoWait(func() {
		for _, want := range []string{"## Accounts with this name (each site's own answer)", "- GitHub: an account exists: https://github.com/real_dev", "- Lichess: no account with this name", "- Keybase: not checked (404 Not Found)", "may belong to another person"} {
			if !strings.Contains(v.text, want) {
				t.Errorf("no %q in\n%s", want, v.text)
			}
		}
		v.frame.Close()
	})
}
