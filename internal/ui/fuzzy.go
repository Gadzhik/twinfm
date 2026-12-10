package ui

import (
	"math"
	"strings"
	"unicode"
)

// fuzzyScore matches q against s as a subsequence (case-insensitive) and
// returns a score, or -1. Matches at word starts and runs of consecutive
// characters score higher, so "cpo" finds "Copy to other panel".
func fuzzyScore(q, s string) int {
	if q == "" {
		return 0
	}
	qr := []rune(strings.ToLower(q))
	sr := []rune(s)
	lr := []rune(strings.ToLower(s))
	if len(lr) != len(sr) { // lower case changed the length: compare as is
		lr = sr
	}
	// The match is greedy from where its first character is placed, so try
	// every place of that character and keep the best: "dup" then finds
	// "Find duplicates" and not the d of "Commands" followed by a far u.
	first := 0
	for first < len(qr) && qr[first] == ' ' {
		first++
	}
	if first == len(qr) {
		return 0
	}
	best := -1
	for start := range lr {
		if lr[start] != qr[first] {
			continue
		}
		if sc := fuzzyFrom(qr, sr, lr, start); sc > best {
			best = sc
		}
	}
	return best
}

// fuzzyFrom is fuzzyScore with the subsequence search starting at start.
func fuzzyFrom(qr, sr, lr []rune, start int) int {
	score, qi, prev := 0, 0, -2
	for qi < len(qr) && qr[qi] == ' ' {
		qi++
	}
	for i := start; i < len(lr) && qi < len(qr); i++ {
		if qr[qi] == ' ' { // spaces in the query match anything
			qi++
			prev = -2
			if qi == len(qr) {
				break
			}
		}
		if lr[i] != qr[qi] {
			continue
		}
		score += 10
		if i == prev+1 {
			score += 15
		}
		if i == 0 || isWordStart(sr, i) {
			score += 20
		}
		if gap := i - prev - 1; prev >= 0 && gap > 0 {
			score -= min(gap, 5)
		}
		prev = i
		qi++
	}
	for qi < len(qr) && qr[qi] == ' ' {
		qi++
	}
	if qi < len(qr) {
		return -1
	}
	return score - len(sr)/8 // shorter texts first among equals
}

func isWordStart(s []rune, i int) bool {
	p := s[i-1]
	switch p {
	case ' ', '/', '\\', '-', '_', '.', ':', '›', '(':
		return true
	}
	return unicode.IsLower(p) && unicode.IsUpper(s[i])
}

// dirScore ranks a folder for a jump query, zoxide style: the words must
// appear in the path in this order and the last one in the folder's own
// name ("proj aur" → ~/Projects/aurora). Otherwise a fuzzy match on the
// name, or the words somewhere in the path, still count, lower. frec is
// the folder's frecency.
func dirScore(q, path string, frec float64) int {
	words := strings.Fields(strings.ToLower(q))
	if len(words) == 0 {
		return int(100 * math.Log1p(frec))
	}
	lp := strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	base := lp[strings.LastIndex(strings.TrimSuffix(lp, "/"), "/")+1:]
	bonus := int(100 * math.Log1p(frec))
	pos, inOrder, inName := 0, true, false
	for i, w := range words {
		j := strings.Index(lp[pos:], w)
		if j < 0 {
			inOrder = false
			break
		}
		pos += j + len(w)
		if i == len(words)-1 {
			inName = strings.Contains(base, w)
		}
	}
	if inOrder && !inName {
		// "proj" also lists the folders inside Projects, below Projects itself
		return 600 + bonus
	}
	if inOrder {
		last := words[len(words)-1]
		s := 1000
		switch {
		case base == last:
			s += 500
		case strings.HasPrefix(base, last):
			s += 250
		}
		return s + bonus
	}
	if f := fuzzyScore(q, base); f >= 0 {
		return 300 + f + bonus
	}
	return -1
}
