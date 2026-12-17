package common

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sb0rka/ir/packages/common/irconfig"
)

func TestConfigurationJSONContract(t *testing.T) {
	for _, raw := range []string{`null`, `{}`, `[null]`, `[[]]`, `[{}]`, `[{"name":""}]`, `[{"name":"  "}]`, `[{"name":1}]`, `[{"name":"pt-nad","a":null}]`, `[{"name":"pt-nad","a":1}]`, `[{"name":"pt-nad","a":{}}]`, `[{"name":"pt-nad","a":[]}]`, `[{"name":"pt-nad","a":"x","\u0061":"y"}]`, `[{"name":"pt-nad","\u006eame":"other"}]`, `[{"name":"pt-nad"},{"name":"pt-\u006ead"}]`, `[{"name":"pt-nad"},]`, `[{"name":"pt-nad",}]`, `[{"name":"pt-nad"}] {}`} {
		if _, err := irconfig.Parse([]byte(raw)); err == nil {
			t.Errorf("accepted invalid source array %s", raw)
		}
	}
	values, err := irconfig.Parse([]byte(`[{"name":"pt-maxpatrol-siem"," CorePortalCookie ":"  exact value  ","__proto__":"preserved"},{"name":"pt-nad","sessionid":"nad"}]`))
	if err != nil || values["pt-maxpatrol-siem"][" CorePortalCookie "] != "  exact value  " || values["pt-maxpatrol-siem"]["__proto__"] != "preserved" || values["pt-nad"]["sessionid"] != "nad" {
		t.Fatal("string contents changed", err)
	}
	if empty, err := irconfig.Parse([]byte(`[]`)); err != nil || len(empty) != 0 {
		t.Fatal("empty source array rejected", err)
	}
	for _, raw := range []string{
		`[{"name":"wazuh","indexes":[]}]`,
		`[{"name":"wazuh","indexes":[{"document_id_field":"id"}]}]`,
		`[{"name":"wazuh","indexes":[{"name":"  "}]}]`,
		`[{"name":"wazuh","indexes":[{"name":"a","extra":"x"}]}]`,
		`[{"name":"wazuh","indexes":[{"name":"a"},{"name":"a"}]}]`,
		`[{"name":"wazuh","indexes":[{"name":"a","name":"b"}]}]`,
		`[{"name":"wazuh","index":"a","indexes":[{"name":"b"}]}]`,
		`[{"name":"wazuh","indexes":[{"name":"b"}],"document_id_field":"id"}]`,
		`[{"name":"wazuh","indexes":"a"}]`,
		`[{"name":"wazuh","indexes":[1]}]`,
	} {
		if _, err := irconfig.Parse([]byte(raw)); err == nil {
			t.Errorf("accepted invalid indexes %s", raw)
		}
	}
	parsed, err := irconfig.ParseConfig([]byte(`[{"name":"wazuh","username":"reader","password":"secret","indexes":[{"name":" wazuh-alerts-* ","document_id_field":" _id "},{"name":"bench-events-otrf-apt29-day1","document_id_field":"id"}]}]`))
	if err != nil || parsed.Values["wazuh"]["username"] != "reader" || parsed.Values["wazuh"]["index"] != "" || len(parsed.Indexes["wazuh"]) != 2 {
		t.Fatal("indexes not parsed", err, parsed)
	}
	if parsed.Indexes["wazuh"][0].Name != "wazuh-alerts-*" || parsed.Indexes["wazuh"][0].DocumentIDField != "_id" || parsed.Indexes["wazuh"][1].DocumentIDField != "id" {
		t.Fatal(parsed.Indexes["wazuh"])
	}
	stored, err := irconfig.ParseConfig([]byte(`[{"name":"wazuh","index":"bench-events-*","document_id_field":"id"}]`))
	if err != nil || stored.Values["wazuh"]["index"] != "bench-events-*" || stored.Indexes["wazuh"] != nil {
		t.Fatal("old index fields must remain unread strings", err)
	}
	prefix, suffix := `[{"name":"pt-nad","a":"`, `"}]`
	for _, size := range []int{irconfig.MaxBytes - len(prefix) - len(suffix), irconfig.MaxBytes - len(prefix) - len(suffix) + 1} {
		raw := []byte(prefix + strings.Repeat("x", size) + suffix)
		_, err := irconfig.Parse(raw)
		if len(raw) == irconfig.MaxBytes && err != nil {
			t.Fatal("exact size limit rejected", err)
		}
		if len(raw) > irconfig.MaxBytes && err == nil {
			t.Fatal("size limit ignored")
		}
	}

}

func TestConfigurationSnapshotIsRequestBoundAndConcurrent(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer config-read" {
			t.Error("wrong configuration context")
		}
		if r.URL.Path == "/projects/aabbccddee/secrets" {
			io.WriteString(w, `{"secrets":[{"public_id":"012345abcdef","secret_id":"fixture-secret","name":"IR/SOURCE_CONFIGURATION","payload_kind":"json","current_version_no":1}]}`)
			return
		}
		if r.URL.Path != "/projects/aabbccddee/resources/012345abcdef/secret/versions/1/reveal" {
			t.Error("unexpected generic Secrets operation", r.URL.Path)
		}
		calls.Add(1)
		json.NewEncoder(w).Encode(map[string]any{"secret_id": "fixture-secret", "version_no": 1, "value": `[{"name":"pt-nad","sessionid":"session","csrftoken":"csrf","unrelated":"never forwarded"}]`})
	}))
	defer server.Close()
	client, err := NewConfigurationClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithConfigurationSnapshot(context.Background())
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := client.Snapshot(ctx, "config-read", "aabbccddee"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("one request fetched multiple snapshots", calls.Load())
	}
	document, err := client.Snapshot(WithConfigurationSnapshot(context.Background()), "config-read", "aabbccddee")
	if err != nil || calls.Load() != 2 {
		t.Fatal("configuration leaked between requests", err, calls.Load())
	}
	if document.Values["pt-nad"]["sessionid"] != "session" || document.Values["pt-nad"]["csrftoken"] != "csrf" || document.Values["pt-nad"]["unrelated"] != "never forwarded" {
		t.Fatal(document.Values)
	}
	if _, err := client.Snapshot(ctx, "config-read", "1122334455"); err == nil {
		t.Fatal("snapshot crossed project boundary")
	}
}
