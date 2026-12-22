//go:build windows

package platform

import (
	"bytes"
	"image"
	"image/png"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32           = windows.NewLazySystemDLL("shell32.dll")
	user32            = windows.NewLazySystemDLL("user32.dll")
	gdi32             = windows.NewLazySystemDLL("gdi32.dll")
	procSHGetFileInfo = shell32.NewProc("SHGetFileInfoW")
	procGetIconInfo   = user32.NewProc("GetIconInfo")
	procDestroyIcon   = user32.NewProc("DestroyIcon")
	procGetDC         = user32.NewProc("GetDC")
	procReleaseDC     = user32.NewProc("ReleaseDC")
	procGetDIBits     = gdi32.NewProc("GetDIBits")
	procDeleteObject  = gdi32.NewProc("DeleteObject")
	procGetObject     = gdi32.NewProc("GetObjectW")
)

const (
	shgfiIcon              = 0x000000100
	shgfiLargeIcon         = 0x000000000
	shgfiUseFileAttributes = 0x000000010
	fileAttributeDirectory = 0x10
	fileAttributeNormal    = 0x80
)

type shFileInfo struct {
	hIcon         windows.Handle
	iIcon         int32
	dwAttributes  uint32
	szDisplayName [260]uint16
	szTypeName    [80]uint16
}

type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  windows.Handle
	hbmColor windows.Handle
}

type bitmap struct {
	bmType       int32
	bmWidth      int32
	bmHeight     int32
	bmWidthBytes int32
	bmPlanes     uint16
	bmBitsPixel  uint16
	bmBits       uintptr
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

var (
	winIconCache = map[string][]byte{}
	winIconMu    sync.Mutex
)

// SetIconTheme: Windows has one set of shell icons.
func SetIconTheme(string) {}

// ReloadIcons has nothing to read again on Windows.
func ReloadIcons(done func()) { WarmIcons(done) }

// IconThemes: none to choose on Windows.
func IconThemes() []string { return nil }

// WarmIcons has nothing to index on Windows; icons are fetched on demand.
func WarmIcons(done func()) {
	if done != nil {
		go done()
	}
}

// IconFor returns the shell icon (as PNG) for a file name, by extension.
func IconFor(name string, isDir bool) (data []byte, key string, ok bool) {
	key = "dir"
	attr := uint32(fileAttributeDirectory)
	probe := "folder"
	if !isDir {
		ext := strings.ToLower(filepath.Ext(name))
		key, attr, probe = "ext"+ext, fileAttributeNormal, "file"+ext
		if ext == ".exe" || ext == ".lnk" || ext == ".ico" {
			return nil, "", false // these have per-file icons; keep the generic one
		}
	}
	winIconMu.Lock()
	defer winIconMu.Unlock()
	if b, found := winIconCache[key]; found {
		return b, key, b != nil
	}
	b := shellIconPNG(probe, attr)
	winIconCache[key] = b
	return b, key, b != nil
}

func shellIconPNG(probe string, attr uint32) []byte {
	p, err := windows.UTF16PtrFromString(probe)
	if err != nil {
		return nil
	}
	var sfi shFileInfo
	r, _, _ := procSHGetFileInfo.Call(uintptr(unsafe.Pointer(p)), uintptr(attr),
		uintptr(unsafe.Pointer(&sfi)), unsafe.Sizeof(sfi), shgfiIcon|shgfiLargeIcon|shgfiUseFileAttributes)
	if r == 0 || sfi.hIcon == 0 {
		return nil
	}
	defer procDestroyIcon.Call(uintptr(sfi.hIcon))
	img := iconToImage(sfi.hIcon)
	if img == nil {
		return nil
	}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		return nil
	}
	return buf.Bytes()
}

func iconToImage(h windows.Handle) image.Image {
	var ii iconInfo
	if r, _, _ := procGetIconInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&ii))); r == 0 {
		return nil
	}
	defer procDeleteObject.Call(uintptr(ii.hbmMask))
	if ii.hbmColor == 0 {
		return nil
	}
	defer procDeleteObject.Call(uintptr(ii.hbmColor))
	var bm bitmap
	procGetObject.Call(uintptr(ii.hbmColor), unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm)))
	w, hgt := int(bm.bmWidth), int(bm.bmHeight)
	if w <= 0 || hgt <= 0 {
		return nil
	}
	bih := bitmapInfoHeader{biSize: uint32(unsafe.Sizeof(bitmapInfoHeader{})), biWidth: int32(w),
		biHeight: -int32(hgt), biPlanes: 1, biBitCount: 32}
	pix := make([]byte, w*hgt*4)
	dc, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, dc)
	if r, _, _ := procGetDIBits.Call(dc, uintptr(ii.hbmColor), 0, uintptr(hgt),
		uintptr(unsafe.Pointer(&pix[0])), uintptr(unsafe.Pointer(&bih)), 0); r == 0 {
		return nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, hgt))
	hasAlpha := false
	for i := 0; i < len(pix); i += 4 {
		if pix[i+3] != 0 {
			hasAlpha = true
			break
		}
	}
	for i := 0; i < len(pix); i += 4 {
		a := pix[i+3]
		if !hasAlpha {
			a = 255
		}
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = pix[i+2], pix[i+1], pix[i], a
	}
	return img
}
