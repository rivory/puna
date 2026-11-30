// Command catalogcheck verifies the embedded model catalog against Hugging Face: every
// entry's URL must exist and report the size and sha256 recorded in catalog.json.
//
//	go run ./internal/tools/catalogcheck
//
// It exits with status 1 when an entry drifted or cannot be checked. It uses the
// X-Linked-Size and X-Linked-ETag headers Hugging Face sends on the redirect of a file URL
// (the ETag of a large file is its sha256), so no model is downloaded.
package main

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rivory/puna/catalog"
)

func main() {
	client := &http.Client{
		Timeout: 30 * time.Second,
		// The headers we need are on the first response, the redirect to the CDN.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	bad := 0
	for _, e := range catalog.Default().Entries {
		if err := check(client, e); err != nil {
			fmt.Printf("FAIL %-28s %v\n", e.ID, err)
			bad++
			continue
		}
		fmt.Printf("ok   %s\n", e.ID)
	}
	if bad > 0 {
		fmt.Printf("\n%d entries drifted or could not be checked\n", bad)
		os.Exit(1)
	}
}

func check(c *http.Client, e catalog.Entry) error {
	var resp *http.Response
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		resp, err = c.Head(e.URL)
		if err == nil && resp.StatusCode < 500 {
			break
		}
		time.Sleep(time.Duration(attempt+1) * 2 * time.Second)
	}
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", resp.Status)
	}
	size, err := strconv.ParseInt(resp.Header.Get("X-Linked-Size"), 10, 64)
	if err != nil {
		return fmt.Errorf("no X-Linked-Size header (not a Hugging Face LFS file?)")
	}
	sum := strings.Trim(resp.Header.Get("X-Linked-ETag"), `"`)
	switch {
	case size != e.SizeBytes:
		return fmt.Errorf("size is now %d, catalog has %d", size, e.SizeBytes)
	case !strings.EqualFold(sum, e.SHA256):
		return fmt.Errorf("sha256 is now %s, catalog has %s", sum, e.SHA256)
	}
	return nil
}
