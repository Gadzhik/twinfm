package osint

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/bits"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// murmur3 is MurmurHash3 x86 32-bit with seed 0, as Python's mmh3.hash
// gives it (signed).
func murmur3(data []byte) int32 {
	const c1, c2 = 0xcc9e2d51, 0x1b873593
	var h uint32
	n := len(data) / 4 * 4
	for i := 0; i < n; i += 4 {
		k := binary.LittleEndian.Uint32(data[i:])
		k *= c1
		k = bits.RotateLeft32(k, 15)
		k *= c2
		h ^= k
		h = bits.RotateLeft32(h, 13)
		h = h*5 + 0xe6546b64
	}
	var k uint32
	switch len(data) & 3 {
	case 3:
		k ^= uint32(data[n+2]) << 16
		fallthrough
	case 2:
		k ^= uint32(data[n+1]) << 8
		fallthrough
	case 1:
		k ^= uint32(data[n])
		k *= c1
		k = bits.RotateLeft32(k, 15)
		k *= c2
		h ^= k
	}
	h ^= uint32(len(data))
	h ^= h >> 16
	h *= 0x85ebca6b
	h ^= h >> 13
	h *= 0xc2b2ae35
	h ^= h >> 16
	return int32(h)
}

// FaviconHash is Shodan's http.favicon.hash of an icon: MurmurHash3 of
// its base64 with a new line after every 76 characters and at the end,
// as Python's base64.encodebytes writes it.
func FaviconHash(icon []byte) int32 {
	enc := base64.StdEncoding.EncodeToString(icon)
	var b strings.Builder
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\n")
	return murmur3([]byte(b.String()))
}

// FaviconSearches are the links that find other sites with the same icon.
func FaviconSearches(icon []byte) string {
	h := FaviconHash(icon)
	sum := sha256.Sum256(icon)
	s := hex.EncodeToString(sum[:])
	return fmt.Sprintf("Shodan hash %d ([Shodan](https://www.shodan.io/search?query=%s)), SHA-256 %s… ([Censys](https://platform.censys.io/search?q=%s))",
		h, url.QueryEscape(fmt.Sprintf("http.favicon.hash:%d", h)), s[:16], url.QueryEscape(`web.endpoints.http.favicons.hash_sha256="`+s+`"`))
}

var (
	trackRes = []*regexp.Regexp{
		regexp.MustCompile(`\bUA-\d{4,10}-\d{1,4}\b`),                 // Universal Analytics
		regexp.MustCompile(`\bG-[A-Z0-9]{8,12}\b`),                    // Google Analytics 4
		regexp.MustCompile(`\bGTM-[A-Z0-9]{5,9}\b`),                   // Google Tag Manager
		regexp.MustCompile(`\bca-pub-\d{10,20}\b`),                    // AdSense
		regexp.MustCompile(`mc\.yandex\.(?:ru|com)/watch/(\d{5,12})`), // Yandex.Metrika's pixel
		regexp.MustCompile(`\bym\(\s*(\d{5,12})\s*,\s*["']init`),      // Yandex.Metrika's counter
	}
	iconLinkRe = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	relIconRe  = regexp.MustCompile(`(?i)\brel\s*=\s*["']?(?:shortcut\s+)?icon\b`)
	hrefRe     = regexp.MustCompile(`(?i)\bhref\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>]+))`)
)

// TrackingIDs are the analytics and advertising ids in a page: one
// owner's sites often share them, so a search for the id finds the
// others.
func TrackingIDs(page []byte) []string {
	seen := map[string]bool{}
	var out []string
	for i, re := range trackRes {
		for _, m := range re.FindAllSubmatch(page, -1) {
			id := string(m[0])
			if i >= 4 {
				id = "Yandex.Metrika " + string(m[1])
			}
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	sort.Strings(out)
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

// TrackingSearch is the PublicWWW search for an id (pages whose code has
// it).
func TrackingSearch(id string) string {
	q := strings.TrimPrefix(id, "Yandex.Metrika ")
	return "https://publicwww.com/websites/" + url.PathEscape(`"`+q+`"`) + "/"
}

// FaviconURL is the page's icon: its <link rel="icon">, else /favicon.ico.
func FaviconURL(page []byte, base *url.URL) string {
	for _, l := range iconLinkRe.FindAll(page, -1) {
		if !relIconRe.Match(l) {
			continue
		}
		if m := hrefRe.FindSubmatch(l); m != nil {
			h := string(m[1]) + string(m[2]) + string(m[3])
			if u, err := base.Parse(strings.TrimSpace(h)); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
				return u.String()
			}
		}
	}
	u := *base
	u.Path, u.RawQuery, u.Fragment = "/favicon.ico", "", ""
	return u.String()
}
