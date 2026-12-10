package containers

import (
	"context"
	"strings"
	"testing"

	"twinfm/internal/containers/containerstest"
)

func TestImagesAndVolumes(t *testing.T) {
	e, dir := fake(t) // web runs nginx:1.27, db postgres:17, cache redis:8
	cs := []containerstest.Ctr{
		{ID: "aaa111", Name: "web", Image: "nginx:1.27", State: "running", Volumes: []string{"webdata"}},
		{ID: "bbb222", Name: "db", Image: "postgres:17", State: "exited", Volumes: []string{"pgdata"}},
	}
	if err := containerstest.Setup(dir, cs); err != nil {
		t.Fatal(err)
	}
	if err := containerstest.SetupImages(dir, []containerstest.Img{
		{ID: "111aaa222bbb", Repo: "nginx", Tag: "1.27", Size: "190MB"},
		{ID: "333ccc444ddd", Repo: "<none>", Tag: "<none>", Size: "1.2GB"},
		{ID: "555eee666fff", Repo: "postgres", Tag: "17", Size: "430MB"},
		{ID: "777aaa888bbb", Repo: "alpine", Tag: "3.20", Size: "8MB"},
	}, []containerstest.Vol{{Name: "webdata"}, {Name: "old"}, {Name: "pgdata"}}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	list, err := e.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	is, err := e.Images(ctx, list)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, i := range is {
		got = append(got, i.Ref()+"="+strings.Join(i.Users, "+"))
	}
	if strings.Join(got, " ") != "nginx:1.27=web postgres:17=db 333ccc444ddd= alpine:3.20=" {
		t.Fatalf("images %q", got)
	}
	if !is[2].Dangling() || is[0].ID != "111aaa222bbb" || is[0].Size != "190MB" || is[0].Created != "2 weeks ago" {
		t.Errorf("%+v", is)
	}
	vs, err := e.Volumes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	for _, v := range vs {
		got = append(got, v.Name+"="+strings.Join(v.Users, "+"))
	}
	if strings.Join(got, " ") != "pgdata=db webdata=web old=" {
		t.Fatalf("volumes %q", got)
	}
	// the engine refuses what is in use; the rest goes
	if err := e.RemoveImage(ctx, "nginx:1.27"); err == nil || !strings.Contains(err.Error(), "is using") {
		t.Errorf("in use: %v", err)
	}
	if err := e.RemoveImage(ctx, "alpine:3.20"); err != nil {
		t.Fatal(err)
	}
	if err := e.RemoveVolume(ctx, "pgdata"); err == nil {
		t.Error("mounted volume removed")
	}
	if err := e.RemoveVolume(ctx, "old"); err != nil {
		t.Fatal(err)
	}
	is, _ = e.Images(ctx, list)
	vs, _ = e.Volumes(ctx)
	if len(is) != 3 || len(vs) != 2 {
		t.Fatalf("after removing: %d images, %d volumes", len(is), len(vs))
	}
	out, err := e.Pull(ctx, "nginx:1.27").Output()
	if err != nil || !strings.Contains(string(out), "up to date") {
		t.Fatalf("pull %q %v", out, err)
	}
}
