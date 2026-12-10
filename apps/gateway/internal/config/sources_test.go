package config

import (
	"testing"
	"time"

	"github.com/sb0rka/ir/apps/gateway/internal/sources"
)

func isolateSourceEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"SOURCE_PT_MAXPATROL_SIEM_BASE_URL",
		"SOURCE_PT_MAXPATROL_SIEM_INCIDENTS_BASE_URL",
		"SOURCE_PT_NAD_BASE_URL",
		"SOURCE_PT_NAD_STORE_IDS",
		"SOURCE_WAZUH_BASE_URL",
		"SOURCE_WAZUH_INDEX_PATTERN",
		"SOURCE_WAZUH_DOCUMENT_ID_FIELD",
	} {
		t.Setenv(name, "")
	}
}

func TestEnabledSourcesUseServerConfiguration(t *testing.T) {
	catalog, err := sources.Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		env     map[string]string
		want    int
		invalid bool
	}{
		{name: "none"},
		{name: "SIEM", env: map[string]string{"SOURCE_PT_MAXPATROL_SIEM_BASE_URL": "https://siem.example", "SOURCE_PT_MAXPATROL_SIEM_INCIDENTS_BASE_URL": "https://incidents.example"}, want: 1},
		{name: "NAD", env: map[string]string{"SOURCE_PT_NAD_BASE_URL": "https://nad.example", "SOURCE_PT_NAD_STORE_IDS": "19"}, want: 1},
		{name: "Wazuh", env: map[string]string{"SOURCE_WAZUH_BASE_URL": "https://indexer.example:9200"}, want: 1},
		{name: "SIEM missing second URL", env: map[string]string{"SOURCE_PT_MAXPATROL_SIEM_BASE_URL": "https://siem.example"}, invalid: true},
		{name: "NAD missing stores", env: map[string]string{"SOURCE_PT_NAD_BASE_URL": "https://nad.example"}, invalid: true},
		{name: "NAD missing URL", env: map[string]string{"SOURCE_PT_NAD_STORE_IDS": "19"}, invalid: true},
		{name: "HTTP URL", env: map[string]string{"SOURCE_PT_NAD_BASE_URL": "http://nad.example", "SOURCE_PT_NAD_STORE_IDS": "19"}, want: 1},
		{name: "URL credentials", env: map[string]string{"SOURCE_PT_NAD_BASE_URL": "https://user:secret@nad.example", "SOURCE_PT_NAD_STORE_IDS": "19"}, invalid: true},
		{name: "ignored index env", env: map[string]string{"SOURCE_WAZUH_BASE_URL": "https://indexer.example:9200", "SOURCE_WAZUH_INDEX_PATTERN": "not a pattern", "SOURCE_WAZUH_DOCUMENT_ID_FIELD": "bad field"}, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateSourceEnv(t)
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			got, err := catalog.Load(time.Second)
			if (err != nil) != tc.invalid || err == nil && len(got) != tc.want {
				t.Fatalf("sources=%d err=%v", len(got), err)
			}
		})
	}
}
