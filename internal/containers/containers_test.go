package containers

import (
	"context"
	"os"
	"strings"
	"testing"

	"twinfm/internal/containers/containerstest"
)

func TestMain(m *testing.M) {
	if dumpArgs() || containerstest.Main(os.Args[1:]) {
		return
	}
	os.Exit(m.Run())
}

func fake(t *testing.T) (Engine, string) {
	dir := t.TempDir()
	t.Setenv("FAKE_DOCKER_DIR", dir)
	exe, _ := os.Executable()
	TestPath = exe
	t.Cleanup(func() { TestPath = "" })
	if err := containerstest.Setup(dir, []containerstest.Ctr{
		{ID: "aaa111", Name: "web", Image: "nginx:1.27", State: "running", Ports: "0.0.0.0:8080->80/tcp", Log: []string{"started", "!warn: stderr line"}},
		{ID: "bbb222", Name: "db", Image: "postgres:17", State: "exited"},
		{ID: "ccc333", Name: "cache", Image: "redis:8", State: "running"},
	}); err != nil {
		t.Fatal(err)
	}
	e, ok := Detect()
	if !ok {
		t.Fatal("no engine")
	}
	return e, dir
}

func TestListAndActions(t *testing.T) {
	e, dir := fake(t)
	ctx := context.Background()
	cs, err := e.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range cs {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "cache,web,db" { // running first, then by name
		t.Fatalf("order %v", names)
	}
	if cs[1].Ports != "0.0.0.0:8080->80/tcp" || cs[1].Image != "nginx:1.27" || !cs[1].Running() || cs[2].Running() || cs[1].Created.IsZero() {
		t.Fatalf("web %+v", cs[1])
	}
	if err := e.Do(ctx, "stop", "aaa111"); err != nil {
		t.Fatal(err)
	}
	if err := e.Do(ctx, "rm", "ccc333"); err == nil || !strings.Contains(err.Error(), "container is running") {
		t.Fatalf("rm of a running container: %v", err)
	}
	if err := e.Do(ctx, "format-disk", "x"); err == nil {
		t.Fatal("unknown action accepted")
	}
	cs, _ = e.List(ctx)
	if cs[0].Name != "cache" || cs[1].State != "exited" {
		t.Fatalf("after stop: %+v", cs)
	}
	logs, err := e.Logs(ctx, "web", 100)
	if err != nil || !strings.Contains(logs, "started") || !strings.Contains(logs, "warn: stderr line") {
		t.Fatalf("logs %q %v", logs, err)
	}
	if js, err := e.Inspect(ctx, "web"); err != nil || !strings.Contains(js, `"nginx:1.27"`) {
		t.Fatalf("inspect %q %v", js, err)
	}
	calls := containerstest.Calls(dir)
	if len(calls) == 0 || !strings.HasPrefix(calls[0], "ps_-a") {
		t.Fatalf("calls %v", calls)
	}
}

func TestParsePodman(t *testing.T) {
	out := `[{"Id":"0123456789abcdef","Names":["api"],"Image":"docker.io/library/python:3.13","State":"running","Status":"Up 5 minutes","Created":1764482412,
	"Ports":[{"host_ip":"","container_port":8000,"host_port":8000,"range":1,"protocol":"tcp"}]}]`
	cs, err := parsePS([]byte(out))
	if err != nil || len(cs) != 1 {
		t.Fatal(cs, err)
	}
	c := cs[0]
	if c.ID != "0123456789ab" || c.Name != "api" || c.Ports != "0.0.0.0:8000->8000/tcp" || !c.Running() || c.Created.Year() != 2025 {
		t.Fatalf("%+v", c)
	}
}
