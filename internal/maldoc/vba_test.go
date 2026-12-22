package maldoc

import (
	"encoding/hex"
	"strings"
	"testing"
)

// MS-OVBA 3.2: the specification's own examples.
func TestDecompress(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"01 19 B0 00 61 62 63 64 65 66 67 68 00 69 6A 6B 6C 6D 6E 6F 70 00 71 72 73 74 75 76 2E", "abcdefghijklmnopqrstuv."},
		{"01 2F B0 00 23 61 61 61 62 63 64 65 82 66 00 70 61 67 68 69 6A 01 38 08 61 6B 6C 00 20 6D 6E 6F 70 06 71 02 70 04 00 72 73 74 75 76 10 77 78 79 7A 00 2C",
			"#aaabcdefaaaaghijaaaaaklaaamnopqaaaaaaaaaaaarstuvwxyzaaa"},
		{"01 03 B0 02 61 45 00", strings.Repeat("a", 73)},
	} {
		in, err := hex.DecodeString(strings.ReplaceAll(c.in, " ", ""))
		if err != nil {
			t.Fatal(err)
		}
		got, err := decompress(in)
		if err != nil || string(got) != c.want {
			t.Errorf("%v %q, want %q", err, got, c.want)
		}
	}
	if _, err := decompress([]byte{2, 0, 0}); err == nil {
		t.Error("no signature accepted")
	}
}
