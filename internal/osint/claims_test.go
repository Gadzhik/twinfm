package osint

import (
	"reflect"
	"strings"
	"testing"
)

func TestDates(t *testing.T) {
	got := Dates("2025-03-14, 9.01.2026, 2 ноября 2024 года, 1 мая 2025, March 5, 2024, 7 Feb 2023, 31.02.2025, 2025-13-01, 3 files 2025, EXIF 2023:07:01 10:00:00")
	want := []string{"2025-03-14", "2026-01-09", "2024-11-02", "2025-05-01", "2024-03-05", "2023-02-07", "2023-07-01"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
	if got := DatesNotIn("выдан 14 марта 2025, а не 15 марта 2025", "| shop | 2025-03-14 |"); !reflect.DeepEqual(got, []string{"15 марта 2025"}) {
		t.Errorf("not in: %v", got)
	}
}

const claimsMaterial = "domain: example-shop.test\n\n## Certificates (crt.sh)\n\n| Name | Issued |\n|---|---|\n| shop.example-shop.test | 2025-03-14 |\n| mail.example-shop.test | 2026-01-09 |\n\nA: 203.0.113.10\nOpen ports: 443, 8443\nphoto.jpg, taken 2023:07:01\n"

// A source named in the answer is not a domain a date is said of.
func TestApartSource(t *testing.T) {
	material := "# example-shop.test (domain)\n\n## Registration\n_RDAP_\n\n- registered: 2019-05-01\n\n## Certificates\n_crt.sh_\n\n- example-shop.test: first certificate 2024-02-10\n- shop.example-shop.test: first certificate 2025-03-14\n"
	ok := "Домен example-shop.test зарегистрирован 2019-05-01. Сертификат в логе CRT.sh датирован 2024-02-10, что подтверждает существование сайта к этой дате."
	if l := ApartSentences(ok, material, "example-shop.test"); len(l) != 0 {
		t.Errorf("a source taken for a domain: %+v", l)
	}
	bad := "Поддомен shop.example-shop.test появился 2024-02-10."
	if l := ApartSentences(bad, material, "example-shop.test"); len(l) != 1 {
		t.Errorf("another's date not caught: %+v", l)
	}
}

func TestCheckClaims(t *testing.T) {
	answer := "shop.example-shop.test существовал уже к 14 марта 2025 года по данным crt.sh [knowledge: methods.md § Certificates]. " +
		"mail.example-shop.test существовал уже к 14.03.2025. Есть dev.example-shop.test. Адрес 203.0.113.10, открыты порты 443 и 8443. " +
		"Вероятно, это магазин. Проверьте DNS командой dig. Порт 8080? photo.jpg снят 1 июля 2023. Ещё адрес 198.51.100.7."
	cases := []struct {
		c    Claim
		want ClaimStatus
		miss string
	}{
		{Claim{"shop.example-shop.test существовал уже к 14 марта 2025 года по данным crt.sh [knowledge: methods.md § Certificates]", "fact", "shop.example-shop.test | 2025-03-14"}, ClaimSupported, ""},
		{Claim{"mail.example-shop.test существовал уже к 14.03.2025", "fact", "mail.example-shop.test | 2026-01-09"}, ClaimValuesApart, "14.03.2025"},
		{Claim{"mail.example-shop.test существовал уже к 14.03.2025", "guess", ""}, ClaimValuesApart, "14.03.2025"}, // called a guess, no quote: still caught
		{Claim{"mail.example-shop.test существовал уже к 9 января 2026", "fact", "mail.example-shop.test | 2026-01-09"}, ClaimRewritten, "9 января 2026"},
		{Claim{"Есть dev.example-shop.test", "guess", ""}, ClaimValuesNowhere, "dev.example-shop.test"},
		{Claim{"Адрес 203.0.113.1", "fact", "A: 203.0.113.10"}, ClaimRewritten, "203.0.113.1"}, // not the answer's address either
		{Claim{"Открыт порт 8443", "fact", "Open ports: 443, 8080"}, ClaimSupportedLine, ""},   // the line holds 8443
		{Claim{"Адрес 203.0.113.10", "fact", "A: 203.0-113.10"}, ClaimSupportedLine, ""},       // miscopied
		{Claim{"Открыт порт 8080", "fact", "Open ports: 443, 8080"}, ClaimQuoteMissing, ""},    // in the answer, in no line of the data
		{Claim{"Открыты порты 443 и 8443", "fact", "Open ports: 443, 8443"}, ClaimSupported, ""},
		{Claim{"Адрес 203.0.113.10", "fact", ""}, ClaimNoQuote, ""},
		{Claim{"Вероятно, это магазин", "guess", ""}, ClaimNotFact, ""},
		{Claim{"Проверьте DNS командой dig", "advice", ""}, ClaimNotFact, ""},
		{Claim{"photo.jpg снят 1 июля 2023", "fact", "photo.jpg, taken 2023:07:01"}, ClaimSupported, ""}, // a file's name is not a domain
		{Claim{"Порядок не тот", "fact", "mail.example-shop.test … shop.example-shop.test"}, ClaimQuoteMissing, ""},
	}
	var claims []Claim
	for _, c := range cases {
		claims = append(claims, c.c)
	}
	got, left := CheckClaims(answer, claimsMaterial, "example-shop.test", claims)
	for i, c := range got {
		if c.Status != cases[i].want || strings.Join(c.Missing, ",") != cases[i].miss {
			t.Errorf("%d %q: status %d missing %v, want %d %q", i, c.Statement, c.Status, c.Missing, cases[i].want, cases[i].miss)
		}
	}
	// left out of the split: an address nowhere in the data; mail's sentence
	var ls []string
	for _, l := range left {
		ls = append(ls, l.Text+"|"+strings.Join(l.Apart, ",")+map[bool]string{true: "|nowhere"}[l.Nowhere])
	}
	// (mail's sentence is said by a statement already: not again)
	if want := "198.51.100.7||nowhere"; strings.Join(ls, " ## ") != want {
		t.Errorf("left:\n%s\nwant\n%s", strings.Join(ls, " ## "), want)
	}
}
