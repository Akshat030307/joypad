// Package hf searches and downloads models from the Hugging Face Hub.
package hf

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Akshat030307/joypad/internal/config"
	"github.com/Akshat030307/joypad/internal/jobs"
	"github.com/Akshat030307/joypad/internal/models"
)

var host = "https://huggingface.co" // replaced in tests

// Repo is a search hit.
type Repo struct {
	ID        string `json:"id"`
	Downloads int    `json:"downloads"`
	Likes     int    `json:"likes"`
	Gated     any    `json:"gated"` // false, "auto" or "manual"
}

func (r Repo) IsGated() bool { s, ok := r.Gated.(string); return ok && s != "" }

// File is one file of a repo.
type File struct {
	Path   string
	Size   int64
	SHA256 string // only known for large files
}

// Choice is something the user can download: a quant, or a whole repo.
type Choice struct {
	Label string
	Size  int64
	Files []File
}

// token is the user's own Hugging Face login, if they have one. It is only sent
// for gated repos, which cannot be fetched without it.
func token() string {
	if t := os.Getenv("HF_TOKEN"); t != "" {
		return t
	}
	home, _ := os.UserHomeDir()
	b, _ := os.ReadFile(filepath.Join(home, ".cache/huggingface/token"))
	return strings.TrimSpace(string(b))
}

func get(ctx context.Context, u string, gated bool, hdr map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if t := token(); gated && t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
		return resp, nil
	}
	resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, errors.New("access denied: accept the model's terms on huggingface.co, then run `hf auth login`")
	}
	return nil, fmt.Errorf("huggingface.co returned %s", resp.Status)
}

func getJSON(ctx context.Context, u string, gated bool, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	resp, err := get(ctx, u, gated, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(v)
}

// Search finds repos by name. format is "gguf" or "safetensors".
func Search(ctx context.Context, query, format string) ([]Repo, error) {
	q := url.Values{"search": {query}, "filter": {format}, "sort": {"downloads"}, "direction": {"-1"}, "limit": {"40"}, "expand[]": {"downloads", "likes", "gated"}}
	if format == "safetensors" {
		q.Set("pipeline_tag", "text-generation")
	}
	var r []Repo
	err := getJSON(ctx, host+"/api/models?"+q.Encode(), false, &r)
	return r, err
}

// Trend is a trending GGUF repo with what its files say about the model.
type Trend struct {
	Repo
	Pipeline string    `json:"pipeline_tag"`
	Created  time.Time `json:"createdAt"`
	Tags     []string  `json:"tags"`
	GGUF     Info      `json:"gguf"`
}

// Info is Hugging Face's summary of a GGUF header.
type Info struct {
	Total    uint64 `json:"total"` // parameters
	Arch     string `json:"architecture"`
	Template any    `json:"chat_template"`
}

func (i Info) HasTemplate() bool { s, ok := i.Template.(string); return ok && s != "" }

// Trending lists GGUF repos by Hugging Face's trending score, which follows
// the likes of the last days.
func Trending(ctx context.Context, n int) ([]Trend, error) {
	q := url.Values{"filter": {"gguf"}, "sort": {"trendingScore"}, "direction": {"-1"}, "limit": {fmt.Sprint(n)},
		"expand[]": {"downloads", "likes", "gated", "pipeline_tag", "createdAt", "tags", "gguf"}}
	var t []Trend
	err := getJSON(ctx, host+"/api/models?"+q.Encode(), false, &t)
	return t, err
}

var (
	shardRe = regexp.MustCompile(`-\d{5}-of-\d{5}(\.gguf)$`)
	extras  = map[string]bool{".json": true, ".txt": true, ".model": true, ".jinja": true, ".tiktoken": true}
)

// Choices lists what can be downloaded from a repo. Python files are never
// offered: the converter may execute them.
func Choices(ctx context.Context, r Repo) ([]Choice, error) {
	var tree []struct {
		Type string `json:"type"`
		Path string `json:"path"`
		Size int64  `json:"size"`
		LFS  *struct {
			OID string `json:"oid"`
		} `json:"lfs"`
	}
	if err := getJSON(ctx, host+"/api/models/"+r.ID+"/tree/main?recursive=true", r.IsGated(), &tree); err != nil {
		return nil, err
	}
	ggufs := map[string]*Choice{}
	var full Choice
	for _, t := range tree {
		if t.Type != "file" || !filepath.IsLocal(t.Path) {
			continue
		}
		f := File{Path: t.Path, Size: t.Size}
		if t.LFS != nil {
			f.SHA256 = t.LFS.OID
		}
		ext := strings.ToLower(filepath.Ext(t.Path))
		switch {
		case ext == ".gguf":
			label := shardRe.ReplaceAllString(t.Path, "$1")
			if ggufs[label] == nil {
				ggufs[label] = &Choice{Label: label}
			}
			c := ggufs[label]
			c.Files, c.Size = append(c.Files, f), c.Size+f.Size
		case ext == ".safetensors" || extras[ext]:
			if strings.Contains(t.Path, "/") {
				continue // alternative exports live in subfolders
			}
			full.Files, full.Size = append(full.Files, f), full.Size+f.Size
		}
	}
	var out []Choice
	for _, c := range ggufs {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Size < out[j].Size })
	for _, f := range full.Files {
		if len(ggufs) == 0 && strings.HasSuffix(f.Path, ".safetensors") {
			full.Label = "original weights (convert them with /quantize)"
			out = append(out, full)
			break
		}
	}
	if len(out) == 0 {
		return nil, errors.New("this repo has no GGUF or safetensors files")
	}
	return out, nil
}

