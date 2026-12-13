package osint

import (
	"net/url"
	"strings"
	"testing"
)

func TestMurmur3(t *testing.T) {
	for in, want := range map[string]int32{"": 0, "hello": 613153351, "The quick brown fox jumps over the lazy dog": 776992547, "abc": -1277324294} {
		if got := murmur3([]byte(in)); got != want {
			t.Errorf("%q: %d, want %d", in, got, want)
		}
	}
}

func TestFaviconHash(t *testing.T) {
	// 100 bytes: 136 base64 characters, two lines
	icon := []byte(strings.Repeat("\x00\x01\x02\x03", 25))
	enc := "AAECAwABAgMAAQIDAAECAwABAgMAAQIDAAECAwABAgMAAQIDAAECAwABAgMAAQIDAAECAwABAgMA\nAQIDAAECAwABAgMAAQIDAAECAwABAgMAAQIDAAECAwABAgMAAQIDAAECAw==\n" // Python base64.encodebytes
	if got, want := FaviconHash(icon), murmur3([]byte(enc)); got != want {
		t.Errorf("%d, want %d", got, want)
	}
	s := FaviconSearches(icon)
	if !strings.Contains(s, "https://www.shodan.io/search?query=http.favicon.hash%3A") || !strings.Contains(s, "https://platform.censys.io/search?q=web.endpoints.http.favicons.hash_sha256%3D%22") {
		t.Error(s)
	}
}

func TestTrackingIDs(t *testing.T) {
	page := []byte(`<script>gtag('config', 'G-AB12CD34EF'); ga('create', 'UA-1234567-2');</script>
<script async src="https://www.googletagmanager.com/gtm.js?id=GTM-ABC1234"></script>
<ins data-ad-client="ca-pub-1234567890123456"></ins>
<script>ym(87654321, "init", {});</script><img src="https://mc.yandex.ru/watch/87654321">
<p>UA-1234567-2 again, G-SHORT, gtag version 4.2.1</p>`)
	got := strings.Join(TrackingIDs(page), ",")
	if want := "G-AB12CD34EF,GTM-ABC1234,UA-1234567-2,Yandex.Metrika 87654321,ca-pub-1234567890123456"; got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
	if u := TrackingSearch("UA-1234567-2"); u != "https://publicwww.com/websites/%22UA-1234567-2%22/" {
		t.Error(u)
	}
	if u := TrackingSearch("Yandex.Metrika 87654321"); u != "https://publicwww.com/websites/%2287654321%22/" {
		t.Error(u)
	}
}

func TestFaviconURL(t *testing.T) {
	base, _ := url.Parse("https://shop-example.net/catalog/page?x=1")
	for page, want := range map[string]string{
		`<link rel="stylesheet" href="/a.css"><link rel="icon" type="image/png" href="/static/fav.png">`: "https://shop-example.net/static/fav.png",
		`<LINK REL='shortcut icon' HREF='img/f.ico'>`:                                                    "https://shop-example.net/catalog/img/f.ico",
		`<link rel=icon href=https://cdn.example.org/i.ico>`:                                             "https://cdn.example.org/i.ico",
		`<link rel="apple-touch-icon" href="/apple.png">`:                                                "https://shop-example.net/favicon.ico",
		`<link rel="icon" href="data:image/png;base64,AAAA">`:                                            "https://shop-example.net/favicon.ico",
	} {
		if got := FaviconURL([]byte(page), base); got != want {
			t.Errorf("%s: %s", page, got)
		}
	}
}
