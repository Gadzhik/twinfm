package ui

import (
	"testing"
	"time"

	"twinfm/internal/vfs"
)

func TestSmartQuery(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	e := func(name string, size int64, daysAgo int) vfs.Entry {
		return vfs.Entry{Name: name, Size: size, ModTime: now.AddDate(0, 0, -daysAgo)}
	}
	cases := []struct {
		q    string
		e    vfs.Entry
		tags []string
		want bool
	}{
		{"#red", e("a.jpg", 1, 1), []string{"red"}, true},
		{"#red", e("a.jpg", 1, 1), []string{"green"}, false},
		{"#", e("a.jpg", 1, 1), nil, false},
		{"-#", e("a.jpg", 1, 1), nil, true},
		{"-#red type:photo", e("trip/a.JPG", 1, 1), []string{"green"}, true},
		{"type:photo", e("a.pdf", 1, 1), nil, false},
		{"type:doc", e("a.pdf", 1, 1), nil, true},
		{"type:music,video", e("x/song.flac", 1, 1), nil, true},
		{"*.pdf;*.djvu", e("docs/b.DJVU", 1, 1), nil, true},
		{"*.pdf", e("docs/pdf.txt", 1, 1), nil, false},
		{"size>1M", e("a", 2<<20, 1), nil, true},
		{"size>1M size<1.5M", e("a", 2<<20, 1), nil, false},
		{"changed<30d", e("a", 1, 10), nil, true},
		{"changed<30d", e("a", 1, 40), nil, false},
		{"changed>1y", e("a", 1, 400), nil, true},
		{"report -draft", e("x/Report 2025.docx", 1, 1), nil, true},
		{"report -draft", e("Report draft.docx", 1, 1), nil, false},
		{"report", e("report/a.txt", 1, 1), nil, false}, // the name, not the folder
	}
	for _, c := range cases {
		q, err := parseSmartQuery(c.q)
		if err != nil {
			t.Fatal(c.q, err)
		}
		if got := q.match(c.e, c.tags, now); got != c.want {
			t.Errorf("%q on %s %v: %v", c.q, c.e.Name, c.tags, got)
		}
	}
	for _, bad := range []string{"", "  ", "type:film", "size>lots", "changed<5x", "changed<"} {
		if _, err := parseSmartQuery(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if q, _ := parseSmartQuery("*.pdf"); q.needsTags() {
		t.Error("needsTags")
	}
}
