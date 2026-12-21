package osint

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"hash"
	"html"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

// Record is one source asked for a report: when, what, and the SHA-256
// of what came back, so that whoever keeps that answer can show later it
// is the same one.
type Record struct {
	At     time.Time     // when it was asked
	Took   time.Duration // until the answer was read
	Source string        // "GET https://…", "DNS MX example.com", "program whois example.com"
	Status string        // "200 OK", "3 answers", or why it failed
	Bytes  int64
	SHA256 string // hex; "" when nothing came back
}

// Log keeps the records of a report's lookups; it is safe to share.
type Log struct {
	mu   sync.Mutex
	recs []Record
}

// NewLog is an empty log.
func NewLog() *Log { return &Log{} }

// Add keeps a record.
func (l *Log) Add(r Record) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.recs = append(l.recs, r)
	l.mu.Unlock()
}

// Records are the records, the earliest first.
func (l *Log) Records() []Record {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	out := append([]Record(nil), l.recs...)
	l.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.Before(out[j].At)
		}
		return out[i].Source < out[j].Source
	})
	return out
}

type logKey struct{}

// WithLog makes the lookups made with ctx keep their records in l.
func WithLog(ctx context.Context, l *Log) context.Context {
	if l == nil {
		return ctx
	}
	return context.WithValue(ctx, logKey{}, l)
}

// LogOf is the log WithLog put in ctx, or nil.
func LogOf(ctx context.Context) *Log {
	l, _ := ctx.Value(logKey{}).(*Log)
	return l
}

// Note keeps a record of data that came back from source at at, when ctx
// has a log.
func Note(ctx context.Context, source string, at time.Time, data []byte, err error) {
	l := LogOf(ctx)
	if l == nil {
		return
	}
	r := Record{At: at, Took: time.Since(at), Source: source, Bytes: int64(len(data))}
	if err != nil {
		r.Status = err.Error()
	} else {
		r.Status = "answered"
	}
	if err == nil || len(data) > 0 {
		r.SHA256 = sum256(data)
	}
	l.Add(r)
}

