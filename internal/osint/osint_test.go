package osint

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/net/idna"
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
		"1.2.3.4":                            {"ip", "1.2.3.4"},
		"2001:db8::1":                        {"ip", "2001:db8::1"},
		"Example.COM":                        {"domain", "example.com"},
		"https://www.example.com/a?b=1":      {"url", "https://www.example.com/a?b=1"},
		"https://www.example.com/":           {"domain", "example.com"},
		"AS13335":                            {"asn", "AS13335"},
		"as 64500":                           {"asn", "AS64500"},
		"ИНН 7707083893":                     {"org", "INN 7707083893"},
		"ОГРН: 1027700132195":                {"org", "OGRN 1027700132195"},
		"https://bit.ly":                     {"url", "https://bit.ly"},
		"http://1.2.3.4:8080/":               {"ip", "1.2.3.4"},
		"user@mail.example.org":              {"email", "user@mail.example.org"},
		"@some_user":                         {"username", "some_user"},
		"john_doe":                           {"username", "john_doe"},
		"@john.doe":                          {"username", "john.doe"}, // "@" makes it a name
		"two words":                          {"", "two words"},
		"+7 916 123-45-67":                   {"phone", "+79161234567"},
		"89161234567":                        {"phone", "89161234567"}, // digits only: a number, not a user name
		"(202) 555-0123":                     {"phone", "2025550123"},
		"@1234567":                           {"username", "1234567"},
		"12345":                              {"username", "12345"}, // too short for a number
		"00:1a:2b:3c:4d:5e":                  {"mac", "00:1A:2B:3C:4D:5E"},
		"00-1A-2B-3C-4D-5E":                  {"mac", "00:1A:2B:3C:4D:5E"},
		"D41D8CD98F00B204E9800998ECF8427E":   {"hash", "d41d8cd98f00b204e9800998ecf8427e"},
		"1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa": {"crypto", "1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa"},
		"1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNb": {"username", "1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNb"}, // wrong checksum: a name
		"bc1qar0srrr7xfkvy5l643lydnw9re59gtzzwf5mdq": {"crypto", "bc1qar0srrr7xfkvy5l643lydnw9re59gtzzwf5mdq"},
		"0xde0B295669a9FD93d5F28D9Ec85E40f4cb697BAe": {"crypto", "0xde0B295669a9FD93d5F28D9Ec85E40f4cb697BAe"},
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
	oldR, oldI, oldS := RDAPBase, InternetDBBase, RIPEStatBase
	defer func() { RDAPBase, InternetDBBase, RIPEStatBase = oldR, oldI, oldS }()
	RDAPBase, InternetDBBase, RIPEStatBase = srv.URL, srv.URL, srv.URL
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
	if !ok || strings.Join(argv, "|") != "/bin/true|run|--rm|-v|/home/u/Photos:/data|-w|/data|"+BoxImage+"|exiftool|-a|-G1|-s|/data/a b.jpg" {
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
	if err != nil || !strings.Contains(c, "build -t "+BoxImage) {
		t.Error(c, err)
	}
}

func TestPhoneSection(t *testing.T) {
	old := DefaultRegion
	defer func() { DefaultRegion = old }()
	DefaultRegion = "RU"
	for in, want := range map[string][]string{
		"89031234567":       {"read as a number of Russia (RU)", "+7 903 123-45-67", "Country: Russia (RU)\n", "Type: mobile", "Carrier the range was given to: Beeline"},
		"+1 202 555 0123":   {"+1 202-555-0123", "Country: United States (US); area: Washington"},
		"+7 495 123-45-67":  {"Country: Russia (RU); area: Moscow", "Type: landline"},
		"+7 000 000 00 00":  {"Not a valid number"},
		"0044 20 7946 0000": {"+44 20 7946 0000", "United Kingdom (GB)"}, // 00: the international prefix
		"4915112345678":     {"Read as an international number", "+49 1511 2345678", "Germany (DE)", "Type: mobile"},
	} {
		text := sectionText(phoneSection(in))
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Errorf("%s: no %q in\n%s", in, w, text)
			}
		}
	}
	DefaultRegion = "" // no region: every country where the number is valid
	text := sectionText(phoneSection("89161234567"))
	for _, w := range []string{"valid in the numbering plans of", "Russia (RU): +7 916 123-45-67", "Germany (DE)"} {
		if !strings.Contains(text, w) {
			t.Errorf("no region: no %q in\n%s", w, text)
		}
	}
	DefaultRegion = "US" // valid only in Russia's plan once read without the system's region
	if text := sectionText(phoneSection("89031234567")); !strings.Contains(text, "Russia (RU)") {
		t.Errorf("US system, Russian number:\n%s", text)
	}
}

