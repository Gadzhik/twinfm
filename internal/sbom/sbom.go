// Package sbom writes a software bill of materials: the pinned
// dependencies of a project as CycloneDX 1.6 JSON and SPDX 2.3 JSON, each
// named by its package URL (purl), so other tools (Dependency-Track,
// Grype, GitHub) can read them.
package sbom

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"twinfm/internal/osv"
)

// esc percent-encodes what the purl spec does not leave bare.
func esc(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '-', c == '_', c == '~':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// Purl is a package's URL (github.com/package-url/purl-spec).
func Purl(p osv.Package) string {
	ver := p.Version
	if p.Raw != "" {
		ver = p.Raw
	}
	var typ, ns, name string
	switch p.Ecosystem {
	case "Go":
		typ = "golang"
		if i := strings.LastIndex(p.Name, "/"); i >= 0 {
			ns, name = p.Name[:i], p.Name[i+1:]
		} else {
			name = p.Name
		}
		if p.Raw == "" && ver != "" && !strings.HasPrefix(ver, "v") {
			ver = "v" + ver
		}
	case "crates.io":
		typ, name = "cargo", p.Name
	case "npm":
		typ = "npm"
		if strings.HasPrefix(p.Name, "@") {
			ns, name, _ = strings.Cut(p.Name, "/")
		} else {
			name = p.Name
		}
	case "PyPI":
		typ, name = "pypi", strings.ToLower(strings.ReplaceAll(p.Name, "_", "-"))
	default:
		typ, name = "generic", p.Name
	}
	s := "pkg:" + typ + "/"
	if ns != "" {
		var segs []string
		for _, seg := range strings.Split(ns, "/") {
			segs = append(segs, esc(seg))
		}
		s += strings.Join(segs, "/") + "/"
	}
	s += esc(name)
	if ver != "" {
		s += "@" + esc(ver)
	}
	return s
}

func version(p osv.Package) string {
	if p.Raw != "" {
		return p.Raw
	}
	return p.Version
}

func uuid() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// unique keeps one entry per purl, sorted.
func unique(pkgs []osv.Package) []osv.Package {
	seen := map[string]bool{}
	var out []osv.Package
	for _, p := range pkgs {
		k := Purl(p)
		if !seen[k] {
			seen[k] = true
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return Purl(out[i]) < Purl(out[j]) })
	return out
}

var now = time.Now

// CycloneDX writes a CycloneDX 1.6 BOM for project.
func CycloneDX(project, tool string, pkgs []osv.Package) ([]byte, error) {
	type comp struct {
		Type    string `json:"type"`
		BomRef  string `json:"bom-ref"`
		Name    string `json:"name"`
		Group   string `json:"group,omitempty"`
		Version string `json:"version,omitempty"`
		Purl    string `json:"purl,omitempty"`
	}
	var comps []comp
	var refs []string
	for _, p := range unique(pkgs) {
		c := comp{Type: "library", BomRef: Purl(p), Name: p.Name, Version: version(p), Purl: Purl(p)}
		if p.Ecosystem == "npm" && strings.HasPrefix(p.Name, "@") {
			c.Group, c.Name, _ = strings.Cut(p.Name, "/")
		}
		comps = append(comps, c)
		refs = append(refs, c.BomRef)
	}
	doc := map[string]any{
		"bomFormat":    "CycloneDX",
		"specVersion":  "1.6",
		"serialNumber": "urn:uuid:" + uuid(),
		"version":      1,
		"metadata": map[string]any{
			"timestamp": now().UTC().Format(time.RFC3339),
			"tools":     map[string]any{"components": []any{map[string]any{"type": "application", "name": "TwinFM", "version": tool}}},
			"component": map[string]any{"type": "application", "bom-ref": "project", "name": project},
		},
		"components":   comps,
		"dependencies": []any{map[string]any{"ref": "project", "dependsOn": refs}},
	}
	if comps == nil {
		doc["components"] = []comp{}
	}
	return json.MarshalIndent(doc, "", "  ")
}

// SPDX writes an SPDX 2.3 document for project.
func SPDX(project, tool string, pkgs []osv.Package) ([]byte, error) {
	type ref struct {
		Category string `json:"referenceCategory"`
		Type     string `json:"referenceType"`
		Locator  string `json:"referenceLocator"`
	}
	type pkg struct {
		Name             string `json:"name"`
		SPDXID           string `json:"SPDXID"`
		VersionInfo      string `json:"versionInfo,omitempty"`
		DownloadLocation string `json:"downloadLocation"`
		FilesAnalyzed    bool   `json:"filesAnalyzed"`
		ExternalRefs     []ref  `json:"externalRefs,omitempty"`
	}
	type rel struct {
		Element string `json:"spdxElementId"`
		Type    string `json:"relationshipType"`
		Related string `json:"relatedSpdxElement"`
	}
	ps := []pkg{{Name: project, SPDXID: "SPDXRef-Project", DownloadLocation: "NOASSERTION"}}
	rels := []rel{{"SPDXRef-DOCUMENT", "DESCRIBES", "SPDXRef-Project"}}
	for i, p := range unique(pkgs) {
		id := fmt.Sprintf("SPDXRef-Package-%d", i+1)
		ps = append(ps, pkg{Name: p.Name, SPDXID: id, VersionInfo: version(p), DownloadLocation: "NOASSERTION",
			ExternalRefs: []ref{{"PACKAGE-MANAGER", "purl", Purl(p)}}})
		rels = append(rels, rel{"SPDXRef-Project", "DEPENDS_ON", id})
	}
	doc := map[string]any{
		"spdxVersion":       "SPDX-2.3",
		"dataLicense":       "CC0-1.0",
		"SPDXID":            "SPDXRef-DOCUMENT",
		"name":              project,
		"documentNamespace": "https://spdx.org/spdxdocs/" + esc(project) + "-" + uuid(),
		"creationInfo": map[string]any{
			"created":  now().UTC().Format(time.RFC3339),
			"creators": []string{"Tool: TwinFM-" + tool},
		},
		"packages":      ps,
		"relationships": rels,
	}
	return json.MarshalIndent(doc, "", "  ")
}
