package containers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"sort"
	"strings"
)

// Image is one line of `images`.
type Image struct {
	ID, Repo, Tag, Size, Created string   // Created: "2 weeks ago"
	Users                        []string // containers made from it
}

// Ref is how the image is named: repo:tag, or its ID when it has no name.
func (i Image) Ref() string {
	if i.Repo == "" || i.Repo == "<none>" {
		return i.ID
	}
	if i.Tag == "" || i.Tag == "<none>" {
		return i.Repo
	}
	return i.Repo + ":" + i.Tag
}

// Dangling tells an image without a name (left behind by a newer build).
func (i Image) Dangling() bool { return i.Repo == "" || i.Repo == "<none>" }

// Volume is one line of `volume ls`.
type Volume struct {
	Name, Driver, Mountpoint string
	Users                    []string // containers mounting it
}

func jsonLines(out []byte) ([]map[string]any, error) {
	var ms []map[string]any
	for _, l := range bytes.Split(bytes.TrimSpace(out), []byte("\n")) {
		if len(bytes.TrimSpace(l)) == 0 {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(l, &m); err != nil {
			return nil, err
		}
		ms = append(ms, m)
	}
	return ms, nil
}

// Images lists the images with the containers made from each, the ones
// in use first, then by name.
func (e Engine) Images(ctx context.Context, cs []Container) ([]Image, error) {
	out, err := e.run(ctx, "images", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	ms, err := jsonLines(out)
	if err != nil {
		return nil, err
	}
	var is []Image
	for _, m := range ms {
		im := Image{ID: strings.TrimPrefix(str(m, "ID", "Id"), "sha256:"), Repo: str(m, "Repository"), Tag: str(m, "Tag"),
			Size: str(m, "Size"), Created: str(m, "CreatedSince")}
		if len(im.ID) > 12 {
			im.ID = im.ID[:12]
		}
		for _, c := range cs {
			if c.Image == im.Ref() || (im.Tag == "latest" && c.Image == im.Repo) || strings.HasPrefix(strings.TrimPrefix(c.Image, "sha256:"), im.ID) {
				im.Users = append(im.Users, c.Name)
			}
		}
		is = append(is, im)
	}
	sort.SliceStable(is, func(i, j int) bool {
		if (len(is[i].Users) > 0) != (len(is[j].Users) > 0) {
			return len(is[i].Users) > 0
		}
		return is[i].Ref() < is[j].Ref()
	})
	return is, nil
}

// Volumes lists the volumes with the containers mounting each.
func (e Engine) Volumes(ctx context.Context) ([]Volume, error) {
	out, err := e.run(ctx, "volume", "ls", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	ms, err := jsonLines(out)
	if err != nil {
		return nil, err
	}
	var vs []Volume
	for _, m := range ms {
		vs = append(vs, Volume{Name: str(m, "Name"), Driver: str(m, "Driver"), Mountpoint: str(m, "Mountpoint")})
	}
	// who mounts what: one inspect of every container
	if ids, err := e.run(ctx, "ps", "-aq"); err == nil && len(bytes.TrimSpace(ids)) > 0 {
		args := append([]string{"inspect", "--format", "{{.Name}}{{range .Mounts}} {{.Name}}{{end}}"}, strings.Fields(string(ids))...)
		if out, err := e.run(ctx, args...); err == nil {
			for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				f := strings.Fields(l)
				if len(f) == 0 {
					continue
				}
				name := strings.TrimPrefix(f[0], "/")
				for _, vol := range f[1:] {
					for i := range vs {
						if vs[i].Name == vol {
							vs[i].Users = append(vs[i].Users, name)
						}
					}
				}
			}
		}
	}
	sort.SliceStable(vs, func(i, j int) bool {
		if (len(vs[i].Users) > 0) != (len(vs[j].Users) > 0) {
			return len(vs[i].Users) > 0
		}
		return vs[i].Name < vs[j].Name
	})
	return vs, nil
}

// RemoveImage removes an image (refused by the engine while a container
// uses it).
func (e Engine) RemoveImage(ctx context.Context, ref string) error {
	_, err := e.run(ctx, "image", "rm", ref)
	return err
}

// RemoveVolume removes a volume and its data (refused while mounted).
func (e Engine) RemoveVolume(ctx context.Context, name string) error {
	if name == "" {
		return errors.New("no volume name")
	}
	_, err := e.run(ctx, "volume", "rm", name)
	return err
}

// InspectObject returns the JSON of an image or a volume.
func (e Engine) InspectObject(ctx context.Context, kind, name string) (string, error) {
	out, err := e.run(ctx, kind, "inspect", name)
	return string(out), err
}

// Pull starts pulling ref again; the caller runs the command and shows
// its output.
func (e Engine) Pull(ctx context.Context, ref string) *exec.Cmd {
	return e.command(ctx, "pull", ref)
}
