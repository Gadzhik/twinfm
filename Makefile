APP      := twinfm
LDFLAGS  := -s -w

.PHONY: all linux windows windows-docker test run clean

all: linux

linux:
	CGO_ENABLED=1 go build -ldflags "$(LDFLAGS)" -o bin/$(APP) ./cmd/twinfm

# Cross-compile from Linux; needs MinGW: sudo pacman -S mingw-w64-gcc  (Debian/Ubuntu: gcc-mingw-w64)
windows:
	CGO_ENABLED=1 GOOS=windows GOARCH=amd64 CC=x86_64-w64-mingw32-gcc \
		go build -ldflags "$(LDFLAGS) -H=windowsgui" -o bin/$(APP).exe ./cmd/twinfm

# Alternative without MinGW (needs Docker): go install github.com/fyne-io/fyne-cross@latest
windows-docker:
	fyne-cross windows -arch=amd64 -app-id io.twinfm.app ./cmd/twinfm

test:
	go vet ./... && go test ./...

run: linux
	./bin/$(APP)

clean:
	rm -rf bin fyne-cross
