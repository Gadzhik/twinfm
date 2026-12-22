package osint

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"twinfm/internal/geo"
)

// AddressTitle heads the address section.
const AddressTitle = "Address (OpenStreetMap)"

// NominatimBase is OpenStreetMap's public Nominatim server. Its usage
// policy (https://operations.osmfoundation.org/policies/nominatim/):
// at most one request a second, an identifying User-Agent, results
// cached, the data credited; and the server must be switchable without
// an update of the program, so the settings can name another one.
const NominatimBase = "https://nominatim.openstreetmap.org"

// nominatimAgent says who asks, as the policy wants.
const nominatimAgent = "TwinFM file manager (+https://github.com/Gadzhik/twinfm)"

var (
	nominatimMu   sync.Mutex
	nominatimLast time.Time
	nominatimGap  = time.Second
)

// nominatimReply is what Nominatim's reverse answers (format=jsonv2).
type nominatimReply struct {
	Error       string            `json:"error"`
	Licence     string            `json:"licence"`
	Lat         string            `json:"lat"`
	Lon         string            `json:"lon"`
	Category    string            `json:"category"`
	Type        string            `json:"type"`
	Name        string            `json:"name"`
	DisplayName string            `json:"display_name"`
	Address     map[string]string `json:"address"`
}

// AddressSection asks a Nominatim server what is at a position: the
// address and the object there. base is the server ("" Nominatim's own);
// lang the language of the names ("ru", "en"); cache a folder where the
// answers are kept, so the same position is asked once ("" none).
func AddressSection(ctx context.Context, base string, lat, lon float64, lang, cache string) Section {
	if base == "" {
		base = NominatimBase
	}
	host := base
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		host = u.Host
	}
	sec := Section{Title: AddressTitle, Source: host + ", data © OpenStreetMap contributors, ODbL 1.0 (openstreetmap.org/copyright)"}
	add := func(f string, a ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, a...)) }
	q := url.Values{"format": {"jsonv2"}, "lat": {fmt.Sprintf("%.6f", lat)}, "lon": {fmt.Sprintf("%.6f", lon)}, "zoom": {"18"}, "addressdetails": {"1"}}
	if lang != "" {
		q.Set("accept-language", lang)
	}
	u := strings.TrimRight(base, "/") + "/reverse?" + q.Encode()
	body, err := cachedGet(ctx, u, cache)
	if err != nil {
		add("the address service did not answer: %v", err)
		return sec
	}
	var r nominatimReply
	if err := json.Unmarshal(body, &r); err != nil {
		add("the address service's answer was not understood: %v", err)
		return sec
	}
	if r.Error != "" || r.DisplayName == "" {
		add("no address here (%s): at sea or away from mapped places", strings.TrimSpace(r.Error))
		return sec
	}
	add("address: %s", r.DisplayName)
	if r.Name != "" {
		add("the object there: %s (%s, %s)", r.Name, r.Category, r.Type)
	} else if r.Category != "" {
		add("the object there: %s, %s", r.Category, r.Type)
	}
	var olat, olon float64
	if _, err := fmt.Sscan(r.Lat, &olat); err == nil {
		if _, err := fmt.Sscan(r.Lon, &olon); err == nil {
			d := geo.Distance(lat, lon, olat, olon) * 1000
			if d >= 1 {
				add("the object's point is %.0f m from the photo's position, to the %s", d, compass(geo.Bearing(lat, lon, olat, olon)))
			}
		}
	}
	add("an address is the nearest mapped one: the photo may have been taken from the street, a window or across the water")
	return sec
}

// cachedGet gets u, at most once a second over all calls, and keeps the
// answer in cache (a folder; "" keeps nothing).
func cachedGet(ctx context.Context, u, cache string) ([]byte, error) {
	var file string
	if cache != "" {
		sum := sha256.Sum256([]byte(u))
		file = filepath.Join(cache, hex.EncodeToString(sum[:12])+".json")
		if b, err := os.ReadFile(file); err == nil {
			return b, nil
		}
	}
	nominatimMu.Lock()
	if wait := nominatimGap - time.Since(nominatimLast); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			nominatimMu.Unlock()
			return nil, ctx.Err()
		}
	}
	nominatimLast = time.Now()
	nominatimMu.Unlock()
	// the gap counts from the end of this answer too: a slow answer does
	// not bring the next question closer than the gap to the server
	defer func() {
		nominatimMu.Lock()
		nominatimLast = time.Now()
		nominatimMu.Unlock()
	}()
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", nominatimAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if file != "" && os.MkdirAll(cache, 0o700) == nil {
		os.WriteFile(file, b, 0o600)
	}
	return b, nil
}
