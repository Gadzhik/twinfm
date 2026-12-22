package syncthing

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ConfigPaths are where Syncthing keeps its config.xml, most likely first.
func ConfigPaths() []string {
	home, _ := os.UserHomeDir()
	var out []string
	if d := os.Getenv("STHOMEDIR"); d != "" {
		out = append(out, filepath.Join(d, "config.xml"))
	}
	switch runtime.GOOS {
	case "windows":
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			out = append(out, filepath.Join(d, "Syncthing", "config.xml"))
		}
	case "darwin":
		out = append(out, filepath.Join(home, "Library", "Application Support", "Syncthing", "config.xml"))
	default:
		state := os.Getenv("XDG_STATE_HOME")
		if state == "" {
			state = filepath.Join(home, ".local", "state")
		}
		conf := os.Getenv("XDG_CONFIG_HOME")
		if conf == "" {
			conf = filepath.Join(home, ".config")
		}
		out = append(out, filepath.Join(state, "syncthing", "config.xml"), filepath.Join(conf, "syncthing", "config.xml"))
	}
	return out
}

// ErrNoConfig: no config.xml of Syncthing was found.
var ErrNoConfig = errors.New("Syncthing's config.xml was not found")

// Client speaks to the Syncthing running here. The key is only kept in
// memory and sent to it.
type Client struct {
	base string
	key  string
	http *http.Client
}

// FromConfig reads the GUI address and API key from config.xml.
func FromConfig(path string) (*Client, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c struct {
		GUI struct {
			TLS     bool   `xml:"tls,attr"`
			Address string `xml:"address"`
			APIKey  string `xml:"apikey"`
		} `xml:"gui"`
	}
	if err := xml.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return New(c.GUI.Address, c.GUI.APIKey, c.GUI.TLS)
}

// Find reads the first config.xml there is.
func Find() (*Client, error) {
	for _, p := range ConfigPaths() {
		if _, err := os.Stat(p); err == nil {
			return FromConfig(p)
		}
	}
	return nil, ErrNoConfig
}

// New makes a client for a GUI address ("127.0.0.1:8384"). Only an
// address on this computer is spoken to: the key must not leave it.
func New(address, key string, useTLS bool) (*Client, error) {
	if key == "" {
		return nil, errors.New("Syncthing's config has no API key")
	}
	if strings.HasPrefix(address, "/") || strings.HasPrefix(address, "unix") {
		return nil, errors.New("Syncthing listens on a unix socket here, which is not supported")
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("Syncthing's GUI address %q: %w", address, err)
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1" // listening everywhere: ask it here
	case "localhost", "127.0.0.1", "::1":
	default:
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("Syncthing's GUI is set to %s, not this computer only: not asked, so its key is not sent over the network", address)
		}
	}
	scheme := "http"
	tr := &http.Transport{Proxy: nil}
	if useTLS {
		scheme = "https"
		// its own certificate, made by itself, on this computer
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return &Client{
		base: scheme + "://" + net.JoinHostPort(host, port),
		key:  key,
		http: &http.Client{Transport: tr, Timeout: 10 * time.Second},
	}, nil
}

// ErrNotRunning: nothing answers at the GUI address.
var ErrNotRunning = errors.New("Syncthing is not running")

func (c *Client) do(ctx context.Context, method, path string, q url.Values, out any) error {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", c.key)
	res, err := c.http.Do(req)
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) {
			return ErrNotRunning
		}
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusUnauthorized {
		return errors.New("Syncthing refused the API key of its config")
	}
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		return fmt.Errorf("Syncthing: %s %s", res.Status, strings.TrimSpace(string(b)))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(out)
}

// Folder is a folder of Syncthing's config.
type Folder struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Path    string `json:"path"`
	Type    string `json:"type"` // sendreceive, sendonly, receiveonly, receiveencrypted
	Paused  bool   `json:"paused"`
	Devices []struct {
		DeviceID string `json:"deviceID"`
	} `json:"devices"`
}

// Device is a device of the config.
type Device struct {
	ID   string `json:"deviceID"`
	Name string `json:"name"`
}

