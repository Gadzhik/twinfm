//go:build ignore

// gen makes places.tsv.gz from GeoNames' dump files
// (https://download.geonames.org/export/dump/, CC BY 4.0):
//
//	go run gen/main.go cities1000.txt admin1CodesASCII.txt > places.tsv.gz
//
// One line a place: name, country code, region (admin1 name), latitude,
// longitude, people, time zone; sorted by name, then country.
package main

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: go run gen/main.go cities1000.txt admin1CodesASCII.txt > places.tsv.gz")
		os.Exit(2)
	}
	regions := map[string]string{}
	a, err := os.Open(os.Args[2])
	if err != nil {
		panic(err)
	}
	sc := bufio.NewScanner(a)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) >= 2 {
			regions[f[0]] = f[1]
		}
	}
	c, err := os.Open(os.Args[1])
	if err != nil {
		panic(err)
	}
	var lines []string
	sc = bufio.NewScanner(c)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 18 {
			continue
		}
		lat, err1 := strconv.ParseFloat(f[4], 64)
		lon, err2 := strconv.ParseFloat(f[5], 64)
		if err1 != nil || err2 != nil {
			continue
		}
		people, _ := strconv.Atoi(f[14])
		lines = append(lines, fmt.Sprintf("%s\t%s\t%s\t%.4f\t%.4f\t%d\t%s", f[1], f[8], regions[f[8]+"."+f[10]], lat, lon, people, f[17]))
	}
	sort.Strings(lines)
	z, _ := gzip.NewWriterLevel(os.Stdout, gzip.BestCompression)
	for _, l := range lines {
		fmt.Fprintln(z, l)
	}
	z.Close()
}
