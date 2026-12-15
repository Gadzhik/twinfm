package geo

// Detailed lists: GeoNames' populated places of a country (RU.zip) or of
// the world (allCountries.zip), downloaded on the user's wish and kept
// in a file of one-degree cells, so that a lookup reads a few cells and
// not the 5 million places. The built-in list stays: the detailed one
// only names a nearer place.

import (
	"bufio"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const (
	detailMagic = "TWGEO1\n"
	detailExt   = ".twgeo"
	cells       = 180 * 360
)

func cellOf(lat, lon float64) int {
	i := int(math.Floor(lat + 90))
	j := int(math.Floor(lon + 180))
	i = max(0, min(179, i))
	j = ((j % 360) + 360) % 360
	return i*360 + j
}

// skipped feature codes: places that are no more (historical,
// abandoned, destroyed), as GeoNames' feature codes name them
var gone = map[string]bool{"PPLH": true, "PPLQ": true, "PPLW": true, "PPLCH": true}

// BuildDetail reads a GeoNames dump file (the tab-separated text inside
// RU.zip or allCountries.zip) and writes the detailed list to out: the
// populated places (feature class P, not the ones that are gone), with
// region names from admin1 (admin1CodesASCII.txt; nil leaves them out).
// It gives the number of places written.
func BuildDetail(dump io.Reader, admin1 io.Reader, out string) (int, error) {
	regions := map[string]string{}
	if admin1 != nil {
		sc := bufio.NewScanner(admin1)
		for sc.Scan() {
			f := strings.Split(sc.Text(), "\t")
			if len(f) >= 2 {
				regions[f[0]] = f[1]
			}
		}
	}
	once.Do(load)
	var words []string
	index := map[string]int{}
	word := func(s string) int {
		if i, ok := index[s]; ok {
			return i
		}
		words = append(words, s)
		index[s] = len(words) - 1
		return index[s]
	}
	word("")
	raw := make([][]byte, cells)
	n := 0
	sc := bufio.NewScanner(dump)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	var tmp [binary.MaxVarintLen64]byte
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 18 || f[6] != "P" || gone[f[7]] {
			continue
		}
		lat, err1 := strconv.ParseFloat(f[4], 64)
		lon, err2 := strconv.ParseFloat(f[5], 64)
		if err1 != nil || err2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
			continue
		}
		people, _ := strconv.Atoi(f[14])
		country := countries[f[8]]
		if country == "" {
			country = f[8]
		}
		c := cellOf(lat, lon)
		b := raw[c]
		b = binary.AppendUvarint(b, uint64(len(f[1])))
		b = append(b, f[1]...)
		b = binary.LittleEndian.AppendUint32(b, uint32(int32(math.Round(lat*1e5))))
		b = binary.LittleEndian.AppendUint32(b, uint32(int32(math.Round(lon*1e5))))
		for _, v := range []int{max(people, 0), word(regions[f[8]+"."+f[10]]), word(country), word(f[8]), word(f[17])} {
			k := binary.PutUvarint(tmp[:], uint64(v))
			b = append(b, tmp[:k]...)
		}
		raw[c] = b
		n++
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, errors.New("no populated places in the file")
	}
	tmpName := out + ".part"
	w, err := os.Create(tmpName)
	if err != nil {
		return 0, err
	}
	bw := bufio.NewWriterSize(w, 1<<20)
	fail := func(err error) (int, error) {
		w.Close()
		os.Remove(tmpName)
		return 0, err
	}
	// the head: magic, the words, then the cells' offsets and sizes
	var head bytes.Buffer
	head.WriteString(detailMagic)
	head.Write(binary.AppendUvarint(nil, uint64(len(words))))
	for _, s := range words {
		head.Write(binary.AppendUvarint(nil, uint64(len(s))))
		head.WriteString(s)
	}
	tableAt := int64(head.Len())
	dataAt := tableAt + cells*12
	table := make([]byte, cells*12)
	var data bytes.Buffer
	for c := range raw {
		if len(raw[c]) == 0 {
			continue
		}
		start := data.Len()
		fw, _ := flate.NewWriter(&data, flate.BestCompression)
		fw.Write(raw[c])
		fw.Close()
		binary.LittleEndian.PutUint64(table[c*12:], uint64(dataAt)+uint64(start))
		binary.LittleEndian.PutUint32(table[c*12+8:], uint32(data.Len()-start))
		raw[c] = nil
	}
	for _, b := range [][]byte{head.Bytes(), table, data.Bytes()} {
		if _, err := bw.Write(b); err != nil {
			return fail(err)
		}
	}
	if err := bw.Flush(); err != nil {
		return fail(err)
	}
	if err := w.Close(); err != nil {
		os.Remove(tmpName)
		return 0, err
	}
	os.Remove(out) // Windows does not rename over a file
	if err := os.Rename(tmpName, out); err != nil {
		os.Remove(tmpName)
		return 0, err
	}
	return n, nil
}

// detailFile is an opened detailed list: its words and cell table in
// memory (about 1 MB), the cells read when asked.
type detailFile struct {
	path  string
	words []string
	table []byte
	mu    sync.Mutex
	cache map[int][]Place // recently read cells
	order []int
}

func openDetail(path string) (*detailFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	magic := make([]byte, len(detailMagic))
	if _, err := io.ReadFull(r, magic); err != nil || string(magic) != detailMagic {
		return nil, fmt.Errorf("%s: not a detailed list", filepath.Base(path))
	}
	nw, err := binary.ReadUvarint(r)
	if err != nil || nw > 1<<20 {
		return nil, fmt.Errorf("%s: damaged", filepath.Base(path))
	}
	d := &detailFile{path: path, cache: map[int][]Place{}}
	for i := uint64(0); i < nw; i++ {
		l, err := binary.ReadUvarint(r)
		if err != nil || l > 1<<16 {
			return nil, fmt.Errorf("%s: damaged", filepath.Base(path))
		}
		b := make([]byte, l)
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, fmt.Errorf("%s: damaged", filepath.Base(path))
		}
		d.words = append(d.words, string(b))
	}
	d.table = make([]byte, cells*12)
	if _, err := io.ReadFull(r, d.table); err != nil {
		return nil, fmt.Errorf("%s: damaged", filepath.Base(path))
	}
	return d, nil
}

