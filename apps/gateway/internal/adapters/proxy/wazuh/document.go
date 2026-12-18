package wazuh

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/sb0rka/ir/apps/gateway/internal/domain"
)

// document is a Wazuh _source read by path. Numbers and booleans become strings,
// so one numeric eventID does not reject the page.
type document struct {
	values map[string]any
}

func parseDocument(raw json.RawMessage) (document, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return document{values: map[string]any{}}, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var values map[string]any
	if err := decoder.Decode(&values); err != nil {
		return document{}, &domain.UpstreamError{StatusCode: 502, Message: "Wazuh response is invalid"}
	}
	if values == nil {
		values = map[string]any{}
	}
	return document{values: values}, nil
}

func (doc document) get(path string) any {
	var current any = doc.values
	for _, part := range strings.Split(path, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = object[part]
	}
	return current
}

func (doc document) str(path string) string {
	text, _ := scalarString(doc.get(path))
	return text
}

func (doc document) strs(path string) []string {
	switch value := doc.get(path).(type) {
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			if text, ok := scalarString(item); ok {
				out = append(out, text)
			}
		}
		return out
	default:
		if text, ok := scalarString(value); ok && text != "" {
			return []string{text}
		}
		return nil
	}
}

func (doc document) long(path string) (int64, bool) {
	switch value := doc.get(path).(type) {
	case json.Number:
		parsed, err := value.Int64()
		return parsed, err == nil
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		return parsed, err == nil
	case float64:
		return int64(value), value == float64(int64(value))
	default:
		return 0, false
	}
}

func (doc document) float(path string) (float64, bool) {
	switch value := doc.get(path).(type) {
	case json.Number:
		parsed, err := value.Float64()
		return parsed, err == nil
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		return parsed, err == nil
	case float64:
		return value, true
	default:
		return 0, false
	}
}

// addStoredFields copies every stored leaf onto the event. Catalog attributes
// keep their typed values. A longer stored string replaces a shortened copy.
func addStoredFields(attrs map[string]any, doc document) {
	stored := map[string]any{}
	flattenStored("", doc.values, stored)
	for key, value := range stored {
		existing, exists := attrs[key]
		if !exists {
			attrs[key] = value
			continue
		}
		previous, prevOK := existing.(string)
		next, nextOK := value.(string)
		if prevOK && nextOK && len(next) > len(previous) {
			attrs[key] = next
		}
	}
}

func flattenStored(prefix string, value any, out map[string]any) {
	switch item := value.(type) {
	case map[string]any:
		for key, child := range item {
			path := key
			if prefix != "" {
				path = prefix + "." + key
			}
			flattenStored(path, child, out)
		}
	case []any:
		if prefix == "" {
			return
		}
		if encoded, err := json.Marshal(item); err == nil {
			out[prefix] = string(encoded)
		}
		for index, child := range item {
			flattenStored(prefix+"."+strconv.Itoa(index), child, out)
		}
	default:
		if prefix == "" {
			return
		}
		if text, ok := scalarString(item); ok {
			out[prefix] = text
		}
	}
}

func scalarString(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case json.Number:
		return v.String(), true
	case bool:
		return strconv.FormatBool(v), true
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	default:
		return "", false
	}
}
