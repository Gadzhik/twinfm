package osint

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"twinfm/internal/geo"
	"twinfm/internal/platform"
)

// VideoTitle is the section of a video's metadata.
const VideoTitle = "Video"

// HaveFFmpeg tells whether ffprobe and ffmpeg are installed.
func HaveFFmpeg() bool {
	_, e1 := exec.LookPath("ffprobe")
	_, e2 := exec.LookPath("ffmpeg")
	return e1 == nil && e2 == nil
}

// Video is what a video file says about itself.
type Video struct {
	Section
	Duration time.Duration
	HasGPS   bool
	Lat, Lon float64
}

// VideoInfo reads a video's metadata with ffprobe.
func VideoInfo(ctx context.Context, path string) (Video, error) {
	c := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-print_format", "json", "-show_format", "-show_streams", path)
	platform.HideWindow(c)
	out, err := c.Output()
	if err != nil {
		return Video{Section: Section{Title: VideoTitle, Err: "ffprobe: " + err.Error()}}, err
	}
	return videoFromProbe(out)
}

// iso6709Re reads "+55.7558+037.6173+150.000/" (QuickTime, Android).
var iso6709Re = regexp.MustCompile(`^([+-]\d{1,2}(?:\.\d+)?)([+-]\d{1,3}(?:\.\d+)?)`)

// ParseISO6709 reads a position as phones write it into videos.
func ParseISO6709(s string) (lat, lon float64, ok bool) {
	m := iso6709Re.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, 0, false
	}
	lat, e1 := strconv.ParseFloat(m[1], 64)
	lon, e2 := strconv.ParseFloat(m[2], 64)
	if e1 != nil || e2 != nil || lat < -90 || lat > 90 || lon < -180 || lon > 180 || lat == 0 && lon == 0 {
		return 0, 0, false
	}
	return lat, lon, true
}

// videoFromProbe makes the section from ffprobe's JSON.
// sameMoments gives a tag ffprobe joined with ";" (a file that keeps
// the time twice) once when every part is the same moment; parts that
// differ stay, each once.
func sameMoments(s string) string {
	if !strings.Contains(s, ";") {
		return s
	}
	var out []string
	var seen []time.Time
next:
	for _, p := range strings.Split(s, ";") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, p)
		if err != nil {
			t, err = time.Parse("2006-01-02T15:04:05Z0700", p)
		}
		if err == nil {
			for _, x := range seen {
				if x.Equal(t) {
					continue next
				}
			}
			seen = append(seen, t)
		} else {
			for _, o := range out {
				if o == p {
					continue next
				}
			}
		}
		out = append(out, p)
	}
	return strings.Join(out, "; ")
}