func sectionText(s Section) string {
	return strings.Join(append(append([]string{}, s.Lines...), s.Markup...), "\n") + "\n" + s.Err
}

func TestPhoneLinks(t *testing.T) {
	old := DefaultRegion
	defer func() { DefaultRegion = old }()
	DefaultRegion = "RU"
	for id, want := range map[string]string{
		"zvonili":    "https://zvonili.com/phone/+79161234567",
		"ktozvonil":  "https://ktozvonil.net/nomer/79161234567",
		"syncme":     "https://sync.me/search/?number=79161234567",
		"truecaller": "https://www.truecaller.com/search/ru/9161234567",
		"spamcalls":  "https://spamcalls.net/en/num/79161234567",
		"whocallsme": "", // USA and Canada only
	} {
		if got := PhoneLink(id, "8 916 123-45-67"); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
	if got := PhoneLink("whocallsme", "+12025550123"); got != "https://whocallsme.com/Phone-Number.aspx/2025550123" {
		t.Errorf("whocallsme %q", got)
	}
	if got := PhoneLink("phonesearch", "+79161234567"); !strings.Contains(got, "duckduckgo.com/?q=") || !strings.Contains(got, "%2B79161234567") {
		t.Errorf("search %q", got)
	}
	tool, _ := ByID("zvonili")
	if got := tool.LinkFor(KindPhone, "+79161234567"); got != "https://zvonili.com/phone/+79161234567" {
		t.Errorf("LinkFor %q", got)
	}
	if got := tool.LinkFor(KindPhone, "+12025550123"); got != "https://zvonili.com" { // not its country: the home page
		t.Errorf("LinkFor US %q", got)
	}
}

func TestPhoneCovers(t *testing.T) {
	who, _ := ByID("whocallsme")
	sync, _ := ByID("syncme")
	if who.Covers(KindPhone, "+79031234567") || !who.Covers(KindPhone, "+12025550123") || !sync.Covers(KindPhone, "+79031234567") {
		t.Error("a site for USA and Canada is offered for a Russian number, or the reverse")
	}
}

func TestNewKinds(t *testing.T) {
	if text := sectionText(cryptoSection("0xde0B295669a9FD93d5F28D9Ec85E40f4cb697BAe")); !strings.Contains(text, "Checksum (EIP-55): right") {
		t.Errorf("eth:\n%s", text)
	}
	if text := sectionText(cryptoSection("0xde0B295669a9FD93d5F28D9Ec85E40f4cb697BAE")); !strings.Contains(text, "WRONG") {
		t.Errorf("eth typo:\n%s", text)
	}
	if text := sectionText(cryptoSection("bc1qar0srrr7xfkvy5l643lydnw9re59gtzzwf5mdq")); !strings.Contains(text, "SegWit") {
		t.Errorf("btc:\n%s", text)
	}
	if text := sectionText(macSection("DA:A1:19:00:00:01")); !strings.Contains(text, "Locally administered") {
		t.Errorf("random mac:\n%s", text)
	}
	if text := sectionText(macSection("00:1A:2B:3C:4D:5E")); !strings.Contains(text, "Universally") {
		t.Errorf("mac:\n%s", text)
	}
	r, sum, err := HashFile("a.txt", strings.NewReader(""))
	if err != nil || sum != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" || !strings.Contains(r.Markdown(), "MD5: d41d8cd98f00b204e9800998ecf8427e") {
		t.Errorf("hash: %v %s\n%s", err, sum, r.Markdown())
	}
	for _, c := range []struct {
		id   string
		k    Kind
		tg   string
		want string
	}{
		{"virustotal", KindHash, sum, "https://www.virustotal.com/gui/file/" + sum},
		{"virustotal", KindIP, "8.8.8.8", "https://www.virustotal.com/gui/ip-address/8.8.8.8"},
		{"greynoise", KindIP, "8.8.8.8", "https://viz.greynoise.io/ips/8.8.8.8"},
		{"urlscan", KindDomain, "example.com", "https://urlscan.io/domain/example.com"},
		{"etherscan", KindCrypto, "1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa", "https://etherscan.io"}, // not its network: home page
		{"btcexplorer", KindCrypto, "1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa", "https://www.blockchain.com/explorer/addresses/btc/1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa"},
		{"maclookup", KindMAC, "00:1A:2B:3C:4D:5E", "https://maclookup.app/search/result?mac=00%3A1A%3A2B%3A3C%3A4D%3A5E"},
		{"abuseipdb", KindIP, "8.8.8.8", "https://www.abuseipdb.com"}, // page form not checked: home page
	} {
		tool, ok := ByID(c.id)
		if !ok {
			t.Fatalf("no %s", c.id)
		}
		if got := tool.LinkFor(c.k, c.tg); got != c.want {
			t.Errorf("%s: %q, want %q", c.id, got, c.want)
		}
	}
	if Tools[len(Tools)-1].ID != "osintframework" {
		t.Error("the catalogue of tools is not last")
	}
}

