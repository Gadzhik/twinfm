// Package containerstest is a fake docker command for tests. A test
// binary calls Main from TestMain when FAKE_DOCKER_DIR is set, so that
// running the test binary itself as "docker" answers like docker would.
// The containers live in $FAKE_DOCKER_DIR/state.json; every call is
// appended to $FAKE_DOCKER_DIR/calls.
package containerstest

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Ctr is a fake container.
type Ctr struct {
	ID, Name, Image, State, Ports string
	Log                           []string
	Volumes                       []string
}

// Img is a fake image; Vol a fake volume.
type Img struct{ ID, Repo, Tag, Size string }
type Vol struct{ Name string }

// SetupImages writes the initial images and volumes.
func SetupImages(dir string, is []Img, vs []Vol) error {
	b, _ := json.Marshal(is)
	if err := os.WriteFile(filepath.Join(dir, "images.json"), b, 0o644); err != nil {
		return err
	}
	b, _ = json.Marshal(vs)
	return os.WriteFile(filepath.Join(dir, "volumes.json"), b, 0o644)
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
	var imgs []Img
	var vols []Vol
	b, _ = os.ReadFile(filepath.Join(dir, "images.json"))
	json.Unmarshal(b, &imgs)
	b, _ = os.ReadFile(filepath.Join(dir, "volumes.json"))
	json.Unmarshal(b, &vols)
	saveRes := func() {
		b, _ := json.Marshal(imgs)
		os.WriteFile(filepath.Join(dir, "images.json"), b, 0o644)
		b, _ = json.Marshal(vols)
		os.WriteFile(filepath.Join(dir, "volumes.json"), b, 0o644)
	}
	last := args[len(args)-1]
	switch args[0] {
	case "images":
		for _, i := range imgs {
			j, _ := json.Marshal(map[string]string{"ID": "sha256:" + i.ID + "0000000000", "Repository": i.Repo, "Tag": i.Tag,
				"Size": i.Size, "CreatedSince": "2 weeks ago"})
			fmt.Println(string(j))
		}
	case "image":
		switch args[1] {
		case "rm":
			for _, c := range cs {
				if c.Image == last {
					fmt.Fprintf(os.Stderr, "Error response from daemon: conflict: unable to remove repository reference %q (must force) - container %s is using its referenced image\n", last, c.ID)
					os.Exit(1)
				}
			}
			var keep []Img
			for _, i := range imgs {
				if i.Repo+":"+i.Tag != last && i.ID != last {
					keep = append(keep, i)
				}
			}
			imgs = keep
			saveRes()
			fmt.Println("Untagged: " + last)
		case "inspect":
			fmt.Printf("[{\"RepoTags\": [%q]}]\n", last)
		}
	case "volume":
		switch args[1] {
		case "ls":
			for _, v := range vols {
				j, _ := json.Marshal(map[string]string{"Name": v.Name, "Driver": "local", "Mountpoint": "/var/lib/docker/volumes/" + v.Name + "/_data"})
				fmt.Println(string(j))
			}
		case "rm":
			for _, c := range cs {
				for _, v := range c.Volumes {
					if v == last {
						fmt.Fprintf(os.Stderr, "Error response from daemon: remove %s: volume is in use - [%s]\n", last, c.ID)
						os.Exit(1)
					}
				}
			}
			var keep []Vol
			for _, v := range vols {
				if v.Name != last {
					keep = append(keep, v)
				}
			}
			vols = keep
			saveRes()
			fmt.Println(last)
		case "inspect":
			fmt.Printf("[{\"Name\": %q}]\n", last)
		}
	case "pull":
		fmt.Printf("%s: Pulling from library\nDigest: sha256:abc\nStatus: Image is up to date for %s\n", last, last)
	case "ps":
		if len(args) > 1 && args[1] == "-aq" {
			for _, c := range cs {
				fmt.Println(c.ID)
			}
			break
		}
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
		if args[1] == "--format" { // the mounts of every container named
			for _, id := range args[3:] {
				c := find(id)
				fmt.Println(strings.TrimSpace("/" + c.Name + " " + strings.Join(c.Volumes, " ")))
			}
			break
		}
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
	case "exec": // exec [-i] CTR cmd…: run locally, in the container's folder
		rest := args[1:]
		if rest[0] == "-i" {
			rest = rest[1:]
		}
		c := find(rest[0])
		// incus: exec NAME --mode=non-interactive -- cmd…
		for len(rest) > 1 && (strings.HasPrefix(rest[1], "--mode") || rest[1] == "--") {
			rest = append(rest[:1], rest[2:]...)
		}
		if c.State != "running" {
			fmt.Fprintf(os.Stderr, "Error response from daemon: container %s is not running\n", c.ID)
			os.Exit(1)
		}
		root := Root(dir, c.Name)
		cmdArgs := append([]string(nil), rest[1:]...)
		for i, a := range cmdArgs {
			if strings.HasPrefix(a, "/") {
				cmdArgs[i] = filepath.Join(root, a)
			}
		}
		cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				os.Exit(ee.ExitCode())
			}
			fmt.Fprintln(os.Stderr, err)
			os.Exit(127)
		}
	case "cp": // cp CTR:path - (out as tar) or cp - CTR:dir (tar in)
		if args[2] == "-" {
			id, p, _ := strings.Cut(args[1], ":")
			src := filepath.Join(Root(dir, find(id).Name), p)
			if err := writeTar(os.Stdout, src); err != nil {
				fmt.Fprintf(os.Stderr, "Error response from daemon: Could not find the file %s in container %s\n", p, id)
				os.Exit(1)
			}
		} else {
			id, p, _ := strings.Cut(args[2], ":")
			if err := readTar(os.Stdin, filepath.Join(Root(dir, find(id).Name), p)); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	default:
		fmt.Fprintln(os.Stderr, "fake docker: unknown command", args[0])
		os.Exit(1)
	}
	os.Exit(0)
	return true
}

// Root is the folder that stands for the root of container name's files.
func Root(dir, name string) string { return filepath.Join(dir, "fs", name) }

func writeTar(w io.Writer, src string) error {
	if _, err := os.Lstat(src); err != nil {
		return err
	}
	tw := tar.NewWriter(w)
	base := filepath.Dir(src)
	// Walk does not follow a link given as src: it is sent as a link, like docker
	err := filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		link := ""
		if fi.Mode()&os.ModeSymlink != 0 {
			link, _ = os.Readlink(p)
		}
		h, err := tar.FileInfoHeader(fi, link)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(base, p)
		h.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if fi.Mode().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(tw, f)
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

func readTar(r io.Reader, dst string) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		p := filepath.Join(dst, filepath.FromSlash(h.Name))
		if h.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(p, 0o755); err != nil {
				return err
			}
			continue
		}
		f, err := os.OpenFile(p, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(h.Mode).Perm())
		if err != nil {
			return err
		}
		_, err = io.Copy(f, tr)
		f.Close()
		if err != nil {
			return err
		}
		_ = os.Chmod(p, os.FileMode(h.Mode).Perm())
	}
}
