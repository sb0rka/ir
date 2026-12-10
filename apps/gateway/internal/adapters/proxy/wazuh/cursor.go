package wazuh

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"

	"github.com/sb0rka/ir/apps/gateway/internal/capability"
)

// Provider cursors travel only inside the service's authenticated event cursor.
type providerCursor struct {
	Version int    `json:"v"`
	Scope   string `json:"scope"`
	PIT     string `json:"pit"`
	Sort    []any  `json:"sort,omitempty"`
	Total   *int64 `json:"total,omitempty"`
}

func scopeBinding(scope capability.IndexScope) string {
	sum := sha256.Sum256([]byte(scope.Pattern + "\x00" + scope.DocumentIDField))
	return hex.EncodeToString(sum[:])
}

func encodeProviderCursor(cursor providerCursor) (string, error) {
	raw, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
func decodeProviderCursor(raw string) (providerCursor, error) {
	var cursor providerCursor
	if len(raw) > 256<<10 {
		return cursor, sourceRequestError("invalid_cursor", "cursor is invalid")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return cursor, sourceRequestError("invalid_cursor", "cursor is invalid")
	}
	d := json.NewDecoder(bytes.NewReader(decoded))
	d.UseNumber()
	d.DisallowUnknownFields()
	if d.Decode(&cursor) != nil || d.Decode(new(any)) != io.EOF || cursor.Version != 2 || cursor.Scope == "" || cursor.PIT == "" || len(cursor.PIT) > 128<<10 || len(cursor.Sort) > 12 {
		return providerCursor{}, sourceRequestError("invalid_cursor", "cursor is invalid")
	}
	for _, v := range cursor.Sort {
		switch v.(type) {
		case nil, string, json.Number, bool:
		default:
			return providerCursor{}, sourceRequestError("invalid_cursor", "cursor is invalid")
		}
	}
	return cursor, nil
}
