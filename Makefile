APP      := twinfm
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -s -w -X twinfm/internal/ui.Version=$(VERSION)
# numeric parts of the version for the Windows file version (v1.2.3-4-gabc -> 1 2 3)
VERNUMS  := $(shell echo "$(VERSION)" | sed -E 's/^v?([0-9]+)\.([0-9]+)(\.([0-9]+))?.*/\1 \2 \4/;t;s/.*/0 0 0/')
WINDRES  ?= x86_64-w64-mingw32-windres
SYSO     := cmd/twinfm/rsrc_windows_amd64.syso

.PHONY: all linux windows winres windows-docker dist appimage test run clean

all: linux

linux:
	CGO_ENABLED=1 go build -ldflags "$(LDFLAGS)" -o bin/$(APP) ./cmd/twinfm

# Icon, version information and manifest of twinfm.exe.
winres:
	$(WINDRES) -O coff -I cmd/twinfm/winres \
		-DVER_MAJOR=$(word 1,$(VERNUMS)) -DVER_MINOR=$(word 2,$(VERNUMS)) -DVER_PATCH=$(or $(word 3,$(VERNUMS)),0) \
		-DVER_STRING='\"$(VERSION)\"' \
		-i cmd/twinfm/winres/twinfm.rc -o $(SYSO)

# Cross-compile from Linux; needs MinGW: sudo pacman -S mingw-w64-gcc  (Debian/Ubuntu: gcc-mingw-w64)
windows: winres
	CGO_ENABLED=1 GOOS=windows GOARCH=amd64 CC=x86_64-w64-mingw32-gcc \
		go build -ldflags "$(LDFLAGS) -H=windowsgui" -o bin/$(APP).exe ./cmd/twinfm

# Alternative without MinGW (needs Docker): go install github.com/fyne-io/fyne-cross@latest
windows-docker:
	fyne-cross windows -arch=amd64 -app-id io.twinfm.app ./cmd/twinfm

# Release archives in dist/: Linux tar.gz (binary, .desktop, icon) and Windows zip.
dist:
	rm -rf dist && mkdir -p dist/$(APP)-$(VERSION)-linux-amd64
	cp bin/$(APP) LICENSE README.md packaging/linux/* internal/assets/icon.png dist/$(APP)-$(VERSION)-linux-amd64/
	mv dist/$(APP)-$(VERSION)-linux-amd64/icon.png dist/$(APP)-$(VERSION)-linux-amd64/$(APP).png
	tar -C dist -czf dist/$(APP)-$(VERSION)-linux-amd64.tar.gz $(APP)-$(VERSION)-linux-amd64
	mkdir -p dist/$(APP)-$(VERSION)-windows-amd64
	cp bin/$(APP).exe LICENSE README.md dist/$(APP)-$(VERSION)-windows-amd64/
	cd dist && zip -qr $(APP)-$(VERSION)-windows-amd64.zip $(APP)-$(VERSION)-windows-amd64

# One-file Linux build: dist/TwinFM-<version>-x86_64.AppImage. Needs
# appimagetool on PATH (or APPIMAGETOOL=/path/to/it), from
# github.com/AppImage/appimagetool/releases. OpenGL and X11/Wayland come
# from the system, like every desktop program.
APPIMAGETOOL ?= appimagetool
APPDIR       := dist/AppDir
appimage:
	test -x bin/$(APP)
	rm -rf $(APPDIR) && mkdir -p $(APPDIR)/usr/bin $(APPDIR)/usr/share/applications $(APPDIR)/usr/share/icons/hicolor/512x512/apps $(APPDIR)/usr/share/metainfo
	install -m 755 bin/$(APP) $(APPDIR)/usr/bin/$(APP)
	install -m 644 packaging/linux/twinfm.desktop $(APPDIR)/usr/share/applications/twinfm.desktop
	install -m 644 packaging/linux/twinfm.desktop $(APPDIR)/twinfm.desktop
	install -m 644 internal/assets/icon.png $(APPDIR)/usr/share/icons/hicolor/512x512/apps/twinfm.png
	install -m 644 internal/assets/icon.png $(APPDIR)/twinfm.png
	install -m 644 packaging/appimage/io.twinfm.app.appdata.xml $(APPDIR)/usr/share/metainfo/io.twinfm.app.appdata.xml
	install -m 755 packaging/appimage/AppRun $(APPDIR)/AppRun
	ARCH=x86_64 VERSION=$(VERSION) $(APPIMAGETOOL) --no-appstream $(APPDIR) dist/TwinFM-$(VERSION)-x86_64.AppImage

test:
	go vet ./... && go test ./...

run: linux
	./bin/$(APP)

clean:
	rm -rf bin dist fyne-cross $(SYSO)
