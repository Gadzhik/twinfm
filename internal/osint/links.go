package osint

import (
	"fmt"
	"net/url"
	"time"
)

// SunCalcURL shows the sun at a place and time: the direction of shadows
// in a photo tells whether its time and place can be right.
func SunCalcURL(lat, lon float64, t time.Time) string {
	u := fmt.Sprintf("https://www.suncalc.org/#/%.5f,%.5f,15", lat, lon)
	if !t.IsZero() {
		u += t.Format("/2006.01.02/15:04") + "/1/3"
	}
	return u
}

// AddressURL is OpenStreetMap's "query features" page for a position:
// the nearby objects and addresses, in the browser.
func AddressURL(lat, lon float64) string {
	return fmt.Sprintf("https://www.openstreetmap.org/query?lat=%.5f&lon=%.5f", lat, lon)
}

// MapURL shows a position on OpenStreetMap.
func MapURL(lat, lon float64) string {
	return fmt.Sprintf("https://www.openstreetmap.org/?mlat=%.6f&mlon=%.6f#map=16/%.6f/%.6f", lat, lon, lat, lon)
}

// PeakVisorURL shows the mountains seen from a position.
func PeakVisorURL(lat, lon float64) string {
	return fmt.Sprintf("https://peakvisor.com/panorama.html?lat=%.5f&lng=%.5f", lat, lon)
}

// OverpassTurboURL opens Overpass Turbo with a query, run at once.
func OverpassTurboURL(query string) string {
	return "https://overpass-turbo.eu/?Q=" + url.QueryEscape(query) + "&R"
}

// ShodanURL and CensysURL look a host up on the sites (signing in may be
// needed for more than a summary).
func ShodanURL(ip string) string { return "https://www.shodan.io/host/" + url.PathEscape(ip) }
func CensysURL(ip string) string { return "https://search.censys.io/hosts/" + url.PathEscape(ip) }
func CrtShURL(domain string) string {
	return "https://crt.sh/?q=" + url.QueryEscape("%."+domain)
}
