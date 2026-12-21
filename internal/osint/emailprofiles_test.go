package osint

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// a public key packet (new format, tag 6, v4, made 2021-01-01 UTC) and a
// user id packet (tag 13)
func testKey() string {
	pk := []byte{0xC6, 6, 4, 0x5F, 0xEE, 0x66, 0x00, 22}
	uid := "Test Person <person@example.org>"
	pk = append(pk, 0xCD, byte(len(uid)))
	pk = append(pk, uid...)
	return "-----BEGIN PGP PUBLIC KEY BLOCK-----\nComment: 0123 4567 89AB CDEF 0123  4567 89AB CDEF 0123 4567\nComment: Test Person\n\n" + base64.StdEncoding.EncodeToString(pk) + "\n=abcd\n-----END PGP PUBLIC KEY BLOCK-----\n"
}

func TestEmailProfiles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		// sha256("person@example.org")
		case r.URL.Path == "/v3/profiles/46585948dd0fba96dbeb25072af0497936d43223af33784f450ed0673bbf322a":
			w.Write([]byte(`{"display_name":"Test Person","profile_url":"https://gravatar.com/testperson","location":"Example City","job_title":"","company":"Example Ltd","description":"I test things.","verified_accounts":[{"service_label":"GitHub","url":"https://github.com/testperson"}]}`))
		case r.URL.Path == "/vks/v1/by-email/person@example.org":
			w.Write([]byte(testKey()))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldG, oldO := GravatarBase, OpenPGPBase
	GravatarBase, OpenPGPBase = srv.URL, srv.URL
	defer func() { GravatarBase, OpenPGPBase = oldG, oldO }()
	got := strings.Join(emailProfilesSection(context.Background(), " Person@Example.org").Lines, "\n")
	for _, w := range []string{
		"Gravatar: a public profile, written by the owner: name Test Person, place Example City, company Example Ltd; https://gravatar.com/testperson",
		"Gravatar, about: I test things.",
		"verified: GitHub https://github.com/testperson",
		"keys.openpgp.org: an OpenPGP key whose owner confirmed this address by e-mail; fingerprint 0123 4567 89AB CDEF 0123  4567 89AB CDEF 0123 4567; key made 2021-01-01; names in it: Test Person <person@example.org>",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
	got = strings.Join(emailProfilesSection(context.Background(), "nobody@example.org").Lines, "\n")
	if !strings.Contains(got, "Gravatar: no public profile") || !strings.Contains(got, "no key with this address confirmed") {
		t.Errorf("none:\n%s", got)
	}
	// a service that does not answer is "not checked", never "no"
	GravatarBase, OpenPGPBase = "http://127.0.0.1:9", "http://127.0.0.1:9"
	got = strings.Join(emailProfilesSection(context.Background(), "person@example.org").Lines, "\n")
	if strings.Count(got, "not checked") != 2 || strings.Contains(got, "no ") {
		t.Errorf("down:\n%s", got)
	}
}

func TestMailProvider(t *testing.T) {
	for mx, want := range map[string]string{
		"aspmx.l.google.com.":                     "Google",
		"example-com.mail.protection.outlook.com": "Microsoft (Exchange Online",
		"mx.yandex.net":                           "Yandex",
		"mail.example.com":                        "",
		"google.com.evil.example":                 "",
		"notgoogle.com":                           "",
	} {
		if got := MailProvider(mx); (want == "") != (got == "") || !strings.HasPrefix(got, want) {
			t.Errorf("%s: %q", mx, got)
		}
	}
}

// TestEmailProfilesLive asks the real services about TWINFM_LIVE_PROFILES
// (comma-separated addresses that their owners published).
func TestEmailProfilesLive(t *testing.T) {
	list := os.Getenv("TWINFM_LIVE_PROFILES")
	if list == "" {
		t.Skip("TWINFM_LIVE_PROFILES not set")
	}
	for _, e := range strings.Split(list, ",") {
		t.Logf("== %s\n%s", e, strings.Join(emailProfilesSection(context.Background(), e).Lines, "\n"))
	}
}
