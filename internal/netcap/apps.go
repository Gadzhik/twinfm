package netcap

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func isClientHello(b []byte) bool {
	return len(b) >= 6 && b[0] == 0x16 && b[1] == 3 && b[5] == 1
}

var methods = []string{"GET ", "POST ", "PUT ", "HEAD ", "DELETE ", "OPTIONS ", "PATCH ", "CONNECT ", "TRACE "}

func isHTTPRequest(b []byte) bool {
	for _, m := range methods {
		if bytes.HasPrefix(b, []byte(m)) {
			return true
		}
	}
	return false
}

func u16(b []byte) int { return int(b[0])<<8 | int(b[1]) }

// clientHello reads the server name and the ALPN protocols of a TLS
// client hello (RFC 8446 4.1.2, RFC 6066 3, RFC 7301).
func clientHello(b []byte) (string, []string, bool) {
	var hs []byte
	for len(b) >= 5 && b[0] == 0x16 {
		n := u16(b[3:])
		if 5+n > len(b) {
			hs = append(hs, b[5:]...)
			break
		}
		hs = append(hs, b[5:5+n]...)
		b = b[5+n:]
		if len(hs) >= 4 && len(hs) >= 4+(int(hs[1])<<16|u16(hs[2:])) {
			break
		}
	}
	if len(hs) < 4 || hs[0] != 1 {
		return "", nil, false
	}
	p := hs[4:]
	if l := int(hs[1])<<16 | u16(hs[2:]); len(p) > l {
		p = p[:l]
	}
	skip := func(n int) bool {
		if len(p) < n {
			return false
		}
		p = p[n:]
		return true
	}
	if !skip(34) || len(p) < 1 || !skip(1+int(p[0])) || len(p) < 2 || !skip(2+u16(p)) || len(p) < 1 || !skip(1+int(p[0])) {
		return "", nil, false
	}
	if len(p) < 2 {
		return "", nil, true // no extensions
	}
	if el := u16(p); len(p)-2 > el {
		p = p[2 : 2+el]
	} else {
		p = p[2:]
	}
	var sni string
	var alpn []string
	for len(p) >= 4 {
		typ, n := u16(p), u16(p[2:])
		if 4+n > len(p) {
			break
		}
		d := p[4 : 4+n]
		switch typ {
		case 0:
			if len(d) >= 5 && d[2] == 0 {
				if nl := u16(d[3:]); 5+nl <= len(d) {
					sni = string(d[5 : 5+nl])
				}
			}
		case 16:
			if len(d) >= 2 {
				l := d[2:]
				for len(l) >= 1 && 1+int(l[0]) <= len(l) {
					alpn = append(alpn, string(l[1:1+int(l[0])]))
					l = l[1+int(l[0]):]
				}
			}
		}
		p = p[4+n:]
	}
	return sni, alpn, true
}

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func parseHTTP(cv *Conv, cli, srv []byte, cm, sm []mark) ([]*HTTPObject, []Credential) {
	var objs []*HTTPObject
	var creds []Credential
	var reqs []*http.Request
	cr := &countReader{r: bytes.NewReader(cli)}
	br := bufio.NewReader(cr)
	for {
		start := cr.n - int64(br.Buffered())
		req, err := http.ReadRequest(br)
		if err != nil {
			break
		}
		body, _ := io.ReadAll(io.LimitReader(req.Body, bodyLimit))
		req.Body.Close()
		t := timeAt(cm, start)
		o := &HTTPObject{Time: t, Client: cv.A, Server: cv.B, Method: req.Method, Host: req.Host, URI: req.RequestURI, UserAgent: req.UserAgent(), Conv: cv.Index}
		if u, p, ok := req.BasicAuth(); ok {
			creds = append(creds, Credential{t, "HTTP Basic", cv.A, cv.B, u, p, cv.Index})
		}
		if strings.HasPrefix(req.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
			if c, ok := formCred(body); ok {
				c.Time, c.Client, c.Server, c.Conv = t, cv.A, cv.B, cv.Index
				creds = append(creds, c)
			}
		}
		objs = append(objs, o)
		reqs = append(reqs, req)
	}
	sbr := bufio.NewReader(bytes.NewReader(srv))
	for i, req := range reqs {
		var resp *http.Response
		var err error
		for {
			resp, err = http.ReadResponse(sbr, req)
			if err != nil || resp.StatusCode != http.StatusContinue {
				break
			}
		}
		if err != nil {
			break
		}
		o := objs[i]
		o.Status, o.ContentType = resp.StatusCode, resp.Header.Get("Content-Type")
		body, _ := io.ReadAll(io.LimitReader(resp.Body, bodyLimit))
		resp.Body.Close()
		o.Body, o.Encoding = decode(body, resp.Header.Get("Content-Encoding"))
	}
	return objs, creds
}

