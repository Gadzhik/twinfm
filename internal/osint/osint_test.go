package osint

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"twinfm/internal/containers"
)

func TestDetect(t *testing.T) {
	for in, want := range map[string][2]string{
		"1.2.3.4":                       {"ip", "1.2.3.4"},
		"2001:db8::1":                   {"ip", "2001:db8::1"},
		"Example.COM":                   {"domain", "example.com"},
		"https://www.example.com/a?b=1": {"domain", "example.com"},
		"http://1.2.3.4:8080/":          {"ip", "1.2.3.4"},
		"user@mail.example.org":         {"email", "user@mail.example.org"},
		"@some_user":                    {"username", "some_user"},
		"john_doe":                      {"username", "john_doe"},
		"@john.doe":                     {"username", "john.doe"}, // "@" makes it a name
		"two words":                     {"", "two words"},
	} {
		k, v := Detect(in)
		if string(k) != want[0] || v != want[1] {
			t.Errorf("%q: %s %q, want %v", in, k, v, want)
		}
	}
}

func TestCommands(t *testing.T) {
	old, oldD := lookPath, detect
	defer func() { lookPath, detect = old, oldD; ForgetBox() }()
	detect = func() (containers.Engine, bool) { return containers.Engine{}, false }
	ForgetBox()
	lookPath = func(n string) (string, error) {
		if n == "exiftool" || n == "maigret" {
			return "/usr/bin/" + n, nil
		}
		return "", errors.New("no")
	}
	ex, _ := ByID("exiftool")
	if c := ex.Command("/tmp/a b.jpg"); c != "exiftool -a -G1 -s '/tmp/a b.jpg'" && runtime.GOOS != "windows" {
		t.Errorf("%q", c)
	}
	sh, _ := ByID("sherlock")
	if sh.Command("x") != "" || sh.InstallHint() == "" {
		t.Error("sherlock is not installed here")
	}
	if runtime.GOOS != "windows" && Quote("it's") != `'it'"'"'s'` {
		t.Errorf("%s", Quote("it's"))
	}
	if len(For(KindPhoto)) < 5 || len(For(KindUsername)) < 2 {
		t.Error("catalogue")
	}
	if u := SunCalcURL(43.5855, 39.7231, time.Date(2025, 7, 14, 18, 5, 0, 0, time.UTC)); u != "https://www.suncalc.org/#/43.58550,39.72310,15/2025.07.14/18:05/1/3" {
		t.Error(u)
	}
	if u := OverpassTurboURL(`node["amenity"="cafe"](around:500,43.58,39.72);out;`); !strings.HasPrefix(u, "https://overpass-turbo.eu/?Q=node%5B") || !strings.HasSuffix(u, "&R") {
		t.Error(u)
	}
}

// The lookups read the services' answers; a service that fails says so in
// its section and the others are still there.
func TestLookupIP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/ip/"):
			w.Write([]byte(`{"name":"EXAMPLE-NET","startAddress":"192.0.2.0","endAddress":"192.0.2.255","country":"NL",
				"events":[{"eventAction":"registration","eventDate":"2010-01-02T00:00:00Z"}],
				"entities":[{"roles":["registrant"],"vcardArray":["vcard",[["version",{},"text","4.0"],["fn",{},"text","Example Hosting B.V."]]]}]}`))
		case r.URL.Path == "/192.0.2.10":
			w.Write([]byte(`{"ports":[22,80,3306],"hostnames":["db.example.net"],"cpes":["cpe:/a:mysql:mysql"],"tags":[],"vulns":["CVE-2023-0001"]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldR, oldI := RDAPBase, InternetDBBase
	defer func() { RDAPBase, InternetDBBase = oldR, oldI }()
	RDAPBase, InternetDBBase = srv.URL, srv.URL
	r := Lookup(context.Background(), KindIP, "192.0.2.10")
	md := r.Markdown()
	for _, want := range []string{"network name: EXAMPLE-NET", "range: 192.0.2.0 – 192.0.2.255", "country: NL", "registration: 2010-01-02",
		"registrant: Example Hosting B.V.", "open ports: 22, 80, 3306", "known vulnerabilities: CVE-2023-0001", "Reverse DNS"} {
		if !strings.Contains(md, want) {
			t.Errorf("lacks %q:\n%s", want, md)
		}
	}
	r = Lookup(context.Background(), KindIP, "192.0.2.11") // InternetDB 404: nothing open
	if md := r.Markdown(); !strings.Contains(md, "Shodan has not seen open ports") {
		t.Errorf("404:\n%s", md)
	}
}

func TestCrtSh(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "%.example.com" {
			http.Error(w, "bad", 400)
			return
		}
		w.Write([]byte(`[{"name_value":"www.example.com\nexample.com"},{"name_value":"*.dev.example.com"},{"name_value":"mail.example.com"},{"name_value":"evil.com"}]`))
	}))
	defer srv.Close()
	old := CrtShBase
	defer func() { CrtShBase = old }()
	CrtShBase = srv.URL
	s := crtSection(context.Background(), "example.com")
	if strings.Join(s.Lines, " ") != "dev.example.com example.com mail.example.com www.example.com" {
		t.Errorf("%q %s", s.Lines, s.Err)
	}
}

// Without the program, the toolbox image runs it, the photo's folder
// mounted on /data; output is read without a shell and without colours.
func TestBoxAndRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /bin/true and /bin/echo")
	}
	oldL, oldD := lookPath, detect
	defer func() { lookPath, detect = oldL, oldD; ForgetBox() }()
	lookPath = func(n string) (string, error) {
		if n == "sherlock" {
			return "/bin/echo", nil // a "sherlock" that prints its arguments
		}
		return "", errors.New("no")
	}
	detect = func() (containers.Engine, bool) { return containers.Engine{Name: "docker", Path: "/bin/true"}, true }
	ForgetBox()
	if !BoxReady() {
		t.Fatal("the image is there (image inspect succeeds)")
	}
	ex, _ := ByID("exiftool")
	argv, ok := ex.Argv("/home/u/Photos/a b.jpg", "/home/u/Photos")
	if !ok || strings.Join(argv, "|") != "/bin/true|run|--rm|-v|/home/u/Photos:/data|-w|/data|twinfm-osint:1|exiftool|-a|-G1|-s|/data/a b.jpg" {
		t.Errorf("%q", argv)
	}
	if c := ex.CommandIn("/home/u/Photos/a b.jpg", "/home/u/Photos"); !strings.Contains(c, "'/data/a b.jpg'") {
		t.Error(c)
	}
	sh, _ := ByID("sherlock")
	out, err := Run(context.Background(), sh, "x; rm -rf ~", "")
	if err != nil || out != "--print-found --no-color x; rm -rf ~" {
		t.Errorf("%q %v", out, err)
	}
	rn, _ := ByID("recon-ng")
	if _, err := Run(context.Background(), rn, "", ""); err == nil {
		t.Error("an interactive program is for the terminal")
	}
	dir := t.TempDir()
	c, err := BuildCommand(dir)
	if err != nil || !strings.Contains(c, "build -t twinfm-osint:1") {
		t.Error(c, err)
	}
}
