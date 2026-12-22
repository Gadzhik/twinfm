package codec

import (
	"os/exec"
	"strings"
	"testing"
)

func run(t *testing.T, id, in, key string) string {
	t.Helper()
	o, ok := ByID(id)
	if !ok {
		t.Fatalf("no op %s", id)
	}
	out, err := o.Fn([]byte(in), key)
	if err != nil {
		t.Fatalf("%s(%q): %v", id, in, err)
	}
	return string(out)
}

// the system's tools as the independent other side
func tool(t *testing.T, in string, name string, args ...string) string {
	t.Helper()
	c := exec.Command(name, args...)
	c.Stdin = strings.NewReader(in)
	out, err := c.Output()
	if err != nil {
		t.Skipf("%s: %v", name, err)
	}
	return strings.TrimSpace(string(out))
}

const msg = "flag{tw1nfm-ctf} ✓"

func TestAgainstTools(t *testing.T) {
	if got, want := run(t, "b64-enc", msg, ""), tool(t, msg, "base64", "-w0"); got != want {
		t.Errorf("base64 %q vs %q", got, want)
	}
	if got, want := run(t, "b32-enc", msg, ""), tool(t, msg, "base32", "-w0"); got != want {
		t.Errorf("base32 %q vs %q", got, want)
	}
	if got, want := run(t, "b64url-enc", msg+"??>>", ""), strings.TrimRight(tool(t, msg+"??>>", "basenc", "--base64url", "-w0"), "="); got != want {
		t.Errorf("base64url %q vs %q", got, want)
	}
	if got, want := run(t, "bin-enc", "Hi", ""), tool(t, "Hi", "basenc", "--base2msbf", "-w0"); strings.ReplaceAll(got, " ", "") != want {
		t.Errorf("binary %q vs %q", got, want)
	}
	if got, want := run(t, "a85-enc", msg, ""), tool(t, msg, "python3", "-I", "-c", "import base64,sys;print(base64.a85encode(sys.stdin.buffer.read()).decode())"); got != want {
		t.Errorf("ascii85 %q vs %q", got, want)
	}
	if got, want := run(t, "url-enc", "a b&c=d/é", ""), tool(t, "a b&c=d/é", "python3", "-I", "-c", "import urllib.parse,sys;print(urllib.parse.quote_plus(sys.stdin.buffer.read()))"); got != want {
		t.Errorf("url %q vs %q", got, want)
	}
	if got, want := run(t, "rot13", "Hello, World", ""), tool(t, "Hello, World", "tr", "A-Za-z", "N-ZA-Mn-za-m"); got != want {
		t.Errorf("rot13 %q vs %q", got, want)
	}
}

func TestRoundTrips(t *testing.T) {
	for _, p := range [][2]string{{"b64-enc", "b64-dec"}, {"b64url-enc", "b64-dec"}, {"b32-enc", "b32-dec"}, {"b58-enc", "b58-dec"}, {"a85-enc", "a85-dec"},
		{"hex-enc", "hex-dec"}, {"bin-enc", "bin-dec"}, {"dec-enc", "dec-dec"}, {"url-enc", "url-dec"}, {"html-enc", "html-dec"}} {
		in := msg + " <&\"'>"
		if got := run(t, p[1], run(t, p[0], in, ""), ""); got != in {
			t.Errorf("%s/%s: %q", p[0], p[1], got)
		}
	}
	if got := run(t, "morse-dec", run(t, "morse-enc", "SOS help 42", ""), ""); got != "SOS HELP 42" {
		t.Errorf("morse %q", got)
	}
	if got := run(t, "morse-enc", "SOS", ""); got != "... --- ..." {
		t.Errorf("%q", got)
	}
	// the Base58 example everybody quotes, and leading zero bytes
	if got := run(t, "b58-enc", "Hello World!", ""); got != "2NEpo7TZRRrLZSi2U" {
		t.Errorf("base58 %q", got)
	}
	if got := run(t, "b58-dec", "11"+run(t, "b58-enc", "x", ""), ""); got != "\x00\x00x" {
		t.Errorf("%q", got)
	}
	if got := run(t, "caesar", run(t, "caesar", "Attack at dawn", "3"), "-3"); got != "Attack at dawn" {
		t.Errorf("%q", got)
	}
	if got := run(t, "caesar", "abc xyz", "3"); got != "def abc" {
		t.Errorf("%q", got)
	}
	x := run(t, "xor", "secret", "0x5a")
	if x[0] != 's'^0x5a || run(t, "xor", x, "0x5a") != "secret" || run(t, "xor", run(t, "xor", "secret", "key"), "key") != "secret" {
		t.Error("xor")
	}
	if got := run(t, "hex-dec", "0x48 0x69", ""); got != "Hi" {
		t.Errorf("%q", got)
	}
	if got := run(t, "dec-dec", "72, 105", ""); got != "Hi" {
		t.Errorf("%q", got)
	}
	if got := run(t, "reverse", "abc✓", ""); got != "✓cba" {
		t.Errorf("%q", got)
	}
	if o, _ := ByID("xor"); func() bool { _, err := o.Fn([]byte("a"), "0xzz"); return err == nil }() {
		t.Error("bad hex key taken")
	}
}

// Base64 inside hex inside Base64 is peeled to the end.
func TestGuess(t *testing.T) {
	in := run(t, "b64-enc", run(t, "hex-enc", run(t, "b64-enc", "flag{layers}", ""), ""), "")
	gs := GuessAll([]byte(in), 4)
	found := false
	for _, g := range gs {
		if string(g.Output) == "flag{layers}" {
			found = true
			if strings.Join(g.Chain, " | ") != "Base64 → text | hex → text | Base64 → text" {
				t.Errorf("chain %q", g.Chain)
			}
		}
	}
	if !found {
		for _, g := range gs {
			t.Logf("%q %q", g.Chain, g.Output)
		}
		t.Error("not peeled")
	}
	if gs[0].Chain == nil || len(gs[0].Chain) < 3 {
		t.Errorf("deepest not first: %q", gs[0].Chain)
	}
}