func (d *detailFile) cell(c int) []Place {
	d.mu.Lock()
	defer d.mu.Unlock()
	if ps, ok := d.cache[c]; ok {
		return ps
	}
	off := int64(binary.LittleEndian.Uint64(d.table[c*12:]))
	size := int(binary.LittleEndian.Uint32(d.table[c*12+8:]))
	var ps []Place
	if size > 0 {
		ps = d.read(off, size)
	}
	d.cache[c] = ps
	d.order = append(d.order, c)
	if len(d.order) > 64 {
		delete(d.cache, d.order[0])
		d.order = d.order[1:]
	}
	return ps
}

func (d *detailFile) read(off int64, size int) []Place {
	f, err := os.Open(d.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	comp := make([]byte, size)
	if _, err := f.ReadAt(comp, off); err != nil {
		return nil
	}
	b, err := io.ReadAll(flate.NewReader(bytes.NewReader(comp)))
	if err != nil {
		return nil
	}
	w := func(i uint64) string {
		if i < uint64(len(d.words)) {
			return d.words[i]
		}
		return ""
	}
	var ps []Place
	for len(b) > 0 {
		l, k := binary.Uvarint(b)
		if k <= 0 || uint64(len(b)-k) < l+8 {
			break
		}
		b = b[k:]
		p := Place{Name: string(b[:l])}
		b = b[l:]
		p.Lat = float64(int32(binary.LittleEndian.Uint32(b))) / 1e5
		p.Lon = float64(int32(binary.LittleEndian.Uint32(b[4:]))) / 1e5
		b = b[8:]
		var v [5]uint64
		for i := range v {
			x, k := binary.Uvarint(b)
			if k <= 0 {
				return ps
			}
			v[i], b = x, b[k:]
		}
		p.People, p.Region, p.Country, p.Code, p.Zone = int(v[0]), w(v[1]), w(v[2]), w(v[3]), w(v[4])
		ps = append(ps, p)
	}
	return ps
}

// nearest is the place in the list nearest to lat, lon within about
// three degrees; ok is false when there is none.
func (d *detailFile) nearest(lat, lon float64) (Place, float64, bool) {
	best, found := math.Inf(1), false
	var bp Place
	for r := 0; r <= 3; r++ {
		for di := -r; di <= r; di++ {
			for dj := -r; dj <= r; dj++ {
				if max(abs(di), abs(dj)) != r {
					continue // the ring only
				}
				la := lat + float64(di)
				if la < -90 || la >= 90 {
					continue
				}
				for _, p := range d.cell(cellOf(la, lon+float64(dj))) {
					if km := Distance(lat, lon, p.Lat, p.Lon); km < best {
						best, bp, found = km, p, true
					}
				}
			}
		}
		// anything beyond this ring is at least r degrees away
		if found && best <= float64(r)*111*math.Cos(math.Min(89, math.Abs(lat)+float64(r)+1)*math.Pi/180) {
			break
		}
	}
	return bp, best, found
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

var (
	detailMu    sync.Mutex
	detailDir   string
	detailFiles []*detailFile
	detailSeen  string // the folder's listing when last opened
)

// SetDetailDir names the folder of the detailed lists ("" none).
func SetDetailDir(dir string) {
	detailMu.Lock()
	detailDir, detailFiles, detailSeen = dir, nil, ""
	detailMu.Unlock()
}

// DetailDir is the folder of the detailed lists.
func DetailDir() string {
	detailMu.Lock()
	defer detailMu.Unlock()
	return detailDir
}

// Detail is one detailed list on disk.
type Detail struct {
	Name string // "RU", "all"
	Path string
	Size int64
}

// Details lists the detailed lists in the folder.
func Details() []Detail {
	dir := DetailDir()
	if dir == "" {
		return nil
	}
	es, _ := os.ReadDir(dir)
	var out []Detail
	for _, e := range es {
		if e.IsDir() || !strings.HasSuffix(e.Name(), detailExt) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Detail{Name: strings.TrimSuffix(e.Name(), detailExt), Path: filepath.Join(dir, e.Name()), Size: info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// DetailPath is where the list of a country ("RU") or of the world
// ("all") is kept.
func DetailPath(name string) string {
	return filepath.Join(DetailDir(), name+detailExt)
}

// openDetails opens the lists in the folder, again when it changed.
func openDetails() []*detailFile {
	ds := Details()
	var key strings.Builder
	for _, d := range ds {
		fmt.Fprintf(&key, "%s:%d;", d.Name, d.Size)
	}
	detailMu.Lock()
	defer detailMu.Unlock()
	if key.String() == detailSeen {
		return detailFiles
	}
	detailFiles, detailSeen = nil, key.String()
	for _, d := range ds {
		if f, err := openDetail(d.Path); err == nil {
			detailFiles = append(detailFiles, f)
		}
	}
	return detailFiles
}

// nearestDetail is the nearest place in the detailed lists.
func nearestDetail(lat, lon float64) (Place, float64, bool) {
	best, found := math.Inf(1), false
	var bp Place
	for _, f := range openDetails() {
		if p, km, ok := f.nearest(lat, lon); ok && km < best {
			bp, best, found = p, km, true
		}
	}
	return bp, best, found
}
