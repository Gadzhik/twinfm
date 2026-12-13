package pics

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
)

// ErrCannotStrip is for a format Strip does not know (HEIC, WebP, TIFF…).
var ErrCannotStrip = errors.New("only JPEG and PNG files can be cleaned here")

// CanStrip tells whether Strip knows the file's format by its name.
func CanStrip(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".jpg") || strings.HasSuffix(n, ".jpeg") || strings.HasSuffix(n, ".png")
}

// Strip copies a JPEG or PNG without its metadata: EXIF (place, camera,
// serial numbers, owner, dates), XMP, IPTC, comments and PNG text. The
// picture's data is copied as it is, not encoded again, so nothing of its
// quality is lost; a JPEG keeps its colour profile and its orientation
// (a photo taken upright stays upright).
func Strip(r io.Reader, w io.Writer) error {
	br := bufio.NewReader(r)
	head, err := br.Peek(8)
	if err != nil && len(head) < 2 {
		return ErrCannotStrip
	}
	switch {
	case len(head) >= 2 && head[0] == 0xFF && head[1] == 0xD8:
		return stripJPEG(br, w)
	case len(head) == 8 && string(head) == "\x89PNG\r\n\x1a\n":
		return stripPNG(br, w)
	}
	return ErrCannotStrip
}

func stripJPEG(r io.Reader, w io.Writer) error {
	bw := bufio.NewWriter(w)
	soi := make([]byte, 2)
	if _, err := io.ReadFull(r, soi); err != nil {
		return err
	}
	bw.Write(soi)
	orientation := 0
	wroteOrient := false
	for {
		m := make([]byte, 2)
		if _, err := io.ReadFull(r, m); err != nil {
			return errors.New("not a whole JPEG file")
		}
		if m[0] != 0xFF {
			return errors.New("not a JPEG file the cleaner understands")
		}
		if m[1] == 0xD8 || m[1] == 0x01 || (m[1] >= 0xD0 && m[1] <= 0xD7) { // markers without a length
			bw.Write(m)
			continue
		}
		if m[1] == 0xD9 {
			bw.Write(m)
			return bw.Flush()
		}
		lb := make([]byte, 2)
		if _, err := io.ReadFull(r, lb); err != nil {
			return err
		}
		n := int(binary.BigEndian.Uint16(lb)) - 2
		if n < 0 {
			return errors.New("a broken JPEG segment")
		}
		seg := make([]byte, n)
		if _, err := io.ReadFull(r, seg); err != nil {
			return err
		}
		keep := true
		switch {
		case m[1] == 0xE1: // EXIF or XMP
			if len(seg) > 6 && string(seg[:6]) == "Exif\x00\x00" {
				if e, err := parseTIFF(seg[6:]); err == nil {
					orientation = e.Orientation
				}
			}
			keep = false
		case m[1] == 0xE2: // the colour profile stays; FlashPix and the like go
			keep = bytes.HasPrefix(seg, []byte("ICC_PROFILE\x00"))
		case m[1] >= 0xE3 && m[1] <= 0xED, m[1] == 0xEF, m[1] == 0xFE: // maker data, IPTC (APP13), comments
			keep = false
		}
		if !wroteOrient && orientation > 1 && orientation <= 8 && m[1] != 0xE0 && m[1] != 0xE1 {
			// after JFIF (APP0), as the first EXIF would be: only the orientation
			bw.Write(orientationSegment(orientation))
			wroteOrient = true
		}
		if keep {
			bw.Write(m)
			bw.Write(lb)
			bw.Write(seg)
		}
		if m[1] == 0xDA { // the image data: copied to the end as it is
			if _, err := io.Copy(bw, r); err != nil {
				return err
			}
			return bw.Flush()
		}
	}
}

// orientationSegment is an APP1 EXIF block with nothing but the
// orientation.
func orientationSegment(o int) []byte {
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, // header, IFD at 8
		0, 1, // one entry
		0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, byte(o), 0, 0, // Orientation, SHORT, 1
		0, 0, 0, 0} // no next IFD
	body := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(body)+2))
	return append(seg, body...)
}

// the PNG chunks that carry metadata: EXIF, text (author, comments,
// software, XMP) and the time of the last change
var pngDrop = map[string]bool{"eXIf": true, "tEXt": true, "iTXt": true, "zTXt": true, "tIME": true}

func stripPNG(r io.Reader, w io.Writer) error {
	bw := bufio.NewWriter(w)
	sig := make([]byte, 8)
	if _, err := io.ReadFull(r, sig); err != nil {
		return err
	}
	bw.Write(sig)
	for {
		h := make([]byte, 8)
		if _, err := io.ReadFull(r, h); err != nil {
			return errors.New("not a whole PNG file")
		}
		n := int64(binary.BigEndian.Uint32(h))
		typ := string(h[4:8])
		if pngDrop[typ] {
			if _, err := io.CopyN(io.Discard, r, n+4); err != nil {
				return err
			}
			continue
		}
		bw.Write(h)
		if _, err := io.CopyN(bw, r, n+4); err != nil { // data and CRC, unchanged
			return err
		}
		if typ == "IEND" {
			return bw.Flush()
		}
	}
}