func TestDorks(t *testing.T) {
	old := DefaultRegion
	defer func() { DefaultRegion = old }()
	DefaultRegion = "RU"
	d := Dorks(KindDomain, "example.com")
	if len(d) < 8 || d[0].Query != "site:example.com" || !d[0].Simple || d[3].Query != `site:example.com intitle:"index of"` || d[3].Simple {
		t.Errorf("domain dorks %+v", d)
	}
	p := Dorks(KindPhone, "89031234567")
	if len(p) == 0 || p[0].Query != `"+79031234567" OR "+7 903 123-45-67" OR "8 (903) 123-45-67" OR "79031234567"` {
		t.Errorf("phone dorks %+v", p)
	}
	if got := SearchURL(Engines[0].Base, `site:example.com intitle:"index of"`); got != "https://www.google.com/search?q=site%3Aexample.com+intitle%3A%22index+of%22" {
		t.Errorf("url %s", got)
	}
	if Dorks(KindMAC, "00:1A:2B:3C:4D:5E") != nil || Dorks(KindFile, "") != nil {
		t.Error("dorks for a MAC address or a file not hashed yet")
	}
}

// RIPEstat's answers: the network, its holder, the abuse contact and the
// place, with a word that the place is a database guess.
func TestNetworkSection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/data/") && r.URL.Query().Get("sourceapp") != "twinfm" {
			http.Error(w, "no sourceapp", 400)
			return
		}
		switch r.URL.Path {
		case "/data/network-info/data.json":
			w.Write([]byte(`{"status":"ok","data":{"asns":["64500"],"prefix":"192.0.2.0/24"}}`))
		case "/data/as-overview/data.json":
			w.Write([]byte(`{"status":"ok","data":{"holder":"EXAMPLE-AS - Example Hosting"}}`))
		case "/data/abuse-contact-finder/data.json":
			w.Write([]byte(`{"status":"ok","data":{"abuse_contacts":["abuse@example.net"],"authoritative_rir":"ripe"}}`))
		case "/data/maxmind-geo-lite/data.json":
			if r.URL.Query().Get("resource") == "192.0.2.99" {
				w.Write([]byte(`{"status":"ok","data":{"located_resources":[{"locations":[{"country":"?","city":""}]}]}}`))
				return
			}
			w.Write([]byte(`{"status":"ok","data":{"located_resources":[{"locations":[{"country":"NL","city":"Amsterdam","covered_percentage":100}]}]}}`))
		case "/cdx/search/cdx":
			if r.URL.Query().Get("limit") == "1" {
				w.Write([]byte(`[["timestamp","statuscode"],["20020120142510","200"]]`))
			} else {
				w.Write([]byte(`[["timestamp","statuscode"],["20261213054514","200"]]`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldS, oldW := RIPEStatBase, WaybackBase
	defer func() { RIPEStatBase, WaybackBase = oldS, oldW }()
	RIPEStatBase, WaybackBase = srv.URL, srv.URL
	text := sectionText(networkSection(context.Background(), "192.0.2.10"))
	for _, w := range []string{"Prefix: 192.0.2.0/24", "AS64500: EXAMPLE-AS - Example Hosting", "Abuse contact (for reports of attacks, spam): abuse@example.net", "Registry: RIPE", "Amsterdam, Netherlands (NL)", "database guess"} {
		if !strings.Contains(text, w) {
			t.Errorf("no %q in\n%s", w, text)
		}
	}
	if text := sectionText(networkSection(context.Background(), "192.0.2.99")); !strings.Contains(text, "not in the geolocation database") || strings.Contains(text, "?") {
		t.Errorf("anycast:\n%s", text)
	}
	if text := sectionText(waybackSection(context.Background(), "example.com")); !strings.Contains(text, "First saved: 2002-01-20") || !strings.Contains(text, "Last saved: 2026-12-13") {
		t.Errorf("wayback:\n%s", text)
	}
}

// A visit to a site: the redirect to HTTPS, the answer, title, software,
// protective headers present and missing, the certificate (not trusted
// here: a test one), robots.txt and security.txt.
func TestWebsite(t *testing.T) {
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Server", "nginx/1.25")
			w.Header().Set("X-Powered-By", "PHP/8.3")
			w.Header().Set("Strict-Transport-Security", "max-age=1")
			w.Write([]byte(`<html><head><title> Example &amp; Co </title><meta name="generator" content="WordPress 6.7"><link rel="icon" href="/fav.png"></head><script>gtag('config', 'G-AB12CD34EF')</script></html>`))
		case "/fav.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("\x89PNG fake icon"))
		case "/robots.txt":
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("User-agent: *\nDisallow: /admin/\nDisallow: /backup/\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer tlsSrv.Close()
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, tlsSrv.URL+"/", http.StatusMovedPermanently)
	}))
	defer plain.Close()
	old := siteURL
	defer func() { siteURL = old }()
	siteURL = func(d, scheme string) string {
		if scheme == "https" {
			return "https://127.0.0.1:1" // nothing listens: HTTPS fails, HTTP is tried
		}
		return plain.URL
	}
	text := sectionText(Website(context.Background(), "example.com"))
	for _, w := range []string{"HTTPS: ", "Redirect: " + plain.URL + " → 301 → " + tlsSrv.URL + "/", "Answer: 200 OK", "Title: Example & Co", "Server: nginx/1.25", "X-Powered-By: PHP/8.3",
		"Made with (meta generator): WordPress 6.7", "Protective headers sent: Strict-Transport-Security", "Protective headers missing: Content-Security-Policy",
		"Certificate: for ", "does NOT check out", "robots.txt: 2 closed paths: /admin/ /backup/", "security.txt: none",
		"Tracking ids: G-AB12CD34EF\n", "Tracking ids on PublicWWW (other sites with the same): [G-AB12CD34EF](https://publicwww.com/websites/%22G-AB12CD34EF%22/)",
		"Favicon: " + tlsSrv.URL + "/fav.png\n", "Favicon: Shodan hash " + fmt.Sprint(FaviconHash([]byte("\x89PNG fake icon"))) + " ([Shodan](https://www.shodan.io/search?query=http.favicon.hash%3A"} {
		if !strings.Contains(text, w) {
			t.Errorf("no %q in\n%s", w, text)
		}
	}
}

