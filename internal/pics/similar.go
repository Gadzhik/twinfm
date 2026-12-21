package pics

import (
	"image"
	"math"
	"math/bits"
	"sort"

	"golang.org/x/image/draw"
)

// PHash is a perceptual hash of a picture: the signs of the lowest
// frequencies of its 32×32 grey copy (a DCT), against their median. A
// picture made smaller, recompressed, a little lighter or darker keeps
// nearly the same 64 bits; another picture differs in about half.
func PHash(img image.Image) uint64 {
	const n = 32
	small := image.NewGray(image.Rect(0, 0, n, n))
	draw.ApproxBiLinear.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
	var px [n][n]float64
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			px[y][x] = float64(small.GrayAt(x, y).Y)
		}
	}
	// the 8×8 lowest frequencies of the 2-D DCT-II
	var cos [8][n]float64
	for u := 0; u < 8; u++ {
		for x := 0; x < n; x++ {
			cos[u][x] = math.Cos(float64(2*x+1) * float64(u) * math.Pi / (2 * n))
		}
	}
	var rows [n][8]float64 // each row's 8 frequencies
	for y := 0; y < n; y++ {
		for u := 0; u < 8; u++ {
			s := 0.0
			for x := 0; x < n; x++ {
				s += px[y][x] * cos[u][x]
			}
			rows[y][u] = s
		}
	}
	var coef [64]float64
	for v := 0; v < 8; v++ {
		for u := 0; u < 8; u++ {
			s := 0.0
			for y := 0; y < n; y++ {
				s += rows[y][u] * cos[v][y]
			}
			coef[v*8+u] = s
		}
	}
	// the median of all but the mean (DC), which only says how light
	sorted := append([]float64(nil), coef[1:]...)
	sort.Float64s(sorted)
	med := (sorted[31] + sorted[32]) / 2
	var h uint64
	for i, c := range coef {
		if c > med {
			h |= 1 << uint(i)
		}
	}
	return h
}

// Distance is how many of the 64 bits differ.
func Distance(a, b uint64) int { return bits.OnesCount64(a ^ b) }

// SimilarGroups puts together the pictures whose hashes are at most
// maxDist apart, directly or through one another (a series of shots);
// only groups of two or more are returned, each in input order.
func SimilarGroups(hashes []uint64, maxDist int) [][]int {
	parent := make([]int, len(hashes))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	for i := range hashes {
		for j := i + 1; j < len(hashes); j++ {
			if Distance(hashes[i], hashes[j]) <= maxDist {
				a, b := find(i), find(j)
				if a != b {
					parent[b] = a
				}
			}
		}
	}
	byRoot := map[int][]int{}
	var roots []int
	for i := range hashes {
		r := find(i)
		if _, ok := byRoot[r]; !ok {
			roots = append(roots, r)
		}
		byRoot[r] = append(byRoot[r], i)
	}
	var out [][]int
	for _, r := range roots {
		if len(byRoot[r]) > 1 {
			out = append(out, byRoot[r])
		}
	}
	return out
}