// FolderStatus is what /rest/db/status says of a folder.
type FolderStatus struct {
	State        string    `json:"state"` // idle, scanning, syncing, error…
	StateChanged time.Time `json:"stateChanged"`
	Error        string    `json:"error"`
	GlobalBytes  int64     `json:"globalBytes"`
	GlobalFiles  int       `json:"globalFiles"`
	NeedBytes    int64     `json:"needBytes"`
	NeedFiles    int       `json:"needFiles"`
	NeedDeletes  int       `json:"needDeletes"`
	PullErrors   int       `json:"pullErrors"`
	LocalChanged int       `json:"receiveOnlyChangedFiles"`
}

// Report is the state of the folder a path lies in.
type Report struct {
	Folder  Folder
	Status  FolderStatus
	MyID    string
	Devices []DeviceState // those it is shared with, not this one
	Errors  []string      // files that could not be synced
}

// DeviceState tells whether a device is connected now.
type DeviceState struct {
	Name      string
	ID        string
	Connected bool
}

// ErrNotShared: the path is in none of Syncthing's folders.
var ErrNotShared = errors.New("this folder is not synced by Syncthing")

// FolderOf finds the Syncthing folder holding a local path and its state.
func (c *Client) FolderOf(ctx context.Context, path string) (*Report, error) {
	var folders []Folder
	if err := c.do(ctx, "GET", "/rest/config/folders", nil, &folders); err != nil {
		return nil, err
	}
	path, _ = filepath.Abs(path)
	var best *Folder
	for i, f := range folders {
		fp := expandHome(f.Path)
		if under(path, fp) && (best == nil || len(fp) > len(expandHome(best.Path))) {
			best = &folders[i]
		}
	}
	if best == nil {
		return nil, ErrNotShared
	}
	r := &Report{Folder: *best}
	q := url.Values{"folder": {best.ID}}
	if err := c.do(ctx, "GET", "/rest/db/status", q, &r.Status); err != nil {
		return nil, err
	}
	var sys struct {
		MyID string `json:"myID"`
	}
	if err := c.do(ctx, "GET", "/rest/system/status", nil, &sys); err != nil {
		return nil, err
	}
	r.MyID = sys.MyID
	var devs []Device
	if err := c.do(ctx, "GET", "/rest/config/devices", nil, &devs); err != nil {
		return nil, err
	}
	var conns struct {
		Connections map[string]struct {
			Connected bool `json:"connected"`
		} `json:"connections"`
	}
	if err := c.do(ctx, "GET", "/rest/system/connections", nil, &conns); err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, d := range devs {
		names[d.ID] = d.Name
	}
	for _, d := range best.Devices {
		if d.DeviceID == r.MyID {
			continue
		}
		name := names[d.DeviceID]
		if name == "" {
			name = shortID(d.DeviceID)
		}
		r.Devices = append(r.Devices, DeviceState{Name: name, ID: d.DeviceID, Connected: conns.Connections[d.DeviceID].Connected})
	}
	var errs struct {
		Errors []struct {
			Path  string `json:"path"`
			Error string `json:"error"`
		} `json:"errors"`
	}
	if err := c.do(ctx, "GET", "/rest/folder/errors", q, &errs); err == nil {
		for _, e := range errs.Errors {
			r.Errors = append(r.Errors, e.Path+": "+e.Error)
		}
	}
	return r, nil
}

// Scan asks Syncthing to look at the folder again now.
func (c *Client) Scan(ctx context.Context, folderID string) error {
	return c.do(ctx, "POST", "/rest/db/scan", url.Values{"folder": {folderID}}, nil)
}

func shortID(id string) string {
	if i := strings.IndexByte(id, '-'); i > 0 {
		return id[:i]
	}
	return id
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~") {
		if h, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(h, p[1:])
		}
	}
	return filepath.Clean(p)
}

func under(p, dir string) bool {
	if runtime.GOOS == "windows" {
		p, dir = strings.ToLower(p), strings.ToLower(dir)
	}
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}
