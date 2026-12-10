package transport

import (
	"net/http"
	"testing"
)

func TestGatewayProxyAllowsSourceIndexList(t *testing.T) {
	if !gatewayOperationAllowed(http.MethodGet, "/api/v1/sources/wazuh/indices") {
		t.Fatal("index list was blocked")
	}
	if gatewayOperationAllowed(http.MethodPost, "/api/v1/sources/wazuh/indices") || gatewayOperationAllowed(http.MethodGet, "/api/v1/sources/wazuh/indices/extra") {
		t.Fatal("index list allowlist was wider than the read operation")
	}
}
