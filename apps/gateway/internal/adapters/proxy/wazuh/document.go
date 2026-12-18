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
		if arrayOfObjects(item) {
			for index, child := range item {
				flattenStored(prefix+"."+strconv.Itoa(index), child, out)
			}
			return
		}
		if encoded, err := json.Marshal(item); err == nil {
			out[prefix] = string(encoded)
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

func arrayOfObjects(items []any) bool {
	for _, item := range items {
		switch item.(type) {
		case map[string]any, []any:
			return true
		}
	}
	return false
}

// suppressEchoedFields removes copies that repeat a value already shown under another name.
// The index document is unchanged. The same rules apply to every Wazuh index.
func suppressEchoedFields(attrs map[string]any, title string) {
	delete(attrs, "full_log")
	if sameText(attrs["@timestamp"], attrs["timestamp"]) {
		delete(attrs, "@timestamp")
	}
	if sameText(attrs["source.batch_id"], attrs["source_data_id"]) || sameText(attrs["source.batch_id"], attrs["id"]) {
		delete(attrs, "source.batch_id")
	}
	if sameText(attrs["id"], attrs["source_data_id"]) {
		delete(attrs, "id")
	}
	if sameText(attrs["data.system_name"], attrs["host.name"]) {
		delete(attrs, "data.system_name")
	}
	if sameText(attrs["rule.description"], title) {
		delete(attrs, "rule.description")
	}
	if hasPrefixKey(attrs, "data.win.eventdata.") {
		delete(attrs, "data.win.system.message")
	}
	if sameText(attrs["file.path"], syscallArgument(attrs, "pathname")) {
		delete(attrs, "file.path")
	}
	if sameText(attrs["otrf.original.channel"], attrs["data.win.system.channel"]) {
		delete(attrs, "otrf.original.channel")
	}
	if sameText(attrs["otrf.timestamps.@timestamp"], attrs["@timestamp"]) || sameText(attrs["otrf.timestamps.@timestamp"], attrs["timestamp"]) {
		delete(attrs, "otrf.timestamps.@timestamp")
	}
	if sameText(attrs["otrf.nxlog.eventReceivedTime"], attrs["otrf.timestamps.EventReceivedTime"]) {
		delete(attrs, "otrf.nxlog.eventReceivedTime")
	}
	if sameText(attrs["otrf.timestamps.UtcTime"], attrs["data.win.eventdata.utcTime"]) {
		delete(attrs, "otrf.timestamps.UtcTime")
	}
	for key, value := range attrs {
		leaf, ok := strings.CutPrefix(key, "normalized.")
		if !ok || !echoedByWindows(attrs, leaf, value) {
			continue
		}
		delete(attrs, key)
	}
}

func echoedByWindows(attrs map[string]any, leaf string, value any) bool {
	candidates := []string{"data.win.eventdata." + leaf, "data.win.system." + leaf}
	if strings.HasSuffix(leaf, "Guid") {
		candidates = append(candidates, "data.win.eventdata."+strings.TrimSuffix(leaf, "Guid")+"GUID")
	}
	if leaf == "executionProcessId" {
		candidates = append(candidates, "data.win.system.processID")
	}
	for _, path := range candidates {
		if sameText(attrs[path], value) {
			return true
		}
	}
	return false
}

func syscallArgument(attrs map[string]any, name string) any {
	for key, value := range attrs {
		if strings.HasPrefix(key, "syscall.args.") && strings.HasSuffix(key, ".name") && sameText(value, name) {
			return attrs[strings.TrimSuffix(key, ".name")+".value"]
		}
	}
	return nil
}

func hasPrefixKey(attrs map[string]any, prefix string) bool {
	for key := range attrs {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

func sameText(left, right any) bool {
	if left == nil || right == nil {
		return false
	}
	return strings.TrimSpace(toText(left)) == strings.TrimSpace(toText(right))
}

func toText(value any) string {
	switch item := value.(type) {
	case string:
		return item
	case json.Number:
		return item.String()
	case int:
		return strconv.Itoa(item)
	case int64:
		return strconv.FormatInt(item, 10)
	default:
		if text, ok := scalarString(item); ok {
			return text
		}
		return ""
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
