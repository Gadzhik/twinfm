package firewall

import "testing"

func TestDenied(t *testing.T) {
	// as the GitHub runner (Ubuntu 24.04) answers in a namespace without rights
	for _, m := range []string{
		"netlink: Error: cache initialization failed: Operation not permitted",
		"iptables-restore v1.8.10 (nf_tables): Could not fetch rule set generation id: Permission denied (you must be root)",
	} {
		if !denied(m) {
			t.Error(m)
		}
	}
	if denied("/tmp/r.nft:3:9-12: Error: syntax error, unexpected junk") {
		t.Error("a mistake in the file taken for a refusal")
	}
}
