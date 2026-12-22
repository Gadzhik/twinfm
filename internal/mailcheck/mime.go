package mailcheck

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"

	"twinfm/internal/maldoc"
)

const maxParts = 500

func textprotoHeader(h mail.Header) textproto.MIMEHeader { return textproto.MIMEHeader(h) }

// walk reads one MIME part: its text, its parts, its attachments.
func (r *Report) walk(h textproto.MIMEHeader, body []byte, where string, depth int) {
	if depth > 10 || len(r.Attachments)+len(r.html) > maxParts {
		return
	}
	ct, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil {
		ct, params = "text/plain", map[string]string{}
	}
	data := decodeCTE(body, h.Get("Content-Transfer-Encoding"))
	disp, dparams, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	name := decodeHeader(dparams["filename"])
	if name == "" {
		name = decodeHeader(params["name"])
	}
	switch {
	case strings.HasPrefix(ct, "multipart/"):
		mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for n := 0; n < maxParts; n++ {
			p, err := mr.NextRawPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(io.LimitReader(p, MaxSize))
			r.walk(p.Header, b, where, depth+1)
		}
	case ct == "message/rfc822" || ct == "message/global":
		m, err := mail.ReadMessage(bytes.NewReader(data))
		if err != nil {
			return
		}
		inner := decodeHeader(m.Header.Get("Subject"))
		if inner == "" {
			inner = "attached message"
		}
		if where != "" {
			inner = where + " › " + inner
		}
		r.add(maldoc.Info, inner, "", "a message attached to this one: its attachments are read too")
		b, _ := io.ReadAll(io.LimitReader(m.Body, MaxSize))
		r.walk(textproto.MIMEHeader(m.Header), b, inner, depth+1)
	case disp == "attachment" || name != "":
		r.attach(name, ct, data, where)
	case ct == "text/html":
		s := decodeText(data, params["charset"])
		r.html = append(r.html, s)
		if r.Text == "" {
			r.Text = htmlText(s)
		}
	case ct == "text/plain" || ct == "":
		s := decodeText(data, params["charset"])
		if where == "" && (r.Text == "" || len(r.html) > 0 && r.Text == htmlText(r.html[0])) {
			r.Text = s
		}
		r.textLinks(s)
	default:
		if len(data) > 0 && !strings.HasPrefix(ct, "image/") {
			r.attach("", ct, data, where)
		}
	}
}

func decodeCTE(b []byte, cte string) []byte {
	switch strings.ToLower(strings.TrimSpace(cte)) {
	case "base64":
		clean := bytes.Map(func(c rune) rune {
			if c == '\r' || c == '\n' || c == ' ' || c == '\t' {
				return -1
			}
			return c
		}, b)
		out := make([]byte, base64.StdEncoding.DecodedLen(len(clean)))
		n, err := base64.StdEncoding.Decode(out, clean)
		if err != nil {
			// tolerate a missing or broken end
			n2, err2 := base64.RawStdEncoding.Decode(out, bytes.TrimRight(clean, "="))
			if err2 == nil {
				return out[:n2]
			}
		}
		return out[:n]
	case "quoted-printable":
		out, _ := io.ReadAll(quotedprintable.NewReader(bufio.NewReader(bytes.NewReader(b))))
		return out
	}
	return b
}
