package webaccess

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"os"

	_ "image/gif"
	_ "image/png"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const thumbSize = 160

// thumb sends a small JPEG of a picture, kept in memory for next time.
func (s *Server) thumb(w http.ResponseWriter, p string) {
	t, err := s.target(p, true)
	if err != nil {
		http.Error(w, "not there", errCode(err))
		return
	}
	fi, err := os.Stat(t.Full())
	if err != nil || fi.IsDir() || fi.Size() > 80<<20 {
		http.NotFound(w, nil)
		return
	}
	key := fmt.Sprintf("%s|%d|%d", t.Full(), fi.Size(), fi.ModTime().UnixNano())
	s.mu.Lock()
	b, ok := s.thumbs[key]
	s.mu.Unlock()
	if !ok {
		b, err = makeThumb(t.Full())
		if err != nil {
			http.NotFound(w, nil)
			return
		}
		s.mu.Lock()
		if len(s.thumbs) > 2000 {
			s.thumbs = map[string][]byte{}
		}
		s.thumbs[key] = b
		s.mu.Unlock()
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Write(b)
}

func makeThumb(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, err
	}
	if cfg.Width*cfg.Height > 100_000_000 {
		return nil, fmt.Errorf("too large")
	}
	f.Seek(0, 0)
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw == 0 || sh == 0 {
		return nil, fmt.Errorf("empty")
	}
	// cover a square: the shorter side to thumbSize
	scale := float64(thumbSize) / float64(min(sw, sh))
	dw, dh := max(1, int(float64(sw)*scale)), max(1, int(float64(sh)*scale))
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 75}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
