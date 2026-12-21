package verify

import (
	"os"
	"strings"
)

// Origin is where a file was downloaded from, as Windows records it (the
// "Mark of the Web"): the Zone.Identifier stream's HostUrl and
// ReferrerUrl.
func Origin(p string) (url, referrer string) {
	b, err := os.ReadFile(p + ":Zone.Identifier")
	if err != nil {
		return "", ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok {
			continue
		}
		switch strings.ToLower(k) {
		case "hosturl":
			url = v
		case "referrerurl":
			referrer = v
		}
	}
	return url, referrer
}
