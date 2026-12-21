package osv

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func write(t *testing.T, dir, name, s string) string {
	p := filepath.Join(dir, name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(s), 0o644)
	return p
}

func names(ps []Package) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Ecosystem+":"+p.Name+"@"+p.Version)
	}
	return out
}

func TestRead(t *testing.T) {
	dir := t.TempDir()
	gm := write(t, dir, "go.mod", "module x\n\ngo 1.22\n\nrequire (\n\tgolang.org/x/text v0.3.7 // indirect\n\tgithub.com/a/b v1.2.3+incompatible\n\tgithub.com/old/c v1.0.0\n)\n\nrequire github.com/d/e v0.1.0\n\nreplace github.com/old/c => github.com/new/c v1.0.5\nreplace github.com/d/e => ../local\n")
	ps, err := Read(gm)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(ps); !slices.Equal(got, []string{"Go:github.com/a/b@1.2.3", "Go:github.com/d/e@0.1.0", "Go:github.com/new/c@1.0.5", "Go:golang.org/x/text@0.3.7"}) {
		t.Errorf("%q", got)
	}
	cl := write(t, dir, "rust/Cargo.lock", "version = 3\n\n[[package]]\nname = \"mine\"\nversion = \"0.1.0\"\n\n[[package]]\nname = \"smallvec\"\nversion = \"1.6.0\"\nsource = \"registry+https://github.com/rust-lang/crates.io-index\"\n")
	if ps, _ := Read(cl); !slices.Equal(names(ps), []string{"crates.io:smallvec@1.6.0"}) {
		t.Errorf("%q", names(ps))
	}
	nl := write(t, dir, "web/package-lock.json", `{"lockfileVersion": 3, "packages": {"": {"name": "app"}, "node_modules/lodash": {"version": "4.17.20"}, "node_modules/a/node_modules/@scope/b": {"version": "1.0.0"}, "node_modules/linked": {"link": true}}}`)
	if ps, _ := Read(nl); !slices.Equal(names(ps), []string{"npm:@scope/b@1.0.0", "npm:lodash@4.17.20"}) {
		t.Errorf("%q", names(ps))
	}
	n1 := write(t, dir, "old/package-lock.json", `{"lockfileVersion": 1, "dependencies": {"minimist": {"version": "0.0.8", "dependencies": {"x": {"version": "1.0.0"}}}}}`)
	if ps, _ := Read(n1); !slices.Equal(names(ps), []string{"npm:minimist@0.0.8", "npm:x@1.0.0"}) {
		t.Errorf("%q", names(ps))
	}
	rq := write(t, dir, "py/requirements.txt", "# pins\nJinja2==2.4.1\nrequests[socks]==2.19.0 ; python_version > '3'\nflask>=2.0\nPy_YAML==5.3 # old\n-r other.txt\n")
	if ps, _ := Read(rq); !slices.Equal(names(ps), []string{"PyPI:jinja2@2.4.1", "PyPI:py-yaml@5.3", "PyPI:requests@2.19.0"}) {
		t.Errorf("%q", names(ps))
	}
	write(t, dir, "web/node_modules/z/package-lock.json", "{}")
	if got := Find(dir, 1000); len(got) != 5 {
		t.Errorf("%q", got)
	}
}

// This repository's own go.mod: every module go lists as required.
func TestOwnGoMod(t *testing.T) {
	ps, err := Read("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("go", "list", "-m", "-f", "{{if not .Main}}{{.Path}}{{end}}", "all").Output()
	if err != nil {
		t.Skip("go list:", err)
	}
	all := map[string]bool{}
	for _, l := range strings.Fields(string(out)) {
		all[l] = true
	}
	for _, p := range ps {
		if !all[p.Name] {
			t.Errorf("%s not a module of the build", p.Name)
		}
	}
	if len(ps) < 5 {
		t.Errorf("only %d", len(ps))
	}
}

func TestCheck(t *testing.T) {
	var mu sync.Mutex
	var batches []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/querybatch":
			var body struct {
				Queries []query `json:"queries"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			var qs []string
			for _, q := range body.Queries {
				qs = append(qs, q.Package.Ecosystem+":"+q.Package.Name+"@"+q.Version+"#"+q.PageToken)
			}
			batches = append(batches, strings.Join(qs, ","))
			mu.Unlock()
			var res []map[string]any
			for _, q := range body.Queries {
				switch {
				case q.Package.Name == "jinja2" && q.PageToken == "":
					res = append(res, map[string]any{"vulns": []map[string]string{{"id": "GHSA-test-0001", "modified": "2023-03-14T05:47:39.989396Z"}}, "next_page_token": "p2"})
				case q.Package.Name == "jinja2":
					res = append(res, map[string]any{"vulns": []map[string]string{{"id": "PYSEC-test-2"}}})
				default:
					res = append(res, map[string]any{})
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"results": res})
		case r.URL.Path == "/v1/vulns/GHSA-test-0001":
			w.Write([]byte(`{"id": "GHSA-test-0001", "summary": "Sandbox escape in a test", "aliases": ["CVE-2014-1402"],
				"affected": [{"package": {"name": "jinja2", "ecosystem": "PyPI"}, "ranges": [{"type": "ECOSYSTEM", "events": [{"introduced": "0"}, {"fixed": "2.7.2"}]}]},
				             {"package": {"name": "other", "ecosystem": "npm"}, "ranges": [{"type": "SEMVER", "events": [{"introduced": "0"}, {"fixed": "9.9.9"}]}]}],
				"database_specific": {"severity": "moderate"}}`))
		case r.URL.Path == "/v1/vulns/PYSEC-test-2":
			w.Write([]byte(`{"id": "PYSEC-test-2", "details": "First line.\nMore.", "severity": [{"type": "CVSS_V3", "score": "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}],
				"affected": [{"package": {"name": "Jinja2", "ecosystem": "PyPI"}, "ranges": [{"type": "ECOSYSTEM", "events": [{"introduced": "0"}, {"last_affected": "2.4.1"}]}]}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	pkgs := []Package{{Ecosystem: "PyPI", Name: "jinja2", Version: "2.4.1"}, {Ecosystem: "Go", Name: "golang.org/x/text", Version: "0.3.7"}}
	vs, err := Client{Base: srv.URL}.Check(context.Background(), pkgs)
	if err != nil {
		t.Fatal(err)
	}
	if len(batches) != 2 || batches[1] != "PyPI:jinja2@2.4.1#p2" {
		t.Errorf("batches %q", batches)
	}
	if len(vs) != 2 {
		t.Fatalf("%+v", vs)
	}
	a, b := vs[0], vs[1]
	if a.ID != "GHSA-test-0001" || a.Severity != "MODERATE" || !slices.Equal(a.Fixed, []string{"2.7.2"}) || a.Aliases[0] != "CVE-2014-1402" || a.Link != "https://osv.dev/vulnerability/GHSA-test-0001" {
		t.Errorf("%+v", a)
	}
	if b.Summary != "First line." || len(b.Fixed) != 0 || !strings.HasPrefix(b.Severity, "CVSS:3.1/") {
		t.Errorf("%+v", b)
	}
}