// Dir is where a repo's files are stored.
func Dir(r Repo) string {
	return filepath.Join(config.ModelsDir(), strings.ReplaceAll(r.ID, "/", "--"))
}

// Download fetches a choice, resuming partial files and verifying checksums.
func Download(ctx context.Context, j *jobs.Job, r Repo, c Choice, free int64) error {
	if c.Size+2<<30 > free {
		return fmt.Errorf("needs %s plus a 2 GB reserve, but only %s is free", models.Bytes(c.Size), models.Bytes(free))
	}
	var done int64
	for i, f := range c.Files {
		dst := filepath.Join(Dir(r), f.Path)
		label := fmt.Sprintf("%s (%d of %d)", filepath.Base(f.Path), i+1, len(c.Files))
		if info, err := os.Stat(dst); err == nil && info.Size() == f.Size {
			done += f.Size
			continue
		}
		if err := fetch(ctx, j, r, f, dst, label, done, c.Size); err != nil {
			return fmt.Errorf("%s: %w", f.Path, err)
		}
		done += f.Size
	}
	j.Result("saved to " + Dir(r))
	return nil
}

func fetch(ctx context.Context, j *jobs.Job, r Repo, f File, dst, label string, before, total int64) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	part := dst + ".part"
	out, err := os.OpenFile(part, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	sum := sha256.New()
	have, err := io.Copy(sum, out) // hash what an earlier attempt left behind
	if err != nil {
		return err
	}
	if have > f.Size {
		have = 0
	}

	u := host + "/" + r.ID + "/resolve/main/" + (&url.URL{Path: f.Path}).EscapedPath()
	if have < f.Size || f.Size == 0 {
		hdr := map[string]string{}
		if have > 0 {
			hdr["Range"] = fmt.Sprintf("bytes=%d-", have)
		}
		resp, err := get(ctx, u, r.IsGated(), hdr)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusPartialContent {
			have = 0
		}
		if have == 0 {
			sum.Reset()
		}
		if err := out.Truncate(have); err != nil {
			return err
		}
		if _, err := out.Seek(have, io.SeekStart); err != nil {
			return err
		}
		began, start := time.Now(), have
		buf := make([]byte, 1<<20)
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				if _, err := out.Write(buf[:n]); err != nil {
					return err
				}
				sum.Write(buf[:n])
				have += int64(n)
				rate := float64(have-start) / max(time.Since(began).Seconds(), 0.001)
				j.Step(fmt.Sprintf("%s  %s/s", label, models.Bytes(int64(rate))), float64(before+have)/float64(max(total, 1)))
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				return fmt.Errorf("%w (run the download again to resume)", rerr)
			}
		}
	}
	if have != f.Size {
		return fmt.Errorf("got %d bytes, expected %d (run the download again to resume)", have, f.Size)
	}
	if f.SHA256 != "" && hex.EncodeToString(sum.Sum(nil)) != f.SHA256 {
		out.Close() // Windows does not delete an open file
		os.Remove(part)
		return errors.New("checksum mismatch, the corrupt file was discarded")
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(part, dst)
}
