package wazuh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/sb0rka/ir/apps/gateway/internal/capability"
	"github.com/sb0rka/ir/apps/gateway/internal/domain"
	"github.com/sb0rka/ir/apps/gateway/internal/proxy"
)

const SourceCode = "wazuh"
const CredentialSelector = "WAZUH_BASIC"
const DefaultIndexPattern = "wazuh-alerts-*"
const DefaultDocumentIDField = "_id"
const pitKeepAlive = "5m"
const maxResponseBytes = 8 << 20

type ClientConfig struct {
	HTTP proxy.HTTPClientConfig
	Now  func() time.Time
}

type Client struct {
	http *proxy.HTTPClient
	now  func() time.Time
}

type pointInTime struct {
	ID        string `json:"id"`
	KeepAlive string `json:"keep_alive"`
}

var indexPatternSyntax = regexp.MustCompile(`^[a-z0-9][a-z0-9.*_-]*$`)
var documentFieldSyntax = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.]*$`)

func NewClient(cfg ClientConfig) (*Client, error) {
	backend, err := proxy.NewHTTPClient(cfg.HTTP)
	if err != nil {
		return nil, err
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Client{http: backend, now: cfg.Now}, nil
}

func configuredScopes(access capability.Access) ([]capability.IndexScope, error) {
	if len(access.Indices) == 0 {
		return nil, sourceRequestError("source_unavailable", "Wazuh index is not configured for this project")
	}
	scopes := make([]capability.IndexScope, len(access.Indices))
	seen := map[string]struct{}{}
	for i, scope := range access.Indices {
		if err := ValidateIndexSettings(scope.Pattern, scope.DocumentIDField); err != nil {
			return nil, sourceRequestError("source_unavailable", "Wazuh index configuration is invalid")
		}
		if _, exists := seen[scope.Pattern]; exists {
			return nil, sourceRequestError("source_unavailable", "Wazuh index configuration is invalid")
		}
		seen[scope.Pattern] = struct{}{}
		scopes[i] = scope
	}
	return scopes, nil
}

// resolveIndexScope returns the requested allowlist entry, or the first entry when requested is empty.
func resolveIndexScope(access capability.Access, requested string) (capability.IndexScope, error) {
	scopes, err := configuredScopes(access)
	if err != nil {
		return capability.IndexScope{}, err
	}
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return scopes[0], nil
	}
	for _, scope := range scopes {
		if scope.Pattern == requested {
			return scope, nil
		}
	}
	return capability.IndexScope{}, sourceRequestError("invalid_source_request", "requested index is not configured for this project")
}

func (client *Client) doJSON(ctx context.Context, access capability.Access, method, endpoint string, query url.Values, body, dest any) error {
	if access.Basic == nil || access.Cookie != "" {
		return sourceRequestError("source_unavailable", "source credentials are not configured for this project")
	}
	var encoded []byte
	var err error
	if body != nil {
		encoded, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	target := client.http.BaseURL.ResolveReference(&url.URL{Path: endpoint, RawQuery: query.Encode()})
	req, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(encoded))
	if err != nil {
		return &ResponseError{Message: "invalid source request"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.SetBasicAuth(access.Basic.Username, access.Basic.Password)
	response, err := client.http.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var ne net.Error
		result := &TransportError{Operation: "request"}
		if errors.As(err, &ne) {
			result.TimedOut = ne.Timeout()
			result.TemporaryFailure = ne.Temporary()
		}
		return result
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return &domain.UpstreamError{StatusCode: response.StatusCode, Message: "Wazuh source request failed"}
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &TransportError{Operation: "read"}
	}
	if len(raw) > maxResponseBytes {
		return &domain.UpstreamError{StatusCode: 502, Message: "Wazuh response is too large"}
	}
	if dest == nil {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decodeErr := decoder.Decode(dest); decodeErr != nil {
		var mismatch *json.UnmarshalTypeError
		if errors.As(decodeErr, &mismatch) {
			return &domain.UpstreamError{StatusCode: 502, Message: "Wazuh response field type is invalid: " + mismatch.Field}
		}
		return &domain.UpstreamError{StatusCode: 502, Message: "Wazuh response is invalid"}
	}
	if decoder.Decode(new(any)) != io.EOF {
		return &domain.UpstreamError{StatusCode: 502, Message: "Wazuh response is invalid"}
	}
	return nil
}

func (client *Client) openPIT(ctx context.Context, access capability.Access, scope capability.IndexScope) (string, error) {
	var response struct {
		ID     string `json:"pit_id"`
		Shards struct {
			Failed int `json:"failed"`
		} `json:"_shards"`
	}
	err := client.doJSON(ctx, access, http.MethodPost, scope.Pattern+"/_search/point_in_time", url.Values{"keep_alive": {pitKeepAlive}}, nil, &response)
	if err != nil {
		return "", err
	}
	if response.ID == "" || len(response.ID) > 128<<10 || response.Shards.Failed != 0 {
		if response.ID != "" {
			_ = client.closePIT(ctx, access, response.ID)
		}
		return "", &domain.UpstreamError{StatusCode: 502, Message: "Wazuh snapshot is unavailable"}
	}
	return response.ID, nil
}

func (client *Client) closePIT(ctx context.Context, access capability.Access, id string) error {
	return client.doJSON(ctx, access, http.MethodDelete, "_search/point_in_time", nil, struct {
		IDs []string `json:"pit_id"`
	}{[]string{id}}, nil)
}

func (client *Client) search(ctx context.Context, access capability.Access, body searchRequest, scope capability.IndexScope) (searchResponse, error) {
	var response searchResponse
	endpoint := scope.Pattern + "/_search"
	if body.PIT != nil {
		endpoint = "_search"
	}
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline).Milliseconds()
		if remaining > 0 {
			body.Timeout = fmt.Sprintf("%dms", remaining)
		}
	}
	err := client.doJSON(ctx, access, http.MethodPost, endpoint, nil, body, &response)
	var upstream *domain.UpstreamError
	if body.PIT != nil && errors.As(err, &upstream) && upstream.StatusCode == 404 {
		return response, sourceRequestError("invalid_cursor", "source search snapshot expired; start a new search")
	}
	return response, err
}

// resolveIndices reads _resolve/index for one pattern. A 403 or 404 means this
// pattern is not expandable by the project role; the caller keeps the other
// patterns and the manually stored value. The response may be an array of
// named objects or a map keyed by name, depending on the indexer version.
func (client *Client) resolveIndices(ctx context.Context, access capability.Access, pattern string) (items []domain.SourceIndex, denied bool, err error) {
	var response struct {
		Indices     json.RawMessage `json:"indices"`
		Aliases     json.RawMessage `json:"aliases"`
		DataStreams json.RawMessage `json:"data_streams"`
	}
	err = client.doJSON(ctx, access, http.MethodGet, "_resolve/index/"+pattern, url.Values{"expand_wildcards": {"open"}}, nil, &response)
	var upstream *domain.UpstreamError
	if errors.As(err, &upstream) && (upstream.StatusCode == http.StatusForbidden || upstream.StatusCode == http.StatusNotFound) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	indexes, err := namesFromResolve(response.Indices)
	if err != nil {
		return nil, false, &domain.UpstreamError{StatusCode: 502, Message: "Wazuh index list is invalid"}
	}
	aliases, err := namesFromResolve(response.Aliases)
	if err != nil {
		return nil, false, &domain.UpstreamError{StatusCode: 502, Message: "Wazuh index list is invalid"}
	}
	streams, err := namesFromResolve(response.DataStreams)
	if err != nil {
		return nil, false, &domain.UpstreamError{StatusCode: 502, Message: "Wazuh index list is invalid"}
	}
	items = make([]domain.SourceIndex, 0, len(indexes)+len(aliases)+len(streams))
	for _, name := range indexes {
		items = append(items, domain.SourceIndex{Name: name, Kind: "index"})
	}
	for _, name := range aliases {
		items = append(items, domain.SourceIndex{Name: name, Kind: "alias"})
	}
	for _, name := range streams {
		items = append(items, domain.SourceIndex{Name: name, Kind: "data_stream"})
	}
	return items, false, nil
}

func namesFromResolve(raw json.RawMessage) ([]string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if raw[0] == '[' {
		var named []struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &named); err != nil {
			return nil, err
		}
		names := make([]string, 0, len(named))
		for _, item := range named {
			if item.Name != "" {
				names = append(names, item.Name)
			}
		}
		return names, nil
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(object))
	for name := range object {
		if name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

func (client *Client) validateIndex(index, pattern string) error {
	matched, err := path.Match(pattern, index)
	if err != nil || !matched || strings.ContainsAny(index, "/\\,*?[]\r\n\x00") || strings.Contains(index, "..") {
		return sourceRequestError("invalid_source_ref", "source event index is outside the configured alerts pattern")
	}
	return nil
}

func (client *Client) validateIndexAny(index string, scopes []capability.IndexScope) error {
	var last error
	for _, scope := range scopes {
		if err := client.validateIndex(index, scope.Pattern); err == nil {
			return nil
		} else {
			last = err
		}
	}
	if last != nil {
		return last
	}
	return sourceRequestError("invalid_source_ref", "source event index is outside the configured alerts pattern")
}

func (client *Client) validateRef(id, pattern string) (string, string, error) {
	index, document, ok := strings.Cut(id, "/")
	if !ok || document == "" || len(document) > 512 || strings.ContainsAny(document, "\r\n\x00") {
		return "", "", sourceRequestError("invalid_source_ref", "Wazuh source event ID is invalid")
	}
	if err := client.validateIndex(index, pattern); err != nil {
		return "", "", err
	}
	return index, document, nil
}

func (client *Client) validateRefAny(id string, scopes []capability.IndexScope) (string, string, error) {
	index, document, ok := strings.Cut(id, "/")
	if !ok || document == "" || len(document) > 512 || strings.ContainsAny(document, "\r\n\x00") {
		return "", "", sourceRequestError("invalid_source_ref", "Wazuh source event ID is invalid")
	}
	if err := client.validateIndexAny(index, scopes); err != nil {
		return "", "", err
	}
	return index, document, nil
}

func sourceRequestError(code, message string) error {
	return &domain.RequestError{Code: code, Message: message}
}
func translateError(err error) error {
	var request *RequestError
	if errors.As(err, &request) {
		return sourceRequestError("invalid_source_request", request.Message)
	}
	var response *ResponseError
	if errors.As(err, &response) {
		return &domain.UpstreamError{StatusCode: 502, Message: "Wazuh source response is invalid"}
	}
	return err
}

func ValidateIndexSettings(pattern, documentField string) error {
	if !indexPatternSyntax.MatchString(pattern) || strings.Contains(pattern, "..") {
		return errors.New("invalid Wazuh alerts index pattern")
	}
	if !documentFieldSyntax.MatchString(documentField) {
		return errors.New("invalid Wazuh document ID field")
	}
	return nil
}