// The report grows section by section; a slow service holds back nothing.
func TestLookupEach(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/192.0.2.10" { // InternetDB is slow
			<-release
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	defer close(release)
	oldR, oldI, oldS := RDAPBase, InternetDBBase, RIPEStatBase
	defer func() { RDAPBase, InternetDBBase, RIPEStatBase = oldR, oldI, oldS }()
	RDAPBase, InternetDBBase, RIPEStatBase = srv.URL, srv.URL, srv.URL
	got := make(chan int, 10)
	go LookupEach(context.Background(), KindIP, "192.0.2.10", func(p *Report) { got <- len(p.Sections) })
	for want := 1; want <= 3; want++ {
		select {
		case n := <-got:
			if n != want {
				t.Fatalf("%d sections, want %d", n, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("the slow service held back section %d", want)
		}
	}
}

// The network programs: arguments by the program found, the kind of
// target and the system.
func TestNetTools(t *testing.T) {
	old := lookPath
	defer func() { lookPath = old }()
	have := map[string]bool{}
	lookPath = func(n string) (string, error) {
		if have[n] {
			return "/usr/bin/" + n, nil
		}
		return "", errors.New("no")
	}
	cmd := func(id, target string) string {
		tl, ok := ByID(id)
		if !ok {
			t.Fatalf("no %s", id)
		}
		return tl.Command(target)
	}
	if runtime.GOOS != "windows" { // there it is tracert, checked below
		have["tracepath"] = true
		if c := cmd("traceroute", "example.com"); c != "tracepath example.com" {
			t.Error(c)
		}
		have["mtr"], have["traceroute"] = true, true
		if c := cmd("traceroute", "192.0.2.1"); c != "traceroute 192.0.2.1" {
			t.Error(c)
		}
		have["traceroute"], have["tracepath"] = false, false
		if c := cmd("traceroute", "192.0.2.1"); c != "mtr -r -w -c 3 192.0.2.1" {
			t.Error(c)
		}
	}
	have["dig"] = true
	if c := cmd("dig", "192.0.2.1"); c != "dig '+noall' '+answer' -x 192.0.2.1" {
		t.Error(c)
	}
	if c := cmd("dig", "example.com"); c != "dig '+noall' '+answer' example.com A example.com AAAA example.com MX example.com NS example.com TXT example.com SOA example.com CAA" {
		t.Error(c)
	}
	if c := cmd("nmap", "example.com"); c != "" {
		t.Errorf("nmap is not installed: %q", c)
	}
	// a missing one says how to get it on every system: Windows showed an
	// empty "Not installed:" for host
	for _, id := range []string{"dig", "host", "whois", "nmap"} {
		tl, _ := ByID(id)
		for _, goos := range []string{"linux", "windows", "darwin"} {
			if tl.Install[goos] == "" {
				t.Errorf("%s: no install hint for %s", id, goos)
			}
		}
	}
	var win []Tool = netTools("windows")
	for _, tl := range win {
		switch tl.ID {
		case "ping":
			if strings.Join(tl.args, " ") != "-n 4 %s" {
				t.Error(tl.args)
			}
		case "traceroute":
			if tl.Bins[0] != "tracert" || strings.Join(tl.argsOf(`C:\Windows\System32\TRACERT.EXE`, "example.com"), " ") != "-d %s" {
				t.Error(tl.Bins)
			}
		}
	}
	tools := For(KindIP)
	if len(tools) < 10 || tools[0].Bins == nil {
		t.Error("catalogue order")
	}
}

// The t.me link only for a name Telegram allows.
func TestTelegramLink(t *testing.T) {
	tg, ok := ByID("telegram")
	if !ok {
		t.Fatal("no telegram")
	}
	if u := tg.LinkFor(KindUsername, "some_dev"); u != "https://t.me/some_dev" || !tg.Covers(KindUsername, "some_dev") {
		t.Error(u)
	}
	for _, bad := range []string{"abc", "john.doe", "_name1", "name_", "1name"} {
		if tg.Covers(KindUsername, bad) {
			t.Errorf("%q is no Telegram name", bad)
		}
	}
}

// Only 5 hex digits of the SHA-1 are sent; the count is read here.
func TestPwnedCount(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path + " " + r.Header.Get("Add-Padding")
		// SHA-1("password") = 5BAA61E4C9B93F3F0682250B6CF8331B7EE68FD8
		w.Write([]byte("0018A45C4D1DEF81644B54AB7F969B88D65:1\r\n1E4C9B93F3F0682250B6CF8331B7EE68FD8:52373976\r\n"))
	}))
	defer srv.Close()
	old := PwnedBase
	defer func() { PwnedBase = old }()
	PwnedBase = srv.URL
	n, err := PwnedCount(context.Background(), "password")
	if err != nil || n != 52373976 || asked != "/range/5BAA6 true" {
		t.Errorf("%d %v %q", n, err, asked)
	}
	if n, err := PwnedCount(context.Background(), "an-unlikely-passphrase-for-tests"); err != nil || n != 0 {
		t.Errorf("%d %v", n, err)
	}
}