func videoFromProbe(out []byte) (Video, error) {
	v := Video{Section: Section{Title: VideoTitle, Source: "the file's own metadata, read here by ffprobe"}}
	var r struct {
		Format struct {
			Name     string            `json:"format_long_name"`
			Duration string            `json:"duration"`
			Tags     map[string]string `json:"tags"`
		} `json:"format"`
		Streams []struct {
			Type      string            `json:"codec_type"`
			Codec     string            `json:"codec_name"`
			Width     int               `json:"width"`
			Height    int               `json:"height"`
			FrameRate string            `json:"avg_frame_rate"`
			Tags      map[string]string `json:"tags"`
			SideData  []map[string]any  `json:"side_data_list"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		v.Err = "ffprobe: " + err.Error()
		return v, err
	}
	add := func(f string, a ...any) { v.Lines = append(v.Lines, fmt.Sprintf(f, a...)) }
	if d, err := strconv.ParseFloat(r.Format.Duration, 64); err == nil {
		v.Duration = time.Duration(d * float64(time.Second))
		add("duration: %s, %s", v.Duration.Round(time.Second), r.Format.Name)
	}
	// the tags of the file and of its streams, lower case
	tags := map[string]string{}
	for k, x := range r.Format.Tags {
		tags[strings.ToLower(k)] = x
	}
	for _, s := range r.Streams {
		switch s.Type {
		case "video":
			if s.Width == 0 {
				continue
			}
			fps := ""
			if a, b, ok := strings.Cut(s.FrameRate, "/"); ok {
				x, _ := strconv.ParseFloat(a, 64)
				y, _ := strconv.ParseFloat(b, 64)
				if y > 0 {
					fps = fmt.Sprintf(", %.3g fps", x/y)
				}
			}
			add("picture: %d×%d %s%s", s.Width, s.Height, s.Codec, fps)
			for _, sd := range s.SideData {
				if rot, ok := sd["rotation"].(float64); ok && rot != 0 {
					add("rotated: %g° (filmed held upright: a phone, most likely)", rot)
				}
			}
		case "audio":
			add("sound: %s", s.Codec)
		}
		for k, x := range s.Tags {
			k = strings.ToLower(k)
			if _, ok := tags[k]; !ok {
				tags[k] = x
			}
		}
	}
	pick := func(keys ...string) string {
		for _, k := range keys {
			if x := strings.TrimSpace(tags[k]); x != "" {
				return x
			}
		}
		return ""
	}
	if t := sameMoments(pick("com.apple.quicktime.creationdate", "creation_time", "date")); t != "" {
		add("created: %s (the camera's clock; a converter may have written its own time)", t)
	}
	maker, model := pick("com.apple.quicktime.make", "make", "manufacturer"), pick("com.apple.quicktime.model", "model", "com.android.model")
	if maker+model != "" {
		add("camera: %s", strings.TrimSpace(maker+" "+model))
	}
	if s := pick("com.apple.quicktime.software", "software", "com.android.version"); s != "" {
		add("software: %s", s)
	}
	if e := pick("encoder", "encoded_by", "handler_name"); e != "" {
		add("written by: %s", e)
	}
	if loc := pick("com.apple.quicktime.location.iso6709", "location", "location-eng"); loc != "" {
		if lat, lon, ok := ParseISO6709(loc); ok {
			v.HasGPS, v.Lat, v.Lon = true, lat, lon
			add("position: %.5f, %.5f (written by the camera)", lat, lon)
			if n, ok := geo.Nearest(lat, lon); ok {
				add("Place (nearest town, from the list built into TwinFM): %s", n.String())
			}
		} else {
			add("position: %s", loc)
		}
	}
	for _, k := range []string{"title", "comment", "description", "artist", "copyright", "com.apple.quicktime.author", "com.apple.quicktime.description"} {
		if x := tags[k]; x != "" {
			add("%s: %s", strings.TrimPrefix(k, "com.apple.quicktime."), x)
		}
	}
	if !v.HasGPS {
		add("no position in the file (messengers and social networks remove it)")
	}
	return v, nil
}

// KeyFrames saves n frames spread over a video, as JPEG, into dir
// ("frame-01-0m12s.jpg"): pictures to search for by image, since search
// engines do not take videos. Each is the middle of one of n equal parts,
// so not the black first frame.
func KeyFrames(ctx context.Context, path string, dur time.Duration, n int, dir string) ([]string, error) {
	if dur <= 0 {
		return nil, fmt.Errorf("the video's length is not known")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var out []string
	for i := 0; i < n; i++ {
		at := time.Duration((float64(i) + 0.5) / float64(n) * float64(dur))
		name := fmt.Sprintf("frame-%02d-%dm%02ds.jpg", i+1, int(at.Minutes()), int(at.Seconds())%60)
		dst := filepath.Join(dir, name)
		c := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-y", "-ss", fmt.Sprintf("%.2f", at.Seconds()), "-i", path,
			"-frames:v", "1", "-q:v", "2", dst)
		platform.HideWindow(c)
		if msg, err := c.CombinedOutput(); err != nil {
			return out, fmt.Errorf("ffmpeg: %v %s", err, strings.TrimSpace(string(msg)))
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}
