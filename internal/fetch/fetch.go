// Package fetch downloads files pinned to a checksum and unpacks archives safely.
package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// File is a download that must match its SHA-256.
type File struct {
	URL    string
	SHA256 string
	Size   int64
}

// Name is the file name at the end of the address.
func (f File) Name() string { return filepath.Base(f.URL) }

// Progress reports bytes so far out of the total.
type Progress func(done, total int64)

var client = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	ResponseHeaderTimeout: 30 * time.Second,
	IdleConnTimeout:       30 * time.Second,
}}

// Get downloads f to dest, resuming an earlier partial download, and checks its checksum.
// A file already at dest with the right checksum is kept.
func Get(ctx context.Context, f File, dest string, progress Progress) error {
	if progress == nil {
		progress = func(int64, int64) {}
	}
	if sum, err := hashFile(dest); err == nil && sum == f.SHA256 {
		progress(f.Size, f.Size)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	part := dest + ".part"
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * 2 * time.Second):
			}
		}
		if err = getOnce(ctx, f, part, progress); err == nil || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("downloading %s: %w", f.Name(), err)
	}
	sum, err := hashFile(part)
	if err != nil {
		return err
	}
	if sum != f.SHA256 {
		os.Remove(part)
		return fmt.Errorf("%s did not match its checksum, so it was not used (expected %s, got %s)", f.Name(), f.SHA256, sum)
	}
	return os.Rename(part, dest)
}

// getOnce continues part from where it stopped, or starts it again if the server cannot.
func getOnce(ctx context.Context, f File, part string, progress Progress) error {
	have := int64(0)
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
	}
	if f.Size > 0 && have > f.Size {
		os.Remove(part)
		have = 0
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return err
	}
	if have > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch resp.StatusCode {
	case http.StatusPartialContent:
		flags |= os.O_APPEND
	case http.StatusOK:
		flags |= os.O_TRUNC
		have = 0
	case http.StatusRequestedRangeNotSatisfiable:
		os.Remove(part)
		return errors.New("the server could not continue the download; starting again")
	default:
		return fmt.Errorf("the server answered %s", resp.Status)
	}
	out, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	total := f.Size
	if total <= 0 && resp.ContentLength > 0 {
		total = have + resp.ContentLength
	}
	buf := make([]byte, 256<<10)
	last := time.Time{}
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
			have += int64(n)
			if time.Since(last) > 100*time.Millisecond {
				progress(have, total)
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			progress(have, total)
			return out.Close()
		}
		if rerr != nil {
			return rerr
		}
	}
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
