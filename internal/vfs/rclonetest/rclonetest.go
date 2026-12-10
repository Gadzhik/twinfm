// Package rclonetest imitates the rclone remote-control API for tests,
// and can stand in for the rclone program itself (see Main).
package rclonetest

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Handler answers the part of the rclone rc API TwinFM uses, backed by
// a local folder per remote ("cloud:" → dir/cloud). It follows the
// documented requests and answers (https://rclone.org/rc/).
func Handler(dir, user, pass string) http.Handler {
	local := func(fsName, remote string) (string, error) {
		name, sub, ok := strings.Cut(fsName, ":")
		if !ok {
			return "", errors.New("bad fs " + fsName)
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			return "", errors.New(`didn't find section in config file ("` + name + `")`)
		}
		return filepath.Join(dir, name, filepath.FromSlash(sub), filepath.FromSlash(remote)), nil
	}
	fail := func(w http.ResponseWriter, code int, msg string) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]any{"error": msg, "status": code})
	}
	item := func(p string, fi os.FileInfo) map[string]any {
		size := fi.Size()
		if fi.IsDir() {
			size = -1
		}
		return map[string]any{"Path": p, "Name": fi.Name(), "Size": size, "IsDir": fi.IsDir(), "ModTime": fi.ModTime().Format(time.RFC3339Nano)}
	}
	quit := func() { go func() { time.Sleep(50 * time.Millisecond); os.Exit(0) }() }
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != user || p != pass {
			fail(w, 401, "unauthorized")
			return
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/[") {
			fsName, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/["), "]/")
			p, err := local(fsName, rest)
			if err != nil {
				fail(w, 404, err.Error())
				return
			}
			f, err := os.Open(p)
			if err != nil {
				fail(w, 404, "object not found")
				return
			}
			defer f.Close()
			io.Copy(w, f)
			return
		}
		method := strings.TrimPrefix(r.URL.Path, "/")
		in := map[string]any{}
		if method == "operations/uploadfile" {
			p, err := local(r.URL.Query().Get("fs"), r.URL.Query().Get("remote"))
			if err != nil {
				fail(w, 500, err.Error())
				return
			}
			mr, err := r.MultipartReader()
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			for {
				part, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				os.MkdirAll(p, 0o755)
				f, _ := os.Create(filepath.Join(p, part.FileName()))
				io.Copy(f, part)
				f.Close()
			}
			w.Write([]byte("{}"))
			return
		}
		json.NewDecoder(r.Body).Decode(&in)
		str := func(k string) string { s, _ := in[k].(string); return s }
		out := map[string]any{}
		var err error
		switch method {
		case "rc/noop":
		case "core/quit":
			if quit != nil {
				defer quit()
			}
		case "config/listremotes":
			es, _ := os.ReadDir(dir)
			var names []string
			for _, e := range es {
				names = append(names, e.Name())
			}
			out["remotes"] = names
		case "operations/list":
			var p string
			if p, err = local(str("fs"), str("remote")); err == nil {
				var es []os.DirEntry
				if es, err = os.ReadDir(p); err != nil {
					err = errors.New("directory not found")
					break
				}
				list := []any{}
				for _, e := range es {
					fi, _ := e.Info()
					list = append(list, item(path.Join(str("remote"), e.Name()), fi))
				}
				out["list"] = list
			}
		case "operations/stat":
			var p string
			if p, err = local(str("fs"), str("remote")); err == nil {
				if fi, serr := os.Stat(p); serr == nil {
					out["item"] = item(str("remote"), fi)
				} else {
					out["item"] = nil
				}
			}
		case "operations/mkdir":
			var p string
			if p, err = local(str("fs"), str("remote")); err == nil {
				err = os.MkdirAll(p, 0o755)
			}
		case "operations/deletefile", "operations/rmdir":
			var p string
			if p, err = local(str("fs"), str("remote")); err == nil {
				fi, serr := os.Stat(p)
				switch {
				case serr != nil:
					err = errors.New("object not found")
				case fi.IsDir() != (method == "operations/rmdir"):
					err = errors.New("is a directory not a file")
				default:
					err = os.Remove(p)
				}
			}
		case "operations/movefile":
			var a, b string
			if a, err = local(str("srcFs"), str("srcRemote")); err == nil {
				if b, err = local(str("dstFs"), str("dstRemote")); err == nil {
					os.MkdirAll(filepath.Dir(b), 0o755)
					err = os.Rename(a, b)
				}
			}
		case "sync/move":
			var a, b string
			if a, err = local(str("srcFs"), ""); err == nil {
				if b, err = local(str("dstFs"), ""); err == nil {
					// rclone moves the contents and keeps the (empty) source root
					os.MkdirAll(b, 0o755)
					es, _ := os.ReadDir(a)
					for _, e := range es {
						os.Rename(filepath.Join(a, e.Name()), filepath.Join(b, e.Name()))
					}
				}
			}
		case "operations/about":
			out["total"], out["free"] = 1000, 400
		default:
			fail(w, 404, "couldn't find method "+method)
			return
		}
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		json.NewEncoder(w).Encode(out)
	})
}

// Main runs the fake as "rclone rcd --rc-addr=… --rc-user=… --rc-pass=…",
// serving the remotes in the folder named by $FAKE_RCLONE_DIR (one
// subfolder per remote). It returns false when args are not an rcd call.
func Main(args []string) bool {
	if len(args) < 1 || args[0] != "rcd" {
		return false
	}
	fl := flag.NewFlagSet("rcd", flag.ContinueOnError)
	addr := fl.String("rc-addr", "", "")
	user := fl.String("rc-user", "", "")
	pass := fl.String("rc-pass", "", "")
	fl.Bool("rc-serve", false, "")
	fl.Bool("ask-password", true, "")
	fl.String("log-level", "", "")
	if err := fl.Parse(args[1:]); err != nil {
		os.Exit(2)
	}
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		os.Exit(1)
	}
	http.Serve(l, Handler(os.Getenv("FAKE_RCLONE_DIR"), *user, *pass))
	return true
}
