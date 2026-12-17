package wazuh

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sb0rka/ir/apps/gateway/internal/capability"
	"github.com/sb0rka/ir/apps/gateway/internal/domain"
	gatewayproxy "github.com/sb0rka/ir/apps/gateway/internal/proxy"
)

func TestLiveHistoricalWindowsEvents(t *testing.T) {
	baseURL := os.Getenv("WAZUH_INDEXER_URL")
	username := os.Getenv("WAZUH_INDEXER_USERNAME")
	password := os.Getenv("WAZUH_INDEXER_PASSWORD")
	if baseURL == "" || username == "" || password == "" {
		t.Skip("set WAZUH_INDEXER_URL, WAZUH_INDEXER_USERNAME and WAZUH_INDEXER_PASSWORD")
	}
	pattern := os.Getenv("WAZUH_INDEXER_INDEX")
	if pattern == "" {
		pattern = "bench-events-otrf-apt29-day1"
	}
	idField := os.Getenv("WAZUH_INDEXER_DOCUMENT_ID_FIELD")
	if idField == "" {
		idField = "id"
	}
	providerReg, err := NewProvider(ClientConfig{
		HTTP: gatewayproxy.HTTPClientConfig{BaseURL: baseURL, Timeout: 30 * time.Second, SkipTLSVerify: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := providerReg.Events.(*Provider)
	access := capability.Access{Basic: &capability.BasicCredentials{Username: username, Password: password}, Indices: []capability.IndexScope{{Pattern: pattern, DocumentIDField: idField}}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	from := time.Date(2020, 5, 2, 2, 55, 0, 0, time.UTC)
	to := time.Date(2020, 5, 2, 3, 29, 0, 0, time.UTC)
	if raw := os.Getenv("WAZUH_INDEXER_FROM"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			t.Fatal(err)
		}
		from = parsed
	}
	if raw := os.Getenv("WAZUH_INDEXER_TO"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			t.Fatal(err)
		}
		to = parsed
	}

	status, err := events.Probe(ctx, access)
	if err != nil || status != "online" {
		t.Fatalf("probe %s: %v", status, err)
	}
	description := events.EventQueryDescription()
	if !fieldDescribed(description, "normalized.processGuid") || !fieldDescribed(description, "data.win.eventdata.commandLine") {
		t.Fatal("event field description does not list the Windows telemetry fields")
	}

	page := searchLive(t, ctx, events, access, from, to, `data.win.system.eventID:1`, 5)
	if page.Total == nil || *page.Total < 1 {
		t.Fatalf("sysmon 1 total = %v", page.Total)
	}
	created := page.Events[0]
	if created.Type != "process.create" || created.Severity != "unknown" || created.Attributes["data.win.eventdata.commandLine"] == "" {
		t.Fatalf("sysmon 1 was not usable: type=%s severity=%s", created.Type, created.Severity)
	}
	guid, _ := created.Attributes["data.win.eventdata.processGuid"].(string)
	parent, _ := created.Attributes["data.win.eventdata.parentProcessGuid"].(string)
	if guid == "" {
		t.Fatal("sysmon 1 has no process guid")
	}
	resolved, err := events.ResolveContext(ctx, access, capability.ResolveContextRequest{EventIDs: []string{created.Provenance.ExternalID}})
	if err != nil || len(resolved.Events) != 1 || resolved.Events[0].Provenance.ExternalID != created.Provenance.ExternalID {
		t.Fatalf("resolve %v events=%d", err, len(resolved.Events))
	}
	same := searchLive(t, ctx, events, access, from, to, `data.win.eventdata.processGuid:"`+guid+`"`, 5)
	if same.Total == nil || *same.Total < 1 {
		t.Fatal("process guid search missed the source event")
	}
	linked := searchLive(t, ctx, events, access, from, to, `data.win.eventdata.parentProcessGuid:*`, 1)
	linkedParent, _ := linked.Events[0].Attributes["data.win.eventdata.parentProcessGuid"].(string)
	linkedProcess, _ := linked.Events[0].Attributes["data.win.eventdata.processGuid"].(string)
	if linkedParent == "" || linkedProcess == "" {
		t.Fatal("linked process event has no guids")
	}
	children := searchLive(t, ctx, events, access, from, to, `normalized.parentProcessGuid:"`+linkedParent+`" OR data.win.eventdata.parentProcessGuid:"`+linkedParent+`"`, 5)
	if children.Total == nil || *children.Total < 1 {
		t.Fatal("parent process guid did not find child events")
	}
	own := searchLive(t, ctx, events, access, from, to, `normalized.processGuid:"`+linkedProcess+`" OR data.win.eventdata.processGuid:"`+linkedProcess+`"`, 5)
	if own.Total == nil || *own.Total < 1 {
		t.Fatal("process guid did not find the process events")
	}
	if parent != "" {
		prior := searchAllowEmpty(t, ctx, events, access, from, to, `normalized.processGuid:"`+parent+`" OR data.win.eventdata.processGuid:"`+parent+`"`)
		t.Logf("parent process inside window=%d children of sampled process=%d", valueOrZero(prior.Total), valueOrZero(children.Total))
	}
	network := searchLive(t, ctx, events, access, from, to, `data.win.system.eventID:3`, 3)
	if network.Total == nil || *network.Total < 1 || network.Events[0].Type != "network.connection" {
		t.Fatalf("sysmon 3 total=%v type=%s", network.Total, eventType(network))
	}
	netGUID, _ := network.Events[0].Attributes["data.win.eventdata.processGuid"].(string)
	if netGUID != "" {
		related := searchLive(t, ctx, events, access, from, to, `data.win.eventdata.processGuid:"`+netGUID+`"`, 5)
		if related.Total == nil || *related.Total < 1 {
			t.Fatal("network process guid did not find related events")
		}
	}
	accessEvents := searchLive(t, ctx, events, access, from, to, `data.win.system.eventID:10`, 3)
	if accessEvents.Total == nil || *accessEvents.Total < 1 || accessEvents.Events[0].Type != "process.access" {
		t.Fatalf("sysmon 10 total=%v type=%s", accessEvents.Total, eventType(accessEvents))
	}
	if accessEvents.Events[0].Attributes["data.win.eventdata.sourceProcessGUID"] == nil && accessEvents.Events[0].Attributes["data.win.eventdata.sourceProcessGuid"] == nil {
		t.Fatal("sysmon 10 did not return a source process guid")
	}
	security := searchLive(t, ctx, events, access, from, to, `data.win.system.eventID:"4688"`, 3)
	if security.Total == nil || *security.Total < 1 || security.Events[0].Attributes["data.win.eventdata.commandLine"] == "" {
		t.Fatalf("4688 total=%v", security.Total)
	}
	powershell := searchLive(t, ctx, events, access, from, to, `data.win.system.eventID:"4104"`, 3)
	if powershell.Total == nil || *powershell.Total < 1 || powershell.Events[0].Attributes["data.win.eventdata.scriptBlockText"] == "" {
		t.Fatalf("4104 total=%v", powershell.Total)
	}
	for _, event := range []capability.EventPage{page, network, accessEvents, security, powershell} {
		for _, item := range event.Events {
			if _, ok := item.Attributes["full_log"]; ok {
				t.Fatal("full_log reached the event")
			}
			for key := range item.Attributes {
				if len(key) >= 4 && key[:4] == "otrf" {
					t.Fatalf("dataset field %s reached the event", key)
				}
			}
		}
	}
}

func TestLiveSelectsAllowlistedIndexes(t *testing.T) {
	baseURL := os.Getenv("WAZUH_INDEXER_URL")
	username := os.Getenv("WAZUH_INDEXER_USERNAME")
	password := os.Getenv("WAZUH_INDEXER_PASSWORD")
	if baseURL == "" || username == "" || password == "" {
		t.Skip("set WAZUH_INDEXER_URL, WAZUH_INDEXER_USERNAME and WAZUH_INDEXER_PASSWORD")
	}
	providerReg, err := NewProvider(ClientConfig{
		HTTP: gatewayproxy.HTTPClientConfig{BaseURL: baseURL, Timeout: 30 * time.Second, SkipTLSVerify: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := providerReg.Events.(*Provider)
	access := capability.Access{
		Basic: &capability.BasicCredentials{Username: username, Password: password},
		Indices: []capability.IndexScope{
			{Pattern: "wazuh-alerts-*", DocumentIDField: "_id"},
			{Pattern: "bench-events-otrf-apt29-day1", DocumentIDField: "id"},
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	listed, err := events.ListIndices(ctx, access)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, item := range listed {
		names[item.Name] = true
	}
	if !names["bench-events-otrf-apt29-day1"] {
		t.Fatalf("available indexes = %v", names)
	}

	benchFrom := time.Date(2020, 5, 2, 2, 55, 0, 0, time.UTC)
	benchTo := time.Date(2020, 5, 2, 3, 29, 0, 0, time.UTC)
	bench, err := events.SearchEvents(ctx, access, capability.SearchEventsRequest{
		TimeFrom: benchFrom, TimeTo: benchTo, FilterLanguage: EventFilterLanguage, Limit: 1,
		Index: "bench-events-otrf-apt29-day1",
	})
	if err != nil || len(bench.Events) != 1 || !strings.HasPrefix(bench.Events[0].Provenance.ExternalID, "bench-events-otrf-apt29-day1/") {
		t.Fatalf("bench search err=%v events=%d", err, len(bench.Events))
	}
	if bench.ReplayCursor != "" {
		t.Cleanup(func() { _ = events.CloseEventCursor(context.Background(), access, bench.ReplayCursor) })
	}

	alerts, err := events.SearchEvents(ctx, access, capability.SearchEventsRequest{
		TimeFrom: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), TimeTo: time.Now().UTC(),
		FilterLanguage: EventFilterLanguage, Limit: 1, Index: "wazuh-alerts-*",
	})
	if err != nil || len(alerts.Events) != 1 || !strings.HasPrefix(alerts.Events[0].Provenance.ExternalID, "wazuh-alerts-") {
		t.Fatalf("alerts search err=%v events=%d", err, len(alerts.Events))
	}
	if alerts.ReplayCursor != "" {
		t.Cleanup(func() { _ = events.CloseEventCursor(context.Background(), access, alerts.ReplayCursor) })
	}

	_, err = events.SearchEvents(ctx, access, capability.SearchEventsRequest{
		TimeFrom: benchFrom, TimeTo: benchTo, FilterLanguage: EventFilterLanguage, Limit: 1, Index: "not-configured",
	})
	var request *domain.RequestError
	if !errors.As(err, &request) || request.Code != "invalid_source_request" {
		t.Fatalf("unlisted index err=%v", err)
	}
}

func searchAllowEmpty(t *testing.T, ctx context.Context, events *Provider, access capability.Access, from, to time.Time, filter string) capability.EventPage {
	t.Helper()
	page, err := events.SearchEvents(ctx, access, capability.SearchEventsRequest{
		TimeFrom: from, TimeTo: to, Filter: filter, FilterLanguage: EventFilterLanguage, Limit: 5,
	})
	if page.ReplayCursor != "" {
		t.Cleanup(func() {
			_ = events.CloseEventCursor(context.Background(), access, page.ReplayCursor)
		})
	}
	if err != nil {
		t.Fatalf("search %s: %v", filter, err)
	}
	return page
}

func searchLive(t *testing.T, ctx context.Context, events *Provider, access capability.Access, from, to time.Time, filter string, limit int) capability.EventPage {
	t.Helper()
	page, err := events.SearchEvents(ctx, access, capability.SearchEventsRequest{
		TimeFrom: from, TimeTo: to, Filter: filter, FilterLanguage: EventFilterLanguage, Limit: limit,
	})
	if page.ReplayCursor != "" {
		t.Cleanup(func() {
			_ = events.CloseEventCursor(context.Background(), access, page.ReplayCursor)
		})
	}
	if err != nil {
		t.Fatalf("search %s: %v", filter, err)
	}
	if len(page.Events) == 0 {
		t.Fatalf("search %s returned no events", filter)
	}
	return page
}

func fieldDescribed(description capability.EventQueryDescription, name string) bool {
	for _, field := range description.Fields {
		if field.Name == name {
			return true
		}
	}
	return false
}

func valueOrZero(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func eventType(page capability.EventPage) string {
	if len(page.Events) == 0 {
		return ""
	}
	return page.Events[0].Type
}
