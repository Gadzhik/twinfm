package ui

import "testing"

// the viewer steps through HEIC and AVIF photos with the others
func TestViewedPicture(t *testing.T) {
	for n, want := range map[string]bool{"IMG_0001.HEIC": true, "a.heif": true, "b.avif": true, "c.jpg": true, "d.txt": false, "e.mp4": false} {
		if isViewedPicture(n) != want {
			t.Errorf("%s: %v", n, !want)
		}
	}
}
