// Package fetch downloads large model files safely: it resumes interrupted downloads,
// verifies a sha256 checksum, reports progress and only publishes the file (by atomic
// rename) once it is complete and verified. Standard library only.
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
	"strings"
	"time"
)

// ErrChecksum is returned when a downloaded file does not match the expected sha256.
var ErrChecksum = errors.New("fetch: sha256 mismatch")

// Progress is called while downloading. total is -1 when the server did not say.
type Progress func(done, total int64)

// Options configure Download. The zero value downloads without verification.
type Options struct {
	// SHA256 is the expected hex digest. Strongly recommended; empty skips verification.
	SHA256 string
	// Progress, if set, is called at most about 10 times per second and once at the end.
	Progress Progress
	// Token, if set, is sent as "Authorization: Bearer <token>" (for gated models).
	Token string
	// Client overrides http.DefaultClient.
	Client *http.Client
}

// CacheDir returns the default directory for downloaded models: <user cache dir>/puna/models.
func CacheDir() (string, error) {
	d, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "puna", "models"), nil
}

// Download fetches url into dir/file and returns the final path. If a complete, verified
// file is already there it returns immediately; an interrupted download is resumed from
// "file.part". On a checksum mismatch the partial file is deleted and ErrChecksum is returned.
func Download(ctx context.Context, url, dir, file string, o Options) (string, error) {
	if file == "" || strings.ContainsAny(file, `/\`) || file == "." || file == ".." {
		return "", fmt.Errorf("fetch: invalid file name %q", file)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	final := filepath.Join(dir, file)
	want := strings.ToLower(o.SHA256)

	if _, err := os.Stat(final); err == nil {
		if want == "" {
			return final, nil
		}
		if got, err := hashFile(final); err == nil && got == want {
			return final, nil
		}
		os.Remove(final) // present but wrong or unreadable: download again
	}

	part := final + ".part"
	if err := download(ctx, url, part, o); err != nil {
		return "", err
	}
	if want != "" {
		got, err := hashFile(part)
		if err != nil {
			return "", err
		}
		if got != want {
			os.Remove(part)
			return "", fmt.Errorf("%w: got %s, want %s", ErrChecksum, got, want)
		}
	}
	if err := os.Rename(part, final); err != nil {
		return "", err
	}
	return final, nil
}

func download(ctx context.Context, url, part string, o Options) error {
	client := o.Client
	if client == nil {
		client = http.DefaultClient
	}
	var have int64
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		if o.Token != "" {
			req.Header.Set("Authorization", "Bearer "+o.Token)
		}
		if have > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		switch {
		case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && have > 0 && attempt == 0:
			// The partial file is not usable (or already complete): start over once.
			resp.Body.Close()
			os.Remove(part)
			have = 0
			continue
		case resp.StatusCode == http.StatusOK:
			have = 0 // server ignored Range: it sends the whole file
		case resp.StatusCode == http.StatusPartialContent:
		default:
			resp.Body.Close()
			return fmt.Errorf("fetch: %s: %s", url, resp.Status)
		}
		err = copyBody(resp, part, have, o.Progress)
		resp.Body.Close()
		return err
	}
}

func copyBody(resp *http.Response, part string, have int64, progress Progress) error {
	flags := os.O_CREATE | os.O_WRONLY
	if have == 0 {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_APPEND
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	total := int64(-1)
	if resp.ContentLength >= 0 {
		total = have + resp.ContentLength
	}
	pw := &progressWriter{w: f, done: have, total: total, fn: progress}
	_, err = io.Copy(pw, resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err // keep the .part file so the next call resumes
	}
	if progress != nil {
		progress(pw.done, total)
	}
	if total >= 0 && pw.done != total {
		return fmt.Errorf("fetch: incomplete download: %d of %d bytes", pw.done, total)
	}
	return nil
}

type progressWriter struct {
	w     io.Writer
	done  int64
	total int64
	fn    Progress
	last  time.Time
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.done += int64(n)
	if p.fn != nil && time.Since(p.last) >= 100*time.Millisecond {
		p.last = time.Now()
		p.fn(p.done, p.total)
	}
	return n, err
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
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
