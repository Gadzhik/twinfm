package sbom

import (
	"encoding/json"
	"strings"
	"testing"

	"twinfm/internal/osv"
)

func TestPurl(t *testing.T) {
	for _, c := range []struct {
		p    osv.Package
		want string
	}{
		// the purl spec's own examples, and the shapes the lockfiles give
		{osv.Package{Ecosystem: "Go", Name: "github.com/gorilla/context", Version: "1.1.1", Raw: "v1.1.1"}, "pkg:golang/github.com/gorilla/context@v1.1.1"},
		{osv.Package{Ecosystem: "Go", Name: "github.com/docker/docker", Version: "20.10.7", Raw: "v20.10.7+incompatible"}, "pkg:golang/github.com/docker/docker@v20.10.7%2Bincompatible"},
		{osv.Package{Ecosystem: "Go", Name: "golang.org/x/text", Version: "0.3.7"}, "pkg:golang/golang.org/x/text@v0.3.7"},
		{osv.Package{Ecosystem: "npm", Name: "@angular/animation", Version: "12.3.1"}, "pkg:npm/%40angular/animation@12.3.1"},
		{osv.Package{Ecosystem: "npm", Name: "foobar", Version: "12.3.1"}, "pkg:npm/foobar@12.3.1"},
		{osv.Package{Ecosystem: "PyPI", Name: "Django_Allauth", Version: "1.11.1"}, "pkg:pypi/django-allauth@1.11.1"},
		{osv.Package{Ecosystem: "crates.io", Name: "rand", Version: "0.7.2"}, "pkg:cargo/rand@0.7.2"},
	} {
		if got := Purl(c.p); got != c.want {
			t.Errorf("%+v: %s, want %s", c.p, got, c.want)
		}
	}
}

func TestDocuments(t *testing.T) {
	pkgs := []osv.Package{{Ecosystem: "npm", Name: "@angular/core", Version: "17.0.1"}, {Ecosystem: "crates.io", Name: "serde", Version: "1.0.190"},
		{Ecosystem: "crates.io", Name: "serde", Version: "1.0.190", From: "other/Cargo.lock"}}
	b, err := CycloneDX("demo", "1.2", pkgs)
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		BomFormat, SpecVersion, SerialNumber string
		Components                           []struct{ Name, Group, Version, Purl string }
		Dependencies                         []struct {
			Ref       string
			DependsOn []string
		}
	}
	json.Unmarshal(b, &c)
	if c.BomFormat != "CycloneDX" || c.SpecVersion != "1.6" || !strings.HasPrefix(c.SerialNumber, "urn:uuid:") || len(c.SerialNumber) != 45 {
		t.Errorf("%+v", c)
	}
	if len(c.Components) != 2 || c.Components[1].Group != "@angular" || c.Components[1].Name != "core" || len(c.Dependencies[0].DependsOn) != 2 {
		t.Errorf("%+v", c)
	}
	b, err = SPDX("demo", "1.2", pkgs)
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		SpdxVersion, DataLicense, SPDXID string
		Packages                         []struct {
			SPDXID       string
			ExternalRefs []struct{ ReferenceType, ReferenceLocator string }
		}
		Relationships []struct{ RelationshipType string }
	}
	json.Unmarshal(b, &s)
	if s.SpdxVersion != "SPDX-2.3" || s.DataLicense != "CC0-1.0" || len(s.Packages) != 3 || s.Packages[1].ExternalRefs[0].ReferenceType != "purl" || len(s.Relationships) != 3 {
		t.Errorf("%+v", s)
	}
}
