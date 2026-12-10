package sources

import (
	"testing"

	"github.com/sb0rka/ir/apps/gateway/internal/adapters/proxy/wazuh"
)

func TestConfigurationCookieSelection(t *testing.T) {
	catalog, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	valid := map[string]map[string]string{
		"pt-maxpatrol-siem": {"CorePortalCookie": "core", "idsrv.session": "session", "idsrv": "id", "IncidentManagementPortalCookie": "portal", "sessionid": "wrong-source", "csrftoken": "wrong-source", "Authorization": "must-not-forward"},
		"pt-nad":            {"sessionid": "nad", "csrftoken": "csrf", "CorePortalCookie": "wrong-source"},
		"wazuh":             {"username": "reader", "password": "secret", "index": "bench-events-*", "document_id_field": "id", "base_url": "https://ignored.example"},
	}
	access, err := catalog.ResolveCredentials(valid, PTMaxPatrolCookie, PTNADCookie, wazuh.CredentialSelector)
	if err != nil {
		t.Fatal(err)
	}
	if access[PTMaxPatrolCookie].Cookie != "CorePortalCookie=core; idsrv.session=session; idsrv=id; IncidentManagementPortalCookie=portal" || access[PTNADCookie].Cookie != "sessionid=nad; csrftoken=csrf" {
		t.Fatal(access)
	}
	if access[wazuh.CredentialSelector].Basic == nil || access[wazuh.CredentialSelector].Basic.Username != "reader" || access[wazuh.CredentialSelector].Index == nil || access[wazuh.CredentialSelector].Index.Pattern != "bench-events-*" || access[wazuh.CredentialSelector].Index.DocumentIDField != "id" {
		t.Fatalf("wazuh access = %#v", access[wazuh.CredentialSelector])
	}
	if access[PTMaxPatrolCookie].Basic != nil || access[wazuh.CredentialSelector].Cookie != "" {
		t.Fatal("credential kinds were mixed")
	}
	for _, bad := range []string{"x; injected=y", "x\r\nInjected: y", "x y", "\"quoted\"", " x", "x ", "\tx"} {
		valid["pt-maxpatrol-siem"]["CorePortalCookie"] = bad
		if _, err := catalog.ResolveCredentials(valid, PTMaxPatrolCookie); err == nil {
			t.Fatal("invalid cookie accepted")
		}
	}
	if _, err := catalog.ResolveCredentials(map[string]map[string]string{"pt-nad": {"sessionid": "only"}}, PTNADCookie); err == nil {
		t.Fatal("partial NAD credentials accepted")
	}
	if _, err := catalog.ResolveCredentials(map[string]map[string]string{"pt-maxpatrol-siem": {"sessionid": "session", "csrftoken": "csrf"}}, PTNADCookie); err == nil {
		t.Fatal("credentials from another source accepted")
	}
}

func TestWazuhIndexDefaultsAndRejection(t *testing.T) {
	catalog, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	access, err := catalog.ResolveCredentials(map[string]map[string]string{"wazuh": {"username": "reader", "password": "secret"}}, wazuh.CredentialSelector)
	if err != nil || access[wazuh.CredentialSelector].Index.Pattern != wazuh.DefaultIndexPattern || access[wazuh.CredentialSelector].Index.DocumentIDField != wazuh.DefaultDocumentIDField {
		t.Fatal(access, err)
	}
	for _, fields := range []map[string]string{
		{"username": "reader", "password": "secret", "index": "*"},
		{"username": "reader", "password": "secret", "index": "../secret"},
		{"username": "reader", "password": "secret", "index": ".kibana"},
		{"username": "reader", "password": "secret", "document_id_field": "id field"},
		{"username": "read:er", "password": "secret"},
		{"password": "secret"},
	} {
		if _, err := catalog.ResolveCredentials(map[string]map[string]string{"wazuh": fields}, wazuh.CredentialSelector); err == nil {
			t.Fatalf("accepted %#v", fields)
		}
	}
}
