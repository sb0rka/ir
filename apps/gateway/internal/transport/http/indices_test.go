package httptransport

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sb0rka/ir/apps/gateway/api"
	"github.com/sb0rka/ir/apps/gateway/internal/adapters/proxy/wazuh"
	"github.com/sb0rka/ir/apps/gateway/internal/capability"
	"github.com/sb0rka/ir/apps/gateway/internal/config"
	gatewayproxy "github.com/sb0rka/ir/apps/gateway/internal/proxy"
	"github.com/sb0rka/ir/apps/gateway/internal/registry"
	"github.com/sb0rka/ir/apps/gateway/internal/service"
)

func TestListSourceIndices(t *testing.T) {
	var calls atomic.Int32
	indexer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if strings.Contains(r.URL.Path, "wazuh-alerts") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, `{"indices":[{"name":"bench-events-otrf-apt29-day1","attributes":["open"]},{"name":".security","attributes":["open"]}],"aliases":[],"data_streams":[]}`)
	}))
	defer indexer.Close()
	provider, err := wazuh.NewProvider(wazuh.ClientConfig{HTTP: gatewayproxy.HTTPClientConfig{BaseURL: indexer.URL, Timeout: time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	reg, err := registry.New(provider)
	if err != nil {
		t.Fatal(err)
	}
	secrets := &indexSecretFixture{project: "aabbccddee"}
	svc := service.New(reg, secrets, time.Second, time.Second)
	handler := apiHandler(newGatewayServer(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), svc))

	ok := exportRequest(t, handler, http.MethodGet, "/api/v1/sources/wazuh/indices", "aabbccddee", "")
	if ok.Code != http.StatusOK {
		t.Fatalf("success = %d %s", ok.Code, ok.Body.String())
	}
	var body api.SourceIndexList
	if err := json.Unmarshal(ok.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Selected != "bench-events-otrf-apt29-day1" || len(body.Items) != 1 || body.Items[0].Name != "bench-events-otrf-apt29-day1" {
		t.Fatalf("body = %#v", body)
	}
	if strings.Contains(ok.Body.String(), ".security") || strings.Contains(ok.Body.String(), "secret") {
		t.Fatal("response exposed a hidden index or credential")
	}

	before := calls.Load()
	foreign := exportRequest(t, handler, http.MethodGet, "/api/v1/sources/wazuh/indices", "1122334455", "")
	unknown := exportRequest(t, handler, http.MethodGet, "/api/v1/sources/missing/indices", "aabbccddee", "")
	invalid := exportRequest(t, handler, http.MethodGet, "/api/v1/sources/wazuh/indices", "not-a-project", "")
	if foreign.Code != http.StatusForbidden || unknown.Code != http.StatusForbidden || invalid.Code != http.StatusBadRequest {
		t.Fatalf("foreign=%d unknown=%d invalid=%d", foreign.Code, unknown.Code, invalid.Code)
	}
	if calls.Load() != before {
		t.Fatal("rejected request reached the indexer")
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sources/wazuh/indices", nil)
	req.Header.Set("X-Project-ID", "aabbccddee")
	ctx := context.WithValue(req.Context(), agentAccessContextKey{}, agentRequestAccess{bearer: "s0_ir_agent_test", project: "aabbccddee"})
	ctx = context.WithValue(ctx, projectAccessKey{}, service.ProjectAccess{ProjectID: "aabbccddee", Bearer: "s0_ir_agent_test"})
	req = req.WithContext(ctx)
	agent := httptest.NewRecorder()
	newGatewayServer(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), svc).ListSourceIndices(agent, req, "wazuh", api.ListSourceIndicesParams{})
	if agent.Code != http.StatusForbidden || calls.Load() != before {
		t.Fatalf("agent = %d %s calls=%d", agent.Code, agent.Body.String(), calls.Load())
	}
}

type indexSecretFixture struct{ project string }

func (fixture *indexSecretFixture) Resolve(_ context.Context, bearer, project string, names ...string) (map[string]capability.Access, error) {
	if bearer == "" || project != fixture.project {
		return map[string]capability.Access{}, nil
	}
	access := capability.Access{
		Basic: &capability.BasicCredentials{Username: "reader", Password: "secret"},
		Indices: []capability.IndexScope{{Pattern: "bench-events-otrf-apt29-day1", DocumentIDField: "id"}},
	}
	result := map[string]capability.Access{}
	for _, name := range names {
		if name == wazuh.CredentialSelector {
			result[name] = access
		}
	}
	return result, nil
}