func sum256(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// noteDNS keeps a DNS answer as its lines sorted, one per line.
func noteDNS(ctx context.Context, q, name string, at time.Time, answers []string, err error) {
	if LogOf(ctx) == nil {
		return
	}
	a := append([]string(nil), answers...)
	sort.Strings(a)
	var data []byte
	if len(a) > 0 {
		data = []byte(strings.Join(a, "\n") + "\n")
	}
	l := LogOf(ctx)
	r := Record{At: at, Took: time.Since(at), Source: "DNS " + q + " " + name, Bytes: int64(len(data))}
	if err != nil {
		r.Status = err.Error()
	} else {
		r.Status = fmt.Sprintf("%d answers", len(a))
		if len(a) == 1 {
			r.Status = "1 answer"
		}
		r.SHA256 = sum256(data)
	}
	l.Add(r)
}

// logTransport keeps a record of each HTTP answer whose request's context
// has a log: the SHA-256 is of the whole body as it came.
type logTransport struct{ base http.RoundTripper }

func (t logTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	l, at := LogOf(req.Context()), time.Now()
	resp, err := t.base.RoundTrip(req)
	if l == nil {
		return resp, err
	}
	src := req.Method + " " + req.URL.String()
	if err != nil {
		l.Add(Record{At: at, Took: time.Since(at), Source: src, Status: err.Error()})
		return resp, err
	}
	resp.Body = &hashBody{rc: resp.Body, h: sha256.New(), rec: Record{At: at, Source: src, Status: resp.Status}, log: l}
	return resp, nil
}

// hashBody hashes a body as it is read; Close reads what is left (up to
// 64 MB), so the hash is of the whole answer, and keeps the record.
type hashBody struct {
	rc   io.ReadCloser
	h    hash.Hash
	n    int64
	rec  Record
	log  *Log
	once sync.Once
}

func (b *hashBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	b.h.Write(p[:n])
	b.n += int64(n)
	if err == io.EOF {
		b.done()
	}
	return n, err
}

func (b *hashBody) Close() error {
	n, _ := io.Copy(b.h, io.LimitReader(b.rc, 64<<20))
	b.n += n
	b.done()
	return b.rc.Close()
}

func (b *hashBody) done() {
	b.once.Do(func() {
		r := b.rec
		r.Took, r.Bytes, r.SHA256 = time.Since(r.At), b.n, hex.EncodeToString(b.h.Sum(nil))
		b.log.Add(r)
	})
}

// Evidence is a report as it is saved for others to check.
type Evidence struct {
	Kind    Kind
	Target  string
	Report  string // Markdown, as the panel shows it
	Saved   time.Time
	Records []Record
	App     string // "TwinFM 1.2.3"
	Graph   []byte // the case's links as a PNG, nil when none
}

// EvidenceHTML is the report as one HTML page: the report, then each
// source asked with the time and the SHA-256 of its answer, then the
// report's text and its own SHA-256. The page needs nothing else to show
// and prints as it is (a browser's Print saves it as PDF).
func EvidenceHTML(e Evidence) []byte {
	var body bytes.Buffer
	md := goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough))
	if err := md.Convert([]byte(e.Report), &body); err != nil {
		body.Reset()
		body.WriteString("<pre>" + html.EscapeString(e.Report) + "</pre>")
	}
	esc := html.EscapeString
	utc := func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05.000") + " UTC" }
	var b bytes.Buffer
	b.WriteString("<!DOCTYPE html>\n<html><head><meta charset=\"utf-8\">\n")
	fmt.Fprintf(&b, "<title>%s — OSINT report</title>\n", esc(e.Target))
	b.WriteString(`<style>
body{font:15px/1.45 system-ui,sans-serif;max-width:60em;margin:2em auto;padding:0 1em;color:#111}
h1{font-size:1.5em}h2{font-size:1.15em;margin-top:1.6em;border-bottom:1px solid #ccc}
table{border-collapse:collapse;width:100%;font-size:12px}td,th{border:1px solid #bbb;padding:3px 5px;vertical-align:top;text-align:left}
code,pre,.h{font-family:ui-monospace,Consolas,monospace}.h{word-break:break-all;font-size:11px}
pre{white-space:pre-wrap;word-break:break-word;background:#f4f4f4;padding:.6em}
.meta td:first-child{white-space:nowrap;font-weight:600}
@media print{body{margin:0;max-width:none}a{color:#111}}
</style></head><body>
`)
	fmt.Fprintf(&b, "<h1>OSINT report: %s</h1>\n<table class=\"meta\">\n", esc(e.Target))
	row := func(k, v string) { fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td></tr>\n", k, v) }
	row("Target", esc(e.Target)+" ("+esc(string(e.Kind))+")")
	row("Saved", esc(utc(e.Saved))+" ("+esc(e.Saved.Format("2006-01-02 15:04:05 -07:00"))+" on this computer)")
	if e.App != "" {
		row("Made by", esc(e.App))
	}
	row("Sources asked", fmt.Sprint(len(e.Records)))
	row("SHA-256 of the report text", "<span class=\"h\">"+sum256([]byte(e.Report))+"</span>")
	b.WriteString("</table>\n\n<h2>Report</h2>\n")
	b.Write(body.Bytes())
	if len(e.Graph) > 0 {
		b.WriteString("\n<h2>Links of the case</h2>\n<p>What every report of the panel named, linked to what it was named in (domain blue, IP address orange, AS violet, e-mail green).</p>\n")
		b.WriteString(`<img alt="links of the case" style="max-width:100%" src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(e.Graph) + `">` + "\n")
	}
	b.WriteString("\n<h2>Sources</h2>\n")
	if len(e.Records) == 0 {
		b.WriteString("<p>No sources were recorded: the report was opened from a file, or made from this computer's files only.</p>\n")
	} else {
		b.WriteString("<p>Each source as it was asked: the time, and the SHA-256 of the answer exactly as it came (an HTTP body; for DNS the answers sorted, one per line). TwinFM does not keep the answers themselves: whoever saves an answer can show with its hash that it is the one this report was made from.</p>\n")
		b.WriteString("<table><tr><th>#</th><th>Asked</th><th>Source</th><th>Answer</th><th>Bytes</th><th>SHA-256</th></tr>\n")
		for i, r := range e.Records {
			fmt.Fprintf(&b, "<tr><td>%d</td><td>%s<br>%d ms</td><td class=\"h\">%s</td><td>%s</td><td>%d</td><td class=\"h\">%s</td></tr>\n",
				i+1, esc(utc(r.At)), r.Took.Milliseconds(), esc(r.Source), esc(r.Status), r.Bytes, esc(r.SHA256))
		}
		b.WriteString("</table>\n")
	}
	b.WriteString("\n<h2>The report as text</h2>\n<p>The SHA-256 above is of this text, UTF-8, exactly as below.</p>\n<pre>")
	b.WriteString(esc(e.Report))
	b.WriteString("</pre>\n</body></html>\n")
	return b.Bytes()
}

func ipStrings(ips []net.IPAddr) []string {
	out := make([]string, len(ips))
	for i, ip := range ips {
		out[i] = ip.IP.String()
	}
	return out
}

func nsHosts(ns []*net.NS) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = n.Host
	}
	return out
}

func mxHosts(mx []*net.MX) []string {
	out := make([]string, len(mx))
	for i, m := range mx {
		out[i] = fmt.Sprintf("%d %s", m.Pref, m.Host)
	}
	return out
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}
