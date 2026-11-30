// Package catalog describes curated GGUF models and recommends the ones a machine can run.
//
// The catalog is plain data (JSON): puna embeds a default so it works offline, and an
// application can load its own list with Load. Recommend ranks entries against a
// hardware.Info using file size, KV-cache size and memory-bandwidth based speed estimates.
package catalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// Entry is one downloadable model.
type Entry struct {
	ID           string   `json:"id"`      // stable short name, e.g. "smollm2-135m-instruct-q4"
	Name         string   `json:"name"`    // human readable
	Family       string   `json:"family"`  // e.g. "SmolLM2"
	ParamsB      float64  `json:"paramsB"` // parameters in billions
	Quant        string   `json:"quant"`   // e.g. "Q4_K_M"
	Tags         []string `json:"tags"`    // "chat", "coder", "tiny", ...
	License      string   `json:"license"` // SPDX id or license name
	Commercial   bool     `json:"commercial"`
	ContextTrain int      `json:"contextTrain"` // maximum context the model was trained for
	// KVBytesPerToken is the KV-cache cost of one context token (f16 cache).
	KVBytesPerToken int64  `json:"kvBytesPerToken"`
	SizeBytes       int64  `json:"sizeBytes"`
	URL             string `json:"url"`
	SHA256          string `json:"sha256"`
	File            string `json:"file"` // file name to save as
	Notes           string `json:"notes,omitempty"`
}

// Catalog is a list of entries.
type Catalog struct {
	Version int     `json:"version"`
	Entries []Entry `json:"entries"`
}

//go:embed catalog.json
var defaultJSON []byte

// Default returns the catalog embedded in puna.
func Default() *Catalog {
	c, err := Load(strings.NewReader(string(defaultJSON)))
	if err != nil {
		panic("puna/catalog: embedded catalog is invalid: " + err.Error())
	}
	return c
}

// Load reads and validates a catalog from JSON.
func Load(r io.Reader) (*Catalog, error) {
	var c Catalog
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate checks that every entry is complete and ids are unique.
func (c *Catalog) Validate() error {
	seen := map[string]bool{}
	for i, e := range c.Entries {
		where := fmt.Sprintf("catalog: entry %d (%q)", i, e.ID)
		switch {
		case e.ID == "":
			return fmt.Errorf("catalog: entry %d has no id", i)
		case seen[e.ID]:
			return fmt.Errorf("%s: duplicate id", where)
		case e.URL == "" || e.File == "":
			return fmt.Errorf("%s: url and file are required", where)
		case len(e.SHA256) != 64:
			return fmt.Errorf("%s: sha256 must be 64 hex characters", where)
		case e.SizeBytes <= 0 || e.ParamsB <= 0:
			return fmt.Errorf("%s: sizeBytes and paramsB must be positive", where)
		case e.KVBytesPerToken <= 0 || e.ContextTrain <= 0:
			return fmt.Errorf("%s: kvBytesPerToken and contextTrain must be positive", where)
		case strings.ContainsAny(e.File, `/\`):
			return fmt.Errorf("%s: file must be a plain file name", where)
		}
		seen[e.ID] = true
	}
	return nil
}

// Get returns the entry with the given id.
func (c *Catalog) Get(id string) (Entry, bool) {
	for _, e := range c.Entries {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// HasTag reports whether the entry carries the tag.
func (e Entry) HasTag(tag string) bool {
	for _, t := range e.Tags {
		if t == tag {
			return true
		}
	}
	return false
}
