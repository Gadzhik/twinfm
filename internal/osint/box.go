package osint

import (
	"context"
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"twinfm/internal/containers"
	"twinfm/internal/platform"
)

//go:embed box/Dockerfile
var boxDockerfile []byte

// BoxImage is the TwinFM OSINT toolbox: the command-line programs of the
// catalogue in one container image, for computers where installing them
// one by one is a chore (Windows above all).
const BoxImage = "twinfm-osint:3" // 2: holehe and PhoneInfoga added; 3: subfinder, gau, httpx

var (
	boxMu      sync.Mutex
	boxChecked time.Time
	boxReady   bool
	// detect finds the container engine; tests replace it
	detect = containers.Detect
)

func boxEngine() containers.Engine {
	e, _ := detect()
	return e
}

// HaveEngine tells whether docker or podman is installed.
func HaveEngine() bool {
	_, ok := detect()
	return ok
}

// BoxReady tells whether the toolbox image is there (asked of the engine
// at most every 30 seconds).
func BoxReady() bool {
	boxMu.Lock()
	defer boxMu.Unlock()
	if time.Since(boxChecked) < 30*time.Second {
		return boxReady
	}
	boxChecked, boxReady = time.Now(), false
	e, ok := detect()
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.Path, "image", "inspect", "--format", "{{.Id}}", BoxImage)
	platform.HideWindow(cmd)
	boxReady = cmd.Run() == nil
	return boxReady
}

// ForgetBox makes the next BoxReady ask the engine again (after a build).
func ForgetBox() {
	boxMu.Lock()
	boxChecked = time.Time{}
	boxMu.Unlock()
}

// BuildCommand writes the Dockerfile into dir (TwinFM's cache) and gives
// the command that builds the image, for the terminal: the build takes
// minutes and shows its progress there.
func BuildCommand(dir string) (string, error) {
	e, ok := detect()
	if !ok {
		return "", exec.ErrNotFound
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), boxDockerfile, 0o644); err != nil {
		return "", err
	}
	return Quote(e.Path) + " build -t " + BoxImage + " " + Quote(dir), nil
}

// ForTests replaces how programs are found and, with noEngine, hides
// docker and podman; the returned function puts both back.
func ForTests(look func(string) (string, error), noEngine bool) func() {
	oldL, oldD := lookPath, detect
	lookPath = look
	if noEngine {
		detect = func() (containers.Engine, bool) { return containers.Engine{}, false }
	}
	ForgetBox()
	return func() { lookPath, detect = oldL, oldD; ForgetBox() }
}
