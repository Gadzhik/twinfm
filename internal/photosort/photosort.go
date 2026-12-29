// Package photosort works out where photos and videos go when they are
// sorted into folders by the day they were taken: 2025/2025-07, with the
// town most of them were taken in when asked. The date is the camera's
// (EXIF), else the one in the file's name (IMG_20250714_…), else the
// time the file was last changed, and the plan says which.
package photosort

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"twinfm/internal/geo"
	"twinfm/internal/pics"
)

// Source of a date.
type Source int

const (
	FromExif Source = iota
	FromName
	FromFile
)

// Layouts: the folders a date makes, as Go time layouts ("/" between
// folders).
var Layouts = []string{"2006/2006-01", "2006/2006-01-02", "2006-01-02", "2006-01"}

var videoExts = map[string]bool{".mp4": true, ".mov": true, ".m4v": true, ".mkv": true, ".avi": true, ".3gp": true, ".mts": true, ".webm": true}

// Media says whether a name is a photo or a video this sorts.
func Media(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return pics.IsPicture(name) || videoExts[ext] || ext == ".heic" || ext == ".heif" || ext == ".dng" || ext == ".cr2" || ext == ".nef" || ext == ".arw"
}

// Info is what is known of one file.
type Info struct {
	Path     string
	Taken    time.Time
	Source   Source
	Lat, Lon float64
	HasGPS   bool
}

// Read finds a file's date and position.
func Read(path string) (Info, error) {
	in := Info{Path: path}
	st, err := os.Stat(path)
	if err != nil {
		return in, err
	}
	if f, err := os.Open(path); err == nil {
		x, err := pics.ReadExif(f)
		f.Close()
		if err == nil && x != nil {
			if !x.Taken.IsZero() {
				in.Taken, in.Source = x.Taken, FromExif
			}
			if x.HasGPS {
				in.Lat, in.Lon, in.HasGPS = x.Lat, x.Lon, true
			}
		}
	}
	if in.Taken.IsZero() {
		if nt, ok := pics.TimeInName(filepath.Base(path)); ok {
			in.Taken, in.Source = nt.At, FromName
			if nt.UTC {
				in.Taken = nt.At.Local()
			}
		}
	}
	if in.Taken.IsZero() {
		in.Taken, in.Source = st.ModTime(), FromFile
	}
	return in, nil
}

// Move is one file's place in the plan: Dir is below the target folder
// ("2025/2025-07 Sochi").
type Move struct {
	Info
	Dir string
}

// Plan puts each file into the folder its date makes by layout; with
// places, the folder gets the town most of its files with a position were
// taken near (none when none has one).
func Plan(infos []Info, layout string, places bool) []Move {
	moves := make([]Move, len(infos))
	byDir := map[string][]int{}
	for i, in := range infos {
		d := filepath.FromSlash(in.Taken.Format(layout))
		moves[i] = Move{Info: in, Dir: d}
		byDir[d] = append(byDir[d], i)
	}
	if !places {
		return moves
	}
	for d, idx := range byDir {
		count := map[string]int{}
		for _, i := range idx {
			if !infos[i].HasGPS {
				continue
			}
			if n, ok := geo.Nearest(infos[i].Lat, infos[i].Lon); ok && !n.TooFar {
				count[townOf(n)]++
			}
		}
		best, most := "", 0
		names := make([]string, 0, len(count))
		for n := range count {
			names = append(names, n)
		}
		sort.Strings(names) // the same answer on a tie, every time
		for _, n := range names {
			if count[n] > most {
				best, most = n, count[n]
			}
		}
		if best == "" {
			continue
		}
		for _, i := range idx {
			moves[i].Dir = d + " " + safe(best)
		}
	}
	return moves
}

// townOf names a position for a folder: the big city when it is within
// 30 km, else the nearest town or village; and the city a district is
// part of (a district of Paris is Paris).
func townOf(n geo.Near) string {
	p := n.Town
	if n.City != nil && n.CityKm <= 30 {
		p = *n.City
	}
	return geo.Main(p).Name
}

func safe(s string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < 32 {
			return '_'
		}
		return r
	}, s)
}
