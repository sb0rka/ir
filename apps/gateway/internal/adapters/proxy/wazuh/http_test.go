package wazuh

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sb0rka/ir/apps/gateway/internal/capability"
	"github.com/sb0rka/ir/apps/gateway/internal/domain"
	gatewayproxy "github.com/sb0rka/ir/apps/gateway/internal/proxy"
)

func TestSearchUsesProjectIndexAndRejectsForeignHitsAndCursors(t *testing.T) {
	const pattern = "bench-events-otrf-apt29-day1"
	var mu sync.Mutex
	var paths []string
	foreign := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "reader" || password != "secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mu.Lock()
		paths = append(paths, r.URL.Path)
		reject := foreign
		mu.Unlock()
		switch {
		case r.Method == http.MethodDelete && r.URL.Path == "/_search/point_in_time":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/_search/point_in_time"):
			if !strings.Contains(r.URL.Path, pattern) {
				t.Errorf("point in time path %s", r.URL.Path)
			}
			_, _ = io.WriteString(w, `{"pit_id":"pit-1","_shards":{"failed":0}}`)
		case strings.HasSuffix(r.URL.Path, "/_search"):
			if strings.Contains(r.URL.Path, "wazuh-alerts") {
				t.Errorf("search used the default index: %s", r.URL.Path)
			}
			index := pattern
			if reject {
				index = "other-index"
			}
			_, _ = io.WriteString(w, `{"_shards":{"failed":0},"hits":{"total":{"value":1,"relation":"eq"},"hits":[{"_index":"`+index+`","_id":"abc","sort":["2020-05-02T03:00:00.000Z","`+index+`","abc"],"_source":{"timestamp":"2020-05-02T03:00:00Z","rule":{"id":"1","level":3,"description":"test"}}}]}}`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
			http.Error(w, "unexpected", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	provider := testProvider(t, server.URL)
	access := testAccess(pattern)
	page, err := provider.SearchEvents(context.Background(), access, testSearchRequest(""))
	if err != nil || len(page.Events) != 1 || page.Events[0].Provenance.ExternalID != pattern+"/abc" {
		t.Fatalf("search = %#v %v", page.Events, err)
	}
	mu.Lock()
	foreign = true
	mu.Unlock()
	if _, err = provider.SearchEvents(context.Background(), access, testSearchRequest("")); err == nil {
		t.Fatal("foreign index was accepted")
	}
	cursor, err := encodeProviderCursor(providerCursor{Version: 2, Scope: scopeBinding(capability.IndexScope{Pattern: "wazuh-alerts-*", DocumentIDField: "id"}), PIT: "pit-other"})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	before := len(paths)
	mu.Unlock()
	_, err = provider.SearchEvents(context.Background(), access, testSearchRequest(cursor))
	var request *domain.RequestError
	if !errors.As(err, &request) || request.Code != "invalid_cursor" {
		t.Fatalf("cursor error = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(paths) != before {
		t.Fatal("foreign cursor reached the indexer")
	}
}

func TestListIndicesOmitsHiddenNamesAndTreatsForbiddenPatternsAsEmpty(t *testing.T) {
	const pattern = "bench-events-otrf-apt29-day1"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := r.BasicAuth(); !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if !strings.Contains(r.URL.Path, "_resolve/index/") {
			http.Error(w, "unexpected", http.StatusInternalServerError)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/*") || strings.HasSuffix(r.URL.EscapedPath(), "/%2A") || strings.Contains(r.URL.EscapedPath(), "wazuh-alerts") || strings.Contains(r.URL.Path, "denied-") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, `{"indices":[{"name":"`+pattern+`","attributes":["open"]},{"name":".kibana","attributes":["open"]}],"aliases":[],"data_streams":[]}`)
	}))
	defer server.Close()
	provider := testProvider(t, server.URL)
	items, err := provider.ListIndices(context.Background(), testAccess(pattern))
	if err != nil || len(items) != 1 || items[0].Name != pattern || items[0].Kind != "index" {
		t.Fatalf("indices = %#v %v", items, err)
	}
	items, err = provider.ListIndices(context.Background(), testAccess("denied-pattern"))
	if err != nil || len(items) != 0 {
		t.Fatalf("forbidden list = %#v %v", items, err)
	}
}

func testProvider(t *testing.T, baseURL string) *Provider {
	t.Helper()
	client, err := NewClient(ClientConfig{HTTP: gatewayproxy.HTTPClientConfig{BaseURL: baseURL, Timeout: time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	return &Provider{client: client}
}

func testAccess(pattern string) capability.Access {
	return capability.Access{
		Basic:   &capability.BasicCredentials{Username: "reader", Password: "secret"},
		Indices: []capability.IndexScope{{Pattern: pattern, DocumentIDField: "id"}},
	}
}

func testSearchRequest(cursor string) capability.SearchEventsRequest {
	return capability.SearchEventsRequest{
		Limit:    1,
		TimeFrom: time.Date(2020, 5, 2, 0, 0, 0, 0, time.UTC),
		TimeTo:   time.Date(2020, 5, 3, 0, 0, 0, 0, time.UTC),
		Cursor:   cursor,
	}
}