func decode(b []byte, enc string) ([]byte, string) {
	var r io.Reader
	var err error
	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "", "identity":
		return b, ""
	case "gzip", "x-gzip":
		r, err = gzip.NewReader(bytes.NewReader(b))
	case "deflate":
		// "deflate" is zlib by the standard, raw deflate by some servers
		if r, err = zlib.NewReader(bytes.NewReader(b)); err != nil {
			r, err = flate.NewReader(bytes.NewReader(b)), nil
		}
	default:
		return b, enc
	}
	if err != nil {
		return b, enc
	}
	out, err := io.ReadAll(io.LimitReader(r, bodyLimit))
	if err != nil && len(out) == 0 {
		return b, enc
	}
	return out, ""
}

// formCred finds a password field in a submitted form.
func formCred(body []byte) (Credential, bool) {
	v, err := url.ParseQuery(string(body))
	if err != nil {
		return Credential{}, false
	}
	var c Credential
	for k, vs := range v {
		lk := strings.ToLower(k)
		switch {
		case strings.Contains(lk, "pass") || lk == "pwd" || lk == "pw":
			c.Secret = vs[0]
		case lk == "user" || lk == "username" || lk == "login" || lk == "email" || lk == "user_name" || lk == "uname" || lk == "log":
			c.User = vs[0]
		}
	}
	c.Proto = "HTTP form"
	return c, c.Secret != ""
}

// lineCreds reads the logins of the line protocols: FTP, POP3, IMAP, SMTP.
func lineCreds(cv *Conv, cli []byte) ([]Credential, string) {
	if len(cli) == 0 || bytes.IndexByte(cli, 0) >= 0 && !bytes.Contains(cli, []byte("AUTH")) {
		return nil, ""
	}
	proto := ""
	switch cv.B.Port() {
	case 21:
		proto = "FTP"
	case 110:
		proto = "POP3"
	case 143:
		proto = "IMAP"
	case 25, 587, 2525:
		proto = "SMTP"
	}
	lines := strings.Split(strings.ReplaceAll(string(cli), "\r\n", "\n"), "\n")
	var out []Credential
	t := cv.First
	add := func(p, u, s string) {
		if p == "" {
			p = "FTP/POP3"
		}
		out = append(out, Credential{t, p, cv.A, cv.B, u, s, cv.Index})
	}
	user := ""
	for i := 0; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		f := strings.Fields(l)
		if len(f) == 0 {
			continue
		}
		cmd := strings.ToUpper(f[0])
		switch {
		case cmd == "USER" && len(f) >= 2 && proto != "IMAP" && proto != "SMTP":
			user = strings.TrimSpace(l[5:])
		case cmd == "PASS" && len(f) >= 2 && proto != "IMAP" && proto != "SMTP":
			add(proto, user, strings.TrimSpace(l[5:]))
		case len(f) >= 4 && strings.ToUpper(f[1]) == "LOGIN" && (proto == "IMAP" || proto == ""):
			add("IMAP", unquote(f[2]), unquote(strings.Join(f[3:], " ")))
		case cmd == "AUTH" || len(f) >= 3 && strings.ToUpper(f[1]) == "AUTHENTICATE":
			args := f[1:]
			if cmd != "AUTH" {
				args = f[2:]
			}
			mech := strings.ToUpper(args[0])
			p := proto
			if p == "" {
				p = "SMTP"
				if cmd != "AUTH" {
					p = "IMAP"
				}
			}
			next := func() string {
				if i+1 < len(lines) {
					i++
					return strings.TrimSpace(lines[i])
				}
				return ""
			}
			switch mech {
			case "PLAIN":
				b := ""
				if len(args) >= 2 {
					b = args[1]
				} else {
					b = next()
				}
				if d, err := base64.StdEncoding.DecodeString(b); err == nil {
					if parts := strings.Split(string(d), "\x00"); len(parts) == 3 {
						add(p, parts[1], parts[2])
					}
				}
			case "LOGIN":
				ub := ""
				if len(args) >= 2 {
					ub = args[1]
				} else {
					ub = next()
				}
				u, e1 := base64.StdEncoding.DecodeString(ub)
				pw, e2 := base64.StdEncoding.DecodeString(next())
				if e1 == nil && e2 == nil {
					add(p, string(u), string(pw))
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, ""
	}
	return out, out[0].Proto
}

func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strings.ReplaceAll(s[1:len(s)-1], `\"`, `"`)
	}
	return s
}
