package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var payload = []byte(strings.Repeat("puna-model-bytes-", 50000)) // ~850 KB

func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func server(t *testing.T, hits *atomic.Int32) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.ServeContent(w, r, "m.gguf", time.Time{}, strings.NewReader(string(payload))) // supports Range
	}))
	t.Cleanup(s.Close)
	return s
}

func TestDownloadAndCache(t *testing.T) {
	var hits atomic.Int32
	s := server(t, &hits)
	dir := t.TempDir()
	var last int64
	p, err := Download(context.Background(), s.URL, dir, "m.gguf", Options{
		SHA256: digest(payload), Progress: func(done, total int64) { last = done }})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != string(payload) || last != int64(len(payload)) {
		t.Fatalf("bad file or progress (%d)", last)
	}
	if _, err := os.Stat(p + ".part"); !os.IsNotExist(err) {
		t.Fatal(".part file left behind")
	}
	before := hits.Load()
	if _, err := Download(context.Background(), s.URL, dir, "m.gguf", Options{SHA256: digest(payload)}); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != before {
		t.Fatal("verified file should not be downloaded again")
	}
}

func TestResume(t *testing.T) {
	var hits atomic.Int32
	var gotRange atomic.Value
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotRange.Store(r.Header.Get("Range"))
		http.ServeContent(w, r, "m.gguf", time.Time{}, strings.NewReader(string(payload)))
	}))
	defer s.Close()
	dir := t.TempDir()
	half := len(payload) / 2
	os.WriteFile(filepath.Join(dir, "m.gguf.part"), payload[:half], 0o644)
	p, err := Download(context.Background(), s.URL, dir, "m.gguf", Options{SHA256: digest(payload)})
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := gotRange.Load().(string); r == "" {
		t.Fatal("expected a Range request")
	}
	if got, _ := os.ReadFile(p); string(got) != string(payload) {
		t.Fatal("resumed file differs")
	}
}

func TestChecksumMismatchDeletesPartial(t *testing.T) {
	var hits atomic.Int32
	s := server(t, &hits)
	dir := t.TempDir()
	_, err := Download(context.Background(), s.URL, dir, "m.gguf", Options{SHA256: strings.Repeat("0", 64)})
	if !errors.Is(err, ErrChecksum) {
		t.Fatalf("err = %v, want ErrChecksum", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("files left after mismatch: %v", entries)
	}
}

func TestCancelKeepsPartialAndHTTPError(t *testing.T) {
	var hits atomic.Int32
	s := server(t, &hits)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Download(ctx, s.URL, t.TempDir(), "m.gguf", Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want Canceled", err)
	}
	bad := httptest.NewServer(http.NotFoundHandler())
	defer bad.Close()
	if _, err := Download(context.Background(), bad.URL, t.TempDir(), "m.gguf", Options{}); err == nil {
		t.Fatal("expected an error for 404")
	}
	for _, name := range []string{"", "../x", "a/b", ".."} {
		if _, err := Download(context.Background(), s.URL, t.TempDir(), name, Options{}); err == nil {
			t.Errorf("file name %q accepted", name)
		}
	}
}

func TestTokenHeader(t *testing.T) {
	var auth atomic.Value
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		w.Write([]byte("x"))
	}))
	defer s.Close()
	if _, err := Download(context.Background(), s.URL, t.TempDir(), "m.gguf", Options{Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	if auth.Load() != "Bearer tok" {
		t.Fatalf("Authorization = %v", auth.Load())
	}
}
