package ui

import (
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// The condition of a smart folder, typed as words, all of which a file
// must meet:
//
//	#red   #     -#red   -#        a tag (# alone: any), or not
//	*.pdf  *.jpg;*.png             the name fits one of the masks
//	type:photo                     photo, video, music, doc, pdf, archive, code, text
//	size>100M  size<1M             K, M, G
//	changed<30d  changed>1y        changed within / longer ago than d, w, m, y
//	report   -draft                the name has the word, or not
type smartQuery struct {
	tags, noTags   []string // "" for any tag
	masks          []string
	kinds          []string
	minSize        int64
	maxSize        int64 // -1: none
	newer, older   time.Duration
	words, noWords []string
}

var smartKinds = map[string][]string{
	"photo": {"image"}, "image": {"image"}, "picture": {"image"},
	"video": {"video"}, "music": {"audio"}, "audio": {"audio"},
	"doc": {"doc", "sheet", "slides", "pdf", "text"}, "pdf": {"pdf"},
	"archive": {"archive"}, "code": {"code"}, "text": {"text"},
}

func parseSmartQuery(s string) (smartQuery, error) {
	q := smartQuery{maxSize: -1}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return q, errors.New(tr("the condition is empty: e.g. #red, *.pdf, type:photo, size>100M, changed<30d"))
	}
	for _, f := range fields {
		lf := strings.ToLower(f)
		switch {
		case strings.HasPrefix(lf, "-#"):
			q.noTags = append(q.noTags, lf[2:])
		case strings.HasPrefix(lf, "#"):
			q.tags = append(q.tags, lf[1:])
		case strings.HasPrefix(lf, "type:"):
			for _, k := range strings.Split(lf[5:], ",") {
				ks, ok := smartKinds[k]
				if !ok {
					return q, fmt.Errorf(tr("unknown type %q: photo, video, music, doc, pdf, archive, code or text"), k)
				}
				q.kinds = append(q.kinds, ks...)
			}
		case strings.HasPrefix(lf, "size>") || strings.HasPrefix(lf, "size<"):
			n, err := parseSmartSize(lf[5:])
			if err != nil {
				return q, err
			}
			if lf[4] == '>' {
				q.minSize = n
			} else {
				q.maxSize = n
			}
		case strings.HasPrefix(lf, "changed>") || strings.HasPrefix(lf, "changed<"):
			d, err := parseSmartAge(lf[8:])
			if err != nil {
				return q, err
			}
			if lf[7] == '<' {
				q.newer = d
			} else {
				q.older = d
			}
		case strings.ContainsAny(f, "*?"):
			for _, m := range strings.Split(lf, ";") {
				if m != "" {
					q.masks = append(q.masks, m)
				}
			}
		case strings.HasPrefix(lf, "-") && len(lf) > 1:
			q.noWords = append(q.noWords, lf[1:])
		default:
			q.words = append(q.words, lf)
		}
	}
	return q, nil
}

func parseSmartSize(s string) (int64, error) {
	mul := int64(1)
	switch {
	case strings.HasSuffix(s, "k"), strings.HasSuffix(s, "kb"):
		mul = 1 << 10
	case strings.HasSuffix(s, "m"), strings.HasSuffix(s, "mb"):
		mul = 1 << 20
	case strings.HasSuffix(s, "g"), strings.HasSuffix(s, "gb"):
		mul = 1 << 30
	}
	f, err := strconv.ParseFloat(strings.TrimRight(s, "kmgb"), 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf(tr("not a size: %q (e.g. 100M, 1.5G, 500K)"), s)
	}
	return int64(f * float64(mul)), nil
}

func parseSmartAge(s string) (time.Duration, error) {
	day := 24 * time.Hour
	units := map[byte]time.Duration{'d': day, 'w': 7 * day, 'm': 30 * day, 'y': 365 * day}
	if s == "" {
		return 0, fmt.Errorf(tr("not a time: %q (e.g. 30d, 2w, 6m, 1y)"), s)
	}
	u, ok := units[s[len(s)-1]]
	n, err := strconv.Atoi(s[:len(s)-1])
	if !ok || err != nil || n < 0 {
		return 0, fmt.Errorf(tr("not a time: %q (e.g. 30d, 2w, 6m, 1y)"), s)
	}
	return time.Duration(n) * u, nil
}

// needsTags says whether the tags must be read to match.
func (q smartQuery) needsTags() bool { return len(q.tags)+len(q.noTags) > 0 }

// match: e.Name may be a path below the smart folder's root.
func (q smartQuery) match(e vfs.Entry, tagList []string, now time.Time) bool {
	name := strings.ToLower(path.Base(e.Name))
	for _, t := range q.tags {
		if !tagMatch(tagList, t) {
			return false
		}
	}
	for _, t := range q.noTags {
		if tagMatch(tagList, t) {
			return false
		}
	}
	if len(q.masks) > 0 {
		ok := false
		for _, m := range q.masks {
			if ops.MatchGlob(m, name) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if len(q.kinds) > 0 {
		k, ok := kindOf(vfs.Entry{Name: name}), false
		for _, w := range q.kinds {
			if w == k {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	if e.Size < q.minSize || (q.maxSize >= 0 && e.Size > q.maxSize) {
		return false
	}
	age := now.Sub(e.ModTime)
	if (q.newer > 0 && age > q.newer) || (q.older > 0 && age < q.older) {
		return false
	}
	for _, w := range q.words {
		if !strings.Contains(name, w) {
			return false
		}
	}
	for _, w := range q.noWords {
		if strings.Contains(name, w) {
			return false
		}
	}
	return true
}
