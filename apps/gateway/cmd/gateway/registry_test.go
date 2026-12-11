package main

import (
	"testing"
	"time"

	"github.com/sb0rka/ir/apps/gateway/internal/config"
	"github.com/sb0rka/ir/apps/gateway/internal/sources"
)

func TestRegistryUsesConfiguredBackendsWithoutProjectMapping(t *testing.T) {
	for _, name := range []string{
		"SOURCE_PT_MAXPATROL_SIEM_BASE_URL",
		"SOURCE_PT_MAXPATROL_SIEM_INCIDENTS_BASE_URL",
		"SOURCE_PT_NAD_BASE_URL",
		"SOURCE_PT_NAD_STORE_IDS",
		"SOURCE_WAZUH_BASE_URL",
	} {
		t.Setenv(name, "")
	}
	catalog, err := sources.Default()
	if err != nil {
		t.Fatal(err)
	}
	emptySources, err := catalog.Load(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := buildRegistry(catalog, config.Config{Sources: emptySources})
	if err != nil || len(empty.Sources()) != 0 {
		t.Fatal("empty configuration did not produce empty registry", err)
	}
	t.Setenv("SOURCE_PT_MAXPATROL_SIEM_BASE_URL", "https://siem.example")
	t.Setenv("SOURCE_PT_MAXPATROL_SIEM_INCIDENTS_BASE_URL", "https://incidents.example")
	t.Setenv("SOURCE_PT_NAD_BASE_URL", "https://nad.example")
	t.Setenv("SOURCE_PT_NAD_STORE_IDS", "19")
	configured, err := catalog.Load(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := buildRegistry(catalog, config.Config{Sources: configured})
	if err != nil {
		t.Fatal(err)
	}
	if len(registry.Sources()) != 2 {
		t.Fatal("configured backends were not registered")
	}
}