// A profile link per network, only for a name the network allows.
func TestProfileLinks(t *testing.T) {
	want := map[string]string{"instagram": "https://www.instagram.com/some_dev/", "facebook": "", "vk": "https://vk.com/some_dev",
		"tiktok": "https://www.tiktok.com/@some_dev", "x": "https://x.com/some_dev", "linkedin": "", "snapchat": "https://www.snapchat.com/add/some_dev"}
	for id, w := range want {
		tl, ok := ByID(id)
		if !ok {
			t.Fatalf("no %s", id)
		}
		if got := tl.LinkFor(KindUsername, "some_dev"); tl.Covers(KindUsername, "some_dev") && got != w || !tl.Covers(KindUsername, "some_dev") && w != "" {
			t.Errorf("%s: %q", id, got)
		}
	}
	x, _ := ByID("x")
	if x.Covers(KindUsername, "a_name_longer_than_15") {
		t.Error("X allows 15 characters")
	}
	li, _ := ByID("linkedin")
	if li.LinkFor(KindUsername, "jane-example") != "https://www.linkedin.com/in/jane-example" {
		t.Error(li.LinkFor(KindUsername, "jane-example"))
	}
}

// A phishing-like message (all made up): the display name shows a bank's
// address, replies go elsewhere, DMARC failed, a hop is out of order.
func TestHeadersReport(t *testing.T) {
	raw := "Received: by mx.example.net with SMTP id abc; Tue, 2 Dec 2025 10:00:09 +0000\r\n" +
		"Received: from relay.example.org (relay.example.org [198.51.100.7])\r\n\tby mx.example.net with ESMTPS; Tue, 2 Dec 2025 10:00:05 +0000\r\n" +
		"Received: from laptop (unknown [192.168.1.20])\r\n\tby relay.example.org with ESMTP; Tue, 2 Dec 2025 10:00:02 +0000\r\n" +
		"Authentication-Results: mx.example.net; spf=pass smtp.mailfrom=example.org; dkim=none; dmarc=fail (p=REJECT) header.from=bank.example\r\n" +
		"DKIM-Signature: v=1; a=rsa-sha256; d=example.org; s=mail2025; h=from:to\r\n" +
		"From: \"support@bank.example\" <alerts@bank.example>\r\n" +
		"Reply-To: helpdesk@other.example\r\n" +
		"Return-Path: <bounce@example.org>\r\n" +
		"Subject: =?UTF-8?B?0J/RgNC+0LLQtdGA0LrQsA==?=\r\n" +
		"Message-ID: <123@example.org>\r\n" +
		"Date: Tue, 2 Dec 2025 10:00:00 +0000\r\n\r\nbody"
	if !LooksLikeHeaders(raw) {
		t.Fatal("not taken for headers")
	}
	r, err := HeadersReport(raw)
	if err != nil {
		t.Fatal(err)
	}
	md := r.Markdown()
	for _, w := range []string{"# alerts@bank.example (headers)", "Subject: Проверка", "replies go to another domain (other.example)",
		"bounces go to example.org", "DMARC: fail — WARNING", "SPF: pass", "DKIM: none — WARNING", "signed by example.org (selector mail2025) — not the sender's domain bank.example",
		"Hop 1: laptop [192.168.1.20] → relay.example.org, 2025-12-02 10:00:02 UTC", "Hop 2: relay.example.org [198.51.100.7] → mx.example.net, 2025-12-02 10:00:05 UTC (+3s)",
		"The first public address on the route: 198.51.100.7"} {
		if !strings.Contains(md, w) {
			t.Errorf("no %q in\n%s", w, md)
		}
	}
	if strings.Contains(md, "the name shown is the address") {
		t.Error("the name shows an address of the same domain: no warning")
	}
	r, _ = HeadersReport("From: \"support@bank.example\" <x@attacker.example>\nDate: Tue, 2 Dec 2025 10:00:00 +0000\nSubject: hi\nMessage-ID: <1@attacker.example>\n")
	if !strings.Contains(r.Markdown(), "WARNING: the name shown is the address support@bank.example, but the mail is from x@attacker.example") {
		t.Error(r.Markdown())
	}
}

