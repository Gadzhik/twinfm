// Package containerstest is a fake docker command for tests. A test
// binary calls Main from TestMain when FAKE_DOCKER_DIR is set, so that
// running the test binary itself as "docker" answers like docker would.
// The containers live in $FAKE_DOCKER_DIR/state.json; every call is
// appended to $FAKE_DOCKER_DIR/calls.
package containerstest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Ctr is a fake container.
type Ctr struct {
	ID, Name, Image, State, Ports string
	Log                           []string
}

// Setup writes the initial containers.
func Setup(dir string, cs []Ctr) error {
	b, _ := json.Marshal(cs)
	return os.WriteFile(filepath.Join(dir, "state.json"), b, 0o644)
}

// Calls returns the commands run so far, one per line.
func Calls(dir string) []string {
	b, _ := os.ReadFile(filepath.Join(dir, "calls"))
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(b)), " ", "_"))
}

// Main answers args like docker and exits; it returns false when the
// process is not a fake docker.
func Main(args []string) bool {
	dir := os.Getenv("FAKE_DOCKER_DIR")
	if dir == "" || len(args) == 0 || strings.HasPrefix(args[0], "-test.") {
		return false
	}
	f, _ := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	fmt.Fprintln(f, strings.Join(args, " "))
	f.Close()
	var cs []Ctr
	b, _ := os.ReadFile(filepath.Join(dir, "state.json"))
	json.Unmarshal(b, &cs)
	find := func(id string) *Ctr {
		for i := range cs {
			if cs[i].ID == id || cs[i].Name == id {
				return &cs[i]
			}
		}
		fmt.Fprintf(os.Stderr, "Error: No such container: %s\n", id)
		os.Exit(1)
		return nil
	}
	save := func() {
		b, _ := json.Marshal(cs)
		os.WriteFile(filepath.Join(dir, "state.json"), b, 0o644)
	}
	last := args[len(args)-1]
	switch args[0] {
	case "ps":
		for _, c := range cs {
			status := "Up 2 hours"
			if c.State != "running" {
				status = "Exited (0) 3 days ago"
			}
			j, _ := json.Marshal(map[string]string{"ID": c.ID, "Names": c.Name, "Image": c.Image, "State": c.State,
				"Status": status, "Ports": c.Ports, "CreatedAt": "2026-11-30 07:10:12 +0100 CET"})
			fmt.Println(string(j))
		}
	case "start", "restart", "unpause":
		find(last).State = "running"
		save()
		fmt.Println(last)
	case "stop":
		find(last).State = "exited"
		save()
		fmt.Println(last)
	case "pause":
		find(last).State = "paused"
		save()
	case "rm":
		c := find(last)
		if c.State == "running" {
			fmt.Fprintf(os.Stderr, "Error: cannot remove container %s: container is running\n", last)
			os.Exit(1)
		}
		var keep []Ctr
		for _, x := range cs {
			if x.ID != c.ID {
				keep = append(keep, x)
			}
		}
		cs = keep
		save()
	case "inspect":
		c := find(last)
		j, _ := json.MarshalIndent([]map[string]any{{"Id": c.ID, "Name": "/" + c.Name, "Config": map[string]any{"Image": c.Image}, "State": map[string]any{"Status": c.State}}}, "", "    ")
		fmt.Println(string(j))
	case "logs":
		c := find(last)
		for _, l := range c.Log {
			if strings.HasPrefix(l, "!") {
				fmt.Fprintln(os.Stderr, l[1:])
			} else {
				fmt.Println(l)
			}
		}
		if args[1] == "-f" {
			for i := 1; ; i++ { // follow: a line now and then until killed
				time.Sleep(100 * time.Millisecond)
				fmt.Printf("tick %d\n", i)
			}
		}
	default:
		fmt.Fprintln(os.Stderr, "fake docker: unknown command", args[0])
		os.Exit(1)
	}
	os.Exit(0)
	return true
}
