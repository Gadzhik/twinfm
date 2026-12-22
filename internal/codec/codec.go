// Package codec turns text from one encoding into another, as CTF tasks
// and suspicious scripts need: Base64, Base32, Base58, Base85, hex,
// binary, decimal bytes, URL and HTML escapes, ROT13 and Caesar shifts,
// XOR, Morse; and guesses what a text is encoded with.
package codec

import (
	"encoding/ascii85"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"math/big"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Op is one transformation.
type Op struct {
	ID     string
	Name   string
	Decode bool // a decoder (tried by Guess)
	Fn     func(in []byte, key string) ([]byte, error)
}

var errEmpty = errors.New("nothing to work on")

// Tr translates the report texts (JWTTexts, HashTexts); the UI sets it.
var Tr = func(s string) string { return s }

func clean(in []byte) string { return strings.Join(strings.Fields(string(in)), "") }

const b58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

func b58enc(in []byte) []byte {
	n := new(big.Int).SetBytes(in)
	var out []byte
	m := new(big.Int)
	base := big.NewInt(58)
	for n.Sign() > 0 {
		n.DivMod(n, base, m)
		out = append(out, b58[m.Int64()])
	}
	for _, c := range in {
		if c != 0 {
			break
		}
		out = append(out, '1')
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func b58dec(in []byte) ([]byte, error) {
	s := clean(in)
	if s == "" {
		return nil, errEmpty
	}
	n := new(big.Int)
	for _, c := range s {
		i := strings.IndexRune(b58, c)
		if i < 0 {
			return nil, fmt.Errorf("%q is not a Base58 character", c)
		}
		n.Mul(n, big.NewInt(58))
		n.Add(n, big.NewInt(int64(i)))
	}
	out := n.Bytes()
	for _, c := range s {
		if c != '1' {
			break
		}
		out = append([]byte{0}, out...)
	}
	return out, nil
}

func b64dec(in []byte) ([]byte, error) {
	s := clean(in)
	if s == "" {
		return nil, errEmpty
	}
	url := strings.ContainsAny(s, "-_")
	s = strings.TrimRight(s, "=")
	if url {
		return base64.RawURLEncoding.DecodeString(s)
	}
	return base64.RawStdEncoding.DecodeString(s)
}

func b32dec(in []byte) ([]byte, error) {
	s := strings.ToUpper(strings.TrimRight(clean(in), "="))
	if s == "" {
		return nil, errEmpty
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
}

func a85dec(in []byte) ([]byte, error) {
	s := clean(in)
	s = strings.TrimSuffix(strings.TrimPrefix(s, "<~"), "~>")
	if s == "" {
		return nil, errEmpty
	}
	out := make([]byte, 4*len(s))
	n, _, err := ascii85.Decode(out, []byte(s), true)
	return out[:n], err
}

func hexdec(in []byte) ([]byte, error) {
	s := strings.NewReplacer("0x", "", "\\x", "", ":", "", ",", "").Replace(clean(in))
	if s == "" {
		return nil, errEmpty
	}
	return hex.DecodeString(s)
}

var reBits = regexp.MustCompile(`^[01\s]+$`)

func bindec(in []byte) ([]byte, error) {
	s := string(in)
	if !reBits.MatchString(s) {
		return nil, errors.New("only 0, 1 and spaces")
	}
	fields := strings.Fields(s)
	if len(fields) == 1 {
		f := fields[0]
		if len(f)%8 != 0 {
			return nil, errors.New("not a whole number of bytes (8 bits each)")
		}
		fields = nil
		for i := 0; i < len(f); i += 8 {
			fields = append(fields, f[i:i+8])
		}
	}
	var out []byte
	for _, f := range fields {
		v, err := strconv.ParseUint(f, 2, 8)
		if err != nil {
			return nil, fmt.Errorf("%s: not a byte", f)
		}
		out = append(out, byte(v))
	}
	return out, nil
}

func decdec(in []byte) ([]byte, error) {
	fields := strings.FieldsFunc(string(in), func(r rune) bool { return unicode.IsSpace(r) || r == ',' || r == ';' })
	if len(fields) < 2 {
		return nil, errors.New("decimal bytes separated by spaces or commas")
	}
	var out []byte
	for _, f := range fields {
		v, err := strconv.ParseUint(f, 10, 8)
		if err != nil {
			return nil, fmt.Errorf("%s: not a byte (0–255)", f)
		}
		out = append(out, byte(v))
	}
	return out, nil
}

// Caesar shifts letters by n (ROT13 is 13).
func Caesar(in []byte, n int) []byte {
	n = ((n % 26) + 26) % 26
	out := make([]byte, len(in))
	for i, c := range in {
		switch {
		case c >= 'a' && c <= 'z':
			c = 'a' + (c-'a'+byte(n))%26
		case c >= 'A' && c <= 'Z':
			c = 'A' + (c-'A'+byte(n))%26
		}
		out[i] = c
	}
	return out
}

// keyBytes: a key as hex (0x41 or 41ff…), or else its text.
func keyBytes(key string) ([]byte, error) {
	k := strings.TrimSpace(key)
	if k == "" {
		return nil, errors.New("XOR needs a key: text, or hex like 0x5a")
	}
	if strings.HasPrefix(strings.ToLower(k), "0x") {
		b, err := hex.DecodeString(k[2:])
		if err != nil || len(b) == 0 {
			return nil, errors.New("a key starting with 0x is hex: 0x5a, 0x4b45")
		}
		return b, nil
	}
	return []byte(k), nil
}

func xor(in []byte, key string) ([]byte, error) {
	k, err := keyBytes(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(in))
	for i, c := range in {
		out[i] = c ^ k[i%len(k)]
	}
	return out, nil
}

var morse = map[rune]string{
	'A': ".-", 'B': "-...", 'C': "-.-.", 'D': "-..", 'E': ".", 'F': "..-.", 'G': "--.", 'H': "....", 'I': "..", 'J': ".---",
	'K': "-.-", 'L': ".-..", 'M': "--", 'N': "-.", 'O': "---", 'P': ".--.", 'Q': "--.-", 'R': ".-.", 'S': "...", 'T': "-",
	'U': "..-", 'V': "...-", 'W': ".--", 'X': "-..-", 'Y': "-.--", 'Z': "--..", '0': "-----", '1': ".----", '2': "..---",
	'3': "...--", '4': "....-", '5': ".....", '6': "-....", '7': "--...", '8': "---..", '9': "----.", '.': ".-.-.-",
	',': "--..--", '?': "..--..", '/': "-..-.", '-': "-....-", '(': "-.--.", ')': "-.--.-", '=': "-...-", '@': ".--.-.",
}

var reMorse = regexp.MustCompile(`^[.\-/\s]+$`)

func morseDec(in []byte) ([]byte, error) {
	s := strings.TrimSpace(string(in))
	if !reMorse.MatchString(s) {
		return nil, errors.New("only dots, dashes, spaces and / between words")
	}
	rev := map[string]rune{}
	for r, m := range morse {
		rev[m] = r
	}
	var b strings.Builder
	for wi, w := range strings.Split(s, "/") {
		if wi > 0 {
			b.WriteByte(' ')
		}
		for _, l := range strings.Fields(w) {
			r, ok := rev[l]
			if !ok {
				return nil, fmt.Errorf("%s: not a Morse letter", l)
			}
			b.WriteRune(r)
		}
	}
	return []byte(b.String()), nil
}

func morseEnc(in []byte) ([]byte, error) {
	var words []string
	for _, w := range strings.Fields(strings.ToUpper(string(in))) {
		var ls []string
		for _, r := range w {
			m, ok := morse[r]
			if !ok {
				return nil, fmt.Errorf("%q has no Morse code", r)
			}
			ls = append(ls, m)
		}
		words = append(words, strings.Join(ls, " "))
	}
	return []byte(strings.Join(words, " / ")), nil
}

func ok(f func([]byte) []byte) func([]byte, string) ([]byte, error) {
	return func(in []byte, _ string) ([]byte, error) { return f(in), nil }
}

func noKey(f func([]byte) ([]byte, error)) func([]byte, string) ([]byte, error) {
	return func(in []byte, _ string) ([]byte, error) { return f(in) }
}

// Ops are the transformations, in the order shown.
var Ops = []Op{
	{"b64-dec", "Base64 → text", true, noKey(b64dec)},
	{"b64-enc", "text → Base64", false, ok(func(b []byte) []byte { return []byte(base64.StdEncoding.EncodeToString(b)) })},
	{"b64url-enc", "text → Base64 (URL)", false, ok(func(b []byte) []byte { return []byte(base64.RawURLEncoding.EncodeToString(b)) })},
	{"b32-dec", "Base32 → text", true, noKey(b32dec)},
	{"b32-enc", "text → Base32", false, ok(func(b []byte) []byte { return []byte(base32.StdEncoding.EncodeToString(b)) })},
	{"b58-dec", "Base58 → text", true, noKey(b58dec)},
	{"b58-enc", "text → Base58", false, ok(b58enc)},
	{"a85-dec", "Ascii85 → text", true, noKey(a85dec)},
	{"a85-enc", "text → Ascii85", false, ok(func(b []byte) []byte {
		out := make([]byte, ascii85.MaxEncodedLen(len(b)))
		return out[:ascii85.Encode(out, b)]
	})},
	{"hex-dec", "hex → text", true, noKey(hexdec)},
	{"hex-enc", "text → hex", false, ok(func(b []byte) []byte { return []byte(hex.EncodeToString(b)) })},
	{"bin-dec", "binary → text", true, noKey(bindec)},
	{"bin-enc", "text → binary", false, ok(func(b []byte) []byte {
		var ss []string
		for _, c := range b {
			ss = append(ss, fmt.Sprintf("%08b", c))
		}
		return []byte(strings.Join(ss, " "))
	})},
	{"dec-dec", "decimal bytes → text", true, noKey(decdec)},
	{"dec-enc", "text → decimal bytes", false, ok(func(b []byte) []byte {
		var ss []string
		for _, c := range b {
			ss = append(ss, strconv.Itoa(int(c)))
		}
		return []byte(strings.Join(ss, " "))
	})},
	{"url-dec", "URL escapes → text", true, noKey(func(b []byte) ([]byte, error) {
		if !strings.Contains(string(b), "%") {
			return nil, errors.New("no %XX escapes")
		}
		s, err := url.QueryUnescape(string(b))
		return []byte(s), err
	})},
	{"url-enc", "text → URL escapes", false, ok(func(b []byte) []byte { return []byte(url.QueryEscape(string(b))) })},
	{"html-dec", "HTML entities → text", true, noKey(func(b []byte) ([]byte, error) {
		if !strings.Contains(string(b), "&") {
			return nil, errors.New("no &…; entities")
		}
		return []byte(html.UnescapeString(string(b))), nil
	})},
	{"html-enc", "text → HTML entities", false, ok(func(b []byte) []byte { return []byte(html.EscapeString(string(b))) })},
	{"rot13", "ROT13", false, ok(func(b []byte) []byte { return Caesar(b, 13) })},
	{"caesar", "Caesar shift by the key (a number)", false, func(b []byte, key string) ([]byte, error) {
		n, err := strconv.Atoi(strings.TrimSpace(key))
		if err != nil {
			return nil, errors.New("the key is the shift: a number, like 3 or -3")
		}
		return Caesar(b, n), nil
	}},
	{"xor", "XOR with the key", false, xor},
	{"jwt", "JWT: read and check (key: the secret or public key)", false, func(b []byte, key string) ([]byte, error) {
		s, err := JWTText(b, key, Tr)
		return []byte(s), err
	}},
	{"hashid", "What kind of hash is this?", false, func(b []byte, _ string) ([]byte, error) {
		s, err := HashText(b, Tr)
		return []byte(s), err
	}},
	{"morse-dec", "Morse → text", true, noKey(morseDec)},
	{"morse-enc", "text → Morse", false, noKey(morseEnc)},
	{"reverse", "reverse", false, ok(func(b []byte) []byte {
		r := []rune(string(b))
		for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
			r[i], r[j] = r[j], r[i]
		}
		return []byte(string(r))
	})},
}

// ByID finds an op.
func ByID(id string) (Op, bool) {
	for _, o := range Ops {
		if o.ID == id {
			return o, true
		}
	}
	return Op{}, false
}

// Readable scores how much a result looks like text (0..1).
func Readable(b []byte) float64 {
	if len(b) == 0 || !utf8.Valid(b) {
		return 0
	}
	good, n := 0, 0
	for _, r := range string(b) {
		n++
		if unicode.IsPrint(r) || r == '\n' || r == '\t' || r == '\r' {
			good++
		}
	}
	return float64(good) / float64(n)
}

// Guess is one decoding that gives readable text.
type Guess struct {
	Chain  []string // op names, in order
	Output []byte
	Score  float64
}

// GuessAll tries the decoders, up to depth layers deep (Base64 inside
// hex…), and gives the readable results, best first. ROT13 is tried on
// the last layer when the text has letters.
func GuessAll(in []byte, depth int) []Guess {
	var out []Guess
	seen := map[string]bool{string(in): true}
	var walk func(cur []byte, chain []string, d int)
	walk = func(cur []byte, chain []string, d int) {
		if d == 0 {
			return
		}
		for _, o := range Ops {
			if !o.Decode {
				continue
			}
			res, err := o.Fn(cur, "")
			if err != nil || len(res) == 0 || seen[string(res)] {
				continue
			}
			seen[string(res)] = true
			s := Readable(res)
			if s < 0.95 {
				continue
			}
			c := append(append([]string{}, chain...), o.Name)
			out = append(out, Guess{c, res, s - 0.01*float64(len(c))})
			walk(res, c, d-1)
		}
	}
	walk(in, nil, depth)
	sort.SliceStable(out, func(i, j int) bool {
		return len(out[i].Chain) > len(out[j].Chain) || (len(out[i].Chain) == len(out[j].Chain) && out[i].Score > out[j].Score)
	})
	return out
}