// A link read without opening it: the tricks show in the link itself.
func TestURLSection(t *testing.T) {
	text := func(raw string) string { s, _ := urlSection(raw); return sectionText(s) }
	puny, _ := idna.ToASCII("аpple.com") // the first letter is Cyrillic
	for raw, wants := range map[string][]string{
		"https://" + puny + "/login":                     {"internationalised name: it reads аpple.com", "mixes alphabets (Cyrillic, Latin)"},
		"https://www.bank.example@login.evil.example/a":  {"(www.bank.example) is not the site: the link goes to login.evil.example"},
		"http://198.51.100.7:8080/x":                     {"not encrypted", "unusual port: 8080", "a bare address"},
		"https://bit.ly/abc":                             {"a link shortener"},
		"https://secure.bank.example.co.uk.evil.ru/a":    {"Registered domain: evil.ru", "the site is evil.ru"},
		"https://example.com/go?url=https://other.test/": {"passes on another link (url=https://other.test/)"},
	} {
		got := text(raw)
		for _, w := range wants {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q in\n%s", raw, w, got)
			}
		}
	}
}

// Following a link: each redirect, a meta refresh, the last page's title.
func TestFollowURL(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/s":
			http.Redirect(w, r, "/mid", http.StatusMovedPermanently)
		case "/mid":
			w.Write([]byte(`<html><meta http-equiv="refresh" content="0; url=/end"></html>`))
		case "/end":
			w.Write([]byte(`<title>Sign in</title>`))
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		}
	}))
	defer srv.Close()
	got := sectionText(FollowURL(context.Background(), srv.URL+"/s"))
	for _, w := range []string{"Step 1: " + srv.URL + "/s: 301 Moved Permanently →", "Step 2: " + srv.URL + "/mid: 200 OK →", "Step 3: " + srv.URL + "/end: 200 OK, title: Sign in"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
	if got := sectionText(FollowURL(context.Background(), srv.URL+"/loop")); !strings.Contains(got, "circle") {
		t.Error(got)
	}
}

// Company numbers: the check digits, read offline; a person's number is
// not taken.
func TestOrgSection(t *testing.T) {
	for in, want := range map[string]string{
		"INN 7707083893":     "check digit right",
		"INN 7707083894":     "check digit is wrong",
		"OGRN 1027700132195": "Year the record was made: 2002; region code 77",
		"OGRN 1027700132196": "check digit is wrong",
		"INN 500100732259":   "belongs to a person or a sole trader",
	} {
		if got := sectionText(orgSection(in)); !strings.Contains(got, want) {
			t.Errorf("%s: no %q in %s", in, want, got)
		}
	}
}

func TestASNSection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/data/as-overview/data.json":
			w.Write([]byte(`{"status":"ok","data":{"holder":"EXAMPLE-AS - Example","announced":true}}`))
		case "/data/announced-prefixes/data.json":
			w.Write([]byte(`{"status":"ok","data":{"prefixes":[{"prefix":"192.0.2.0/24"},{"prefix":"2001:db8::/32"}]}}`))
		}
	}))
	defer srv.Close()
	old := RIPEStatBase
	defer func() { RIPEStatBase = old }()
	RIPEStatBase = srv.URL
	got := sectionText(asnSection(context.Background(), "AS64500"))
	for _, w := range []string{"Holder: EXAMPLE-AS - Example", "Announces 1 IPv4 and 1 IPv6 blocks", "IPv4: 192.0.2.0/24", "IPv6: 2001:db8::/32"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in %s", w, got)
		}
	}
}

