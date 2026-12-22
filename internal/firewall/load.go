package firewall

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
)

// ErrUnsupported: this system has no nftables.
var ErrUnsupported = errors.New("nftables is the firewall of Linux")

// Kind of a rule file.
const (
	KindJSON     = "JSON of nft -j list ruleset"
	KindNft      = "nftables rules"
	KindIptables = "iptables-save rules"
	KindLive     = "the rules of this computer"
)

// Loaded is a ruleset and where it came from.
type Loaded struct {
	Rules *Ruleset
	Kind  string
	Notes []string // English notes on what could not be read
}

// IsIptablesSave tells iptables-save text by its tables and COMMIT.
func IsIptablesSave(b []byte) bool {
	s := string(b)
	return strings.Contains(s, "\nCOMMIT") && (strings.HasPrefix(strings.TrimSpace(s), "*") || strings.Contains(s, "\n*filter") || strings.Contains(s, "\n*nat") || strings.Contains(s, "iptables-save"))
}

// File reads a rule file: nft JSON is read as it is; nftables or
// iptables-save text is loaded into a private network namespace
// (Linux), never into the computer's own rules.
func File(ctx context.Context, path string) (*Loaded, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if t := bytes.TrimSpace(b); len(t) > 0 && t[0] == '{' {
		rs, err := ParseJSON(b)
		if err != nil {
			return nil, err
		}
		return &Loaded{Rules: rs, Kind: KindJSON}, nil
	}
	if IsIptablesSave(b) {
		v6 := bytes.Contains(b, []byte("ip6tables-save"))
		js, err := private(ctx, path, true, v6)
		if err != nil && !v6 {
			if js2, err2 := private(ctx, path, true, true); err2 == nil {
				js, err, v6 = js2, nil, true
			}
		}
		if err != nil {
			return nil, err
		}
		rs, err := ParseJSON(js)
		if err != nil {
			return nil, err
		}
		fam := "ip"
		if v6 {
			fam = "ip6"
		}
		rs.AttachIptables(fam, string(b))
		rs.Only = fam
		return &Loaded{Rules: rs, Kind: KindIptables}, nil
	}
	js, err := private(ctx, path, false, false)
	if err != nil {
		return nil, err
	}
	rs, err := ParseJSON(js)
	if err != nil {
		return nil, err
	}
	return &Loaded{Rules: rs, Kind: KindNft}, nil
}

const sep = "@@TWINFM-SEPARATOR@@"

// LiveScript reads the computer's rules; it only lists, never changes.
var LiveScript = "nft -j list ruleset; echo " + sep + "; iptables-save 2>/dev/null; echo " + sep + "; ip6tables-save 2>/dev/null; echo " + sep + "; iptables -V 2>/dev/null"

// Live reads the rules of this computer; reading them needs root, so
// asAdmin runs the reading as root (through the system's password
// dialog).
func Live(ctx context.Context, asAdmin func(ctx context.Context, script string) ([]byte, error)) (*Loaded, error) {
	out, err := asAdmin(ctx, LiveScript)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(string(out), sep+"\n")
	if len(parts) < 4 {
		return nil, errors.New("the rules could not be read: " + strings.TrimSpace(string(out)))
	}
	l := &Loaded{Kind: KindLive}
	js := strings.TrimSpace(parts[0])
	if js == "" {
		js = `{"nftables": []}`
	}
	rs, err := ParseJSON([]byte(js))
	if err != nil {
		return nil, err
	}
	rs.AttachIptables("ip", parts[1])
	rs.AttachIptables("ip6", parts[2])
	if strings.Contains(parts[3], "legacy") {
		l.Notes = append(l.Notes, "legacy")
	}
	l.Rules = rs
	return l, nil
}
