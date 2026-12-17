package wazuh

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sb0rka/ir/apps/gateway/internal/capability"
)

func TestResolveIndexScopeUsesAllowlist(t *testing.T) {
	access := capability.Access{Indices: []capability.IndexScope{
		{Pattern: "wazuh-alerts-*", DocumentIDField: "_id"},
		{Pattern: "bench-events-otrf-apt29-day1", DocumentIDField: "id"},
	}}
	scope, err := resolveIndexScope(access, "")
	if err != nil || scope.Pattern != "wazuh-alerts-*" || scope.DocumentIDField != "_id" {
		t.Fatal(scope, err)
	}
	scope, err = resolveIndexScope(access, "bench-events-otrf-apt29-day1")
	if err != nil || scope.DocumentIDField != "id" {
		t.Fatal(scope, err)
	}
	if _, err := resolveIndexScope(access, "other-index"); err == nil {
		t.Fatal("index outside the allowlist accepted")
	}
}

func TestSearchEventsUsesRequestedIndex(t *testing.T) {
	var path string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "_search/point_in_time") {
			path = r.URL.Path
		}
		if r.Method == http.MethodPost && strings.Contains(r.URL.Path, "_search/point_in_time") {
			_, _ = io.WriteString(w, `{"pit_id":"pit-1","_shards":{"failed":0}}`)
			return
		}
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{}`)
			return
		}
		_, _ = io.WriteString(w, `{"hits":{"total":{"value":0,"relation":"eq"},"hits":[]},"_shards":{"failed":0}}`)
	}))
	defer server.Close()
	provider := testProvider(t, server.URL)
	access := capability.Access{
		Basic: &capability.BasicCredentials{Username: "reader", Password: "secret"},
		Indices: []capability.IndexScope{
			{Pattern: "wazuh-alerts-*", DocumentIDField: "_id"},
			{Pattern: "bench-events-otrf-apt29-day1", DocumentIDField: "id"},
		},
	}
	request := capability.SearchEventsRequest{Limit: 1, Index: "bench-events-otrf-apt29-day1", TimeFrom: time.Date(2020, 5, 2, 2, 55, 0, 0, time.UTC), TimeTo: time.Date(2020, 5, 2, 3, 29, 0, 0, time.UTC)}
	_, err := provider.SearchEvents(context.Background(), access, request)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(path, "bench-events-otrf-apt29-day1") {
		t.Fatal(path)
	}
	request.Index = "secret-index"
	if _, err := provider.SearchEvents(context.Background(), access, request); err == nil {
		t.Fatal("unlisted index was queried")
	}
}

func TestValidateRefAnyAcceptsEveryConfiguredIndex(t *testing.T) {
	client := &Client{}
	scopes := []capability.IndexScope{{Pattern: "wazuh-alerts-*", DocumentIDField: "_id"}, {Pattern: "bench-events-otrf-apt29-day1", DocumentIDField: "id"}}
	if _, _, err := client.validateRefAny("bench-events-otrf-apt29-day1/abc", scopes); err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.validateRefAny("wazuh-alerts-4.x-2020.05.02/abc", scopes); err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.validateRefAny("other/abc", scopes); err == nil {
		t.Fatal("foreign index accepted")
	}
}