// A domain that sends through Google Workspace without its own DKIM key
// and gets no DMARC verdict; the last hop is inside the receiving service.
func TestHeadersWorkspace(t *testing.T) {
	raw := "Received: by 2001:db8::1 with SMTP id x1;\r\n        Thu, 10 Dec 2026 10:00:02 +0000\r\n" +
		"Authentication-Results: mx.example.net;\r\n       dkim=pass header.i=@example-org.20260707.gappssmtp.com;\r\n       spf=pass smtp.mailfrom=a@mail.example.org\r\n" +
		"Received: from mail-sor-f1.example.net (mail-sor-f1.example.net [192.0.2.10])\r\n        by mx.example.net with SMTPS id y2; Thu, 10 Dec 2026 10:00:01 +0000\r\n" +
		"DKIM-Signature: v=1; a=rsa-sha256; d=example-org.20260707.gappssmtp.com; s=20260707; b=x\r\n" +
		"From: A <a@mail.example.org>\r\nSubject: hi\r\n\r\nbody\r\n"
	r, err := HeadersReport(raw)
	if err != nil {
		t.Fatal(err)
	}
	got := r.Markdown()
	for _, w := range []string{"DMARC: no verdict from the receiving server", "Google Workspace's own key", "Hop 2: (within the receiving service) → 2001:db8::1"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
}

// The fields of a report are explained once each, sections too.
func TestGlossary(t *testing.T) {
	md := "# x\n\n## Hosting of 192.0.2.1\n\n- Prefix: 192.0.2.0/24\n- AS64500: EXAMPLE\n- administrative, technical: Example\n\n## Route (oldest first)\n\n- Hop 1: a → b\n- Hop 2: b → c\n- signed by example.org (selector s1)\n- Author (XMP): A\n- Author: B\n- nonsense: here\n"
	var names []string
	for _, g := range Glossary(md) {
		names = append(names, g.Name)
		if g.Meaning == "" {
			t.Error(g.Name)
		}
	}
	if got := strings.Join(names, "|"); got != "Hosting|Prefix|AS64500|administrative|Route (oldest first)|Hop|signed by|Author (XMP)" {
		t.Error(got)
	}
}

// TestBoxHasTools: each program the catalogue runs from the toolbox is
// installed in its Dockerfile and checked to start there, and the image's
// version is the one TwinFM asks for.
func TestBoxHasTools(t *testing.T) {
	df := string(boxDockerfile)
	check := df[strings.LastIndex(df, "# a check that every program starts"):]
	for _, tl := range Tools {
		if !tl.inBox || tl.console {
			continue
		}
		if !strings.Contains(check, " "+tl.Bins[0]+" ") {
			t.Errorf("%s (%s) is not checked in the Dockerfile", tl.Name, tl.Bins[0])
		}
	}
	v := BoxImage[strings.LastIndex(BoxImage, ":")+1:]
	if !strings.Contains(df, `LABEL io.twinfm.osint="`+v+`"`) {
		t.Errorf("the Dockerfile's label is not %s", v)
	}
}

// TestMarkdownFromOthers: text from others (a page's title, a DNS record)
// is shown as it came, never as markup: a picture in it would be fetched
// from that site when the report is shown, telling it who looks.
func TestMarkdownFromOthers(t *testing.T) {
	hostile := []string{
		"title: ![p](https://evil.example/track.png)",
		"title2: [login](https://evil.example/login) <img src=x onerror=alert(1)> **bold** `code` | a | b |",
		"# heading & more",
	}
	r := &Report{Kind: KindDomain, Target: "example.com", Sections: []Section{{Title: "Website", Lines: hostile,
		Markup: []string{"made here: [PublicWWW](https://publicwww.com/websites/%22G-1%22/)"}}}}
	page := string(EvidenceHTML(Evidence{Target: "example.com", Kind: KindDomain, Report: r.Markdown()}))
	report := page[strings.Index(page, "<h2>Report</h2>"):strings.Index(page, "<h2>Sources</h2>")]
	for _, bad := range []string{"<img", "evil.example/login\"", "<h1>heading", "<table"} {
		if strings.Contains(report, bad) {
			t.Errorf("%s in\n%s", bad, report)
		}
	}
	shown := strings.ReplaceAll(report, zwsp, "") // invisible: the text reads as it came
	for _, want := range []string{"![p](https://evil.example/track.png)", "[login](https://evil.example/login)", "&lt;img src=x onerror=alert(1)&gt;", "# heading &amp; more",
		`<a href="https://publicwww.com/websites/%22G-1%22/">PublicWWW</a>`} {
		if !strings.Contains(shown, want) {
			t.Errorf("no %q in\n%s", want, report)
		}
	}
	// no backslash shows (the panel's Markdown shows one as it is), and
	// dates, addresses and names stay as they are, for the timeline
	for _, s := range []string{"registration: 2026-08-14, 203.0.113.20", "TXT: _k2n1y4vw3qtb4skdx9e7dxt97qrmmq9", "a*b_c & d!"} {
		if got := EscapeMarkdown(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}

// TestOptionLike: a target that starts with "-" is no name or address,
// and is never given to a program, which would read it as an option
// ("-oX": Sherlock's output file X).
func TestOptionLike(t *testing.T) {
	for _, s := range []string{"-oX", "--help", "-v", "-example.com", "@-x", "-x@example.com", "--only-used@example.com"} {
		if k, _ := Detect(s); k == KindUsername || k == KindEmail || k == KindDomain {
			t.Errorf("%q taken as %s", s, k)
		}
	}
	for _, s := range []string{"@john_doe", "@john.doe", "_x9", "a-b"} {
		if k, _ := Detect(s); k != KindUsername {
			t.Errorf("%q: %s", s, k)
		}
	}
	sh, _ := ByID("sherlock")
	sh.inBox = false
	defer func(old func(string) (string, error)) { lookPath = old }(lookPath)
	lookPath = func(n string) (string, error) { return "/usr/bin/" + n, nil }
	if _, ok := sh.Argv("-oX", ""); ok {
		t.Error("an option given as the target")
	}
	if _, err := Run(context.Background(), sh, "--help", ""); err == nil || !strings.Contains(err.Error(), "option") {
		t.Errorf("run: %v", err)
	}
	if a, ok := sh.Argv("john_doe", ""); !ok || a[len(a)-1] != "john_doe" {
		t.Errorf("a name: %v %v", a, ok)
	}
}

// TestRunNoise: gau's warning about its missing config is not output.
func TestRunNoise(t *testing.T) {
	out := "time=\"2026-12-14T04:23:52Z\" level=warning msg=\"error reading config: Config file /root/.gau.toml not found, using default config\"\nhttps://example.com/\n"
	if got := noiseRe.ReplaceAllString(out, ""); got != "https://example.com/\n" {
		t.Errorf("%q", got)
	}
	// Maigret's traceback for a site its database breaks: the error line stays
	tb := "[+] Telegram: https://t.me/example\n[executors.py:72] ERROR  05:33:08 Error in worker: ' getUser(username'\nTraceback (most recent call last):\n  File \"/opt/x.py\", line 55, in worker\n    result = query_task.result()\n             ^^^^^^^^^^^^^^^^^^^\nKeyError: ' getUser(username'\n[+] Memrise: https://www.memrise.com/user/example/\n"
	if got := noiseRe.ReplaceAllString(tb, ""); got != "[+] Telegram: https://t.me/example\n[executors.py:72] ERROR  05:33:08 Error in worker: ' getUser(username'\n[+] Memrise: https://www.memrise.com/user/example/\n" {
		t.Errorf("traceback: %q", got)
	}
	if got := lineEnds.Replace("a\r\nb\r 1%|\r 50%|\n"); got != "a\nb\n 1%|\n 50%|\n" {
		t.Errorf("line ends: %q", got)
	}
}

// TestHoleheOutput: holehe's list in short, the sites that did not answer
// named (with --only-used they were hidden and "used nowhere" looked found).
func TestHoleheOutput(t *testing.T) {
	out := "Twitter : @palenath\n 0%|  | 0/5\n 100%|##| 5/5\n\n*****\n   someone@example.com\n*****\n[+] amazon.com\n[-] github.com\n[-] spotify.com\n[x] discord.com\n[x] ebay.com\n[+] Email used, [-] Email not used, [x] Rate limit\n5 websites checked in 2.57 seconds\nFor BTC Donations : 1FHDM49QfZX6pJmhjLE5tB2K6CaTLMZpXZ\n"
	want := "used on 1: amazon.com\nnot used: 2 sites\nnot checked, the site limited or refused the request (try again later, or from another address): 2: discord.com, ebay.com\n5 websites checked in 2.57 seconds\n"
	if got := holeheOutput(out); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := holeheOutput("[-] github.com\n3 websites checked in 1 seconds\n"); !strings.HasPrefix(got, "used on none of the sites that answered\nnot used: 1 sites") {
		t.Errorf("none: %q", got)
	}
	if got := holeheOutput("holehe: error: bad address\n"); got != "holehe: error: bad address\n" {
		t.Errorf("an error: %q", got)
	}
	tl, _ := ByID("holehe")
	if strings.Contains(strings.Join(tl.args, " "), "--only-used") {
		t.Error("holehe hides the sites it could not check")
	}
}
