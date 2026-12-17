// Package irconfig defines the document understood by IR API and Gateway.
// The storage service preserves the original JSON text.
package irconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	SecretName      = "IR/SOURCE_CONFIGURATION"
	MaxBytes        = 64 << 10
	MaxRequestBytes = 512 << 10
	TokenHeader     = "X-IR-Config-Token"
)

var ErrInvalid = errors.New("configuration must be a JSON array of objects with unique nonempty names and string fields, at most 64 KiB")

// IndexEntry is one project-allowed index or index-name glob.
// DocumentIDField is empty when the source default applies.
type IndexEntry struct {
	Name            string
	DocumentIDField string
}

// Config is a parsed source configuration. Values holds string fields only.
// Indexes holds the indexes array for each source that declared one.
type Config struct {
	Values  map[string]map[string]string
	Indexes map[string][]IndexEntry
}

type Metadata struct {
	SecretID   string     `json:"-"`
	Configured bool       `json:"configured"`
	Version    int32      `json:"version"`
	UpdatedAt  *time.Time `json:"updated_at,omitempty"`
}

type Document struct {
	Metadata
	Value   string                       `json:"value"`
	Values  map[string]map[string]string `json:"-"`
	Indexes map[string][]IndexEntry      `json:"-"`
}

// Parse rejects duplicate decoded keys and source names, including escaped spellings.
// An indexes array is accepted and omitted from the returned string map; use ParseConfig to read it.
func Parse(raw []byte) (map[string]map[string]string, error) {
	config, err := ParseConfig(raw)
	if err != nil {
		return nil, err
	}
	return config.Values, nil
}

// ParseConfig accepts the same document as Parse and also returns each source indexes array.
func ParseConfig(raw []byte) (Config, error) {
	if !utf8.Valid(raw) {
		return Config{}, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	t, err := d.Token()
	if err != nil || t != json.Delim('[') {
		return Config{}, ErrInvalid
	}
	sources := map[string]map[string]string{}
	indexes := map[string][]IndexEntry{}
	for d.More() {
		t, err = d.Token()
		if err != nil || t != json.Delim('{') {
			return Config{}, ErrInvalid
		}
		values := map[string]string{}
		var sourceIndexes []IndexEntry
		hasIndexes := false
		for d.More() {
			t, err = d.Token()
			key, ok := t.(string)
			if err != nil || !ok {
				return Config{}, ErrInvalid
			}
			if _, exists := values[key]; exists || (key == "indexes" && hasIndexes) {
				return Config{}, ErrInvalid
			}
			if key == "indexes" {
				sourceIndexes, err = parseIndexes(d)
				if err != nil {
					return Config{}, err
				}
				hasIndexes = true
				continue
			}
			t, err = d.Token()
			value, ok := t.(string)
			if err != nil || !ok {
				return Config{}, ErrInvalid
			}
			values[key] = value
		}
		if t, err = d.Token(); err != nil || t != json.Delim('}') {
			return Config{}, ErrInvalid
		}
		if hasIndexes {
			if _, exists := values["index"]; exists {
				return Config{}, ErrInvalid
			}
			if _, exists := values["document_id_field"]; exists {
				return Config{}, ErrInvalid
			}
		}
		name := values["name"]
		if strings.TrimSpace(name) == "" {
			return Config{}, ErrInvalid
		}
		if _, exists := sources[name]; exists {
			return Config{}, ErrInvalid
		}
		delete(values, "name")
		sources[name] = values
		if hasIndexes {
			indexes[name] = sourceIndexes
		}
	}
	if t, err = d.Token(); err != nil || t != json.Delim(']') {
		return Config{}, ErrInvalid
	}
	if d.Decode(new(any)) != io.EOF {
		return Config{}, ErrInvalid
	}
	var compact bytes.Buffer
	if json.Compact(&compact, raw) != nil || compact.Len() > MaxBytes {
		return Config{}, ErrInvalid
	}
	return Config{Values: sources, Indexes: indexes}, nil
}

func parseIndexes(d *json.Decoder) ([]IndexEntry, error) {
	token, err := d.Token()
	if err != nil || token != json.Delim('[') {
		return nil, ErrInvalid
	}
	entries := []IndexEntry{}
	seen := map[string]struct{}{}
	for d.More() {
		token, err = d.Token()
		if err != nil || token != json.Delim('{') {
			return nil, ErrInvalid
		}
		fields := map[string]string{}
		for d.More() {
			token, err = d.Token()
			key, ok := token.(string)
			if err != nil || !ok || (key != "name" && key != "document_id_field") {
				return nil, ErrInvalid
			}
			if _, exists := fields[key]; exists {
				return nil, ErrInvalid
			}
			token, err = d.Token()
			value, ok := token.(string)
			if err != nil || !ok {
				return nil, ErrInvalid
			}
			fields[key] = value
		}
		if token, err = d.Token(); err != nil || token != json.Delim('}') {
			return nil, ErrInvalid
		}
		name := strings.TrimSpace(fields["name"])
		if name == "" {
			return nil, ErrInvalid
		}
		if _, exists := seen[name]; exists {
			return nil, ErrInvalid
		}
		seen[name] = struct{}{}
		entries = append(entries, IndexEntry{Name: name, DocumentIDField: strings.TrimSpace(fields["document_id_field"])})
		if len(entries) > 32 {
			return nil, ErrInvalid
		}
	}
	if token, err = d.Token(); err != nil || token != json.Delim(']') || len(entries) == 0 {
		return nil, ErrInvalid
	}
	return entries, nil
}
