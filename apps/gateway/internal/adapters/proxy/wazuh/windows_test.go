package wazuh

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sb0rka/ir/apps/gateway/internal/capability"
)

func TestStandardWazuhAlertKeepsRuleBehavior(t *testing.T) {
	mapped := mustMapJSON(t, `{
		"timestamp":"2024-06-01T12:00:00Z",
		"rule":{"id":"5710","description":"sshd authentication success","level":10,"groups":["authentication_success","windows"]},
		"agent":{"id":"001","name":"workstation","ip":"192.0.2.10"},
		"data":{"win":{"system":{"providerName":"Microsoft-Windows-Security-Auditing","channel":"Security","eventID":"4688","computer":"workstation"},
			"eventdata":{"commandLine":"C:\\Windows\\System32\\cmd.exe","newProcessName":"C:\\Windows\\System32\\cmd.exe","subjectUserName":"alice"}}}
	}`)
	if mapped.Event.Title != "sshd authentication success" || mapped.Event.Type != "authentication.success" || mapped.Event.Severity != "high" {
		t.Fatalf("alert mapping changed: %#v", mapped.Event)
	}
	if mapped.Event.Attributes["rule.id"] != "5710" {
		t.Fatalf("rule id = %#v", mapped.Event.Attributes["rule.id"])
	}
	if mapped.Event.Attributes["data.win.eventdata.commandLine"] != "C:\\Windows\\System32\\cmd.exe" {
		t.Fatalf("windows payload was dropped from the alert")
	}
}

func TestRawWindowsEventDoesNotBecomeAnAlert(t *testing.T) {
	mapped := mustMapJSON(t, `{
		"timestamp":"2020-05-02T02:55:23Z",
		"data":{"win":{"system":{"providerName":"Microsoft-Windows-Sysmon","channel":"Microsoft-Windows-Sysmon/Operational","eventID":"1","computer":"SCRANTON.dmevals.local"}}}
	}`)
	if mapped.Event.Severity != "unknown" {
		t.Fatalf("severity = %s", mapped.Event.Severity)
	}
	if _, ok := mapped.Event.Attributes["rule.id"]; ok {
		t.Fatal("raw event invented a rule")
	}
	if mapped.Event.Type == "security.alert" || strings.HasPrefix(mapped.Event.Title, "Wazuh rule") {
		t.Fatalf("raw event looks like a detection: %s %s", mapped.Event.Type, mapped.Event.Title)
	}
	for _, part := range []string{"Microsoft-Windows-Sysmon", "Microsoft-Windows-Sysmon/Operational", "1"} {
		if !strings.Contains(mapped.Event.Title, part) {
			t.Fatalf("title %q does not contain %s", mapped.Event.Title, part)
		}
	}
	if mapped.Event.Type != "process.create" {
		t.Fatalf("type = %s", mapped.Event.Type)
	}
}

func TestSysmonProcessCreate(t *testing.T) {
	mapped := mustMapJSON(t, `{
		"timestamp":"2020-05-02T03:00:00Z",
		"data":{"win":{"system":{"providerName":"Microsoft-Windows-Sysmon","channel":"Microsoft-Windows-Sysmon/Operational","eventID":"1","computer":"SCRANTON.dmevals.local","processID":"3484"},
			"eventdata":{"processGuid":"{aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee}","parentProcessGuid":"{11111111-2222-3333-4444-555555555555}","processId":"8524","parentProcessId":"3484",
				"image":"C:\\Windows\\System32\\cmd.exe","parentImage":"C:\\Windows\\explorer.exe","commandLine":"cmd.exe /c whoami","user":"DMEVALS\\pbeesly","accountName":"SYSTEM",
				"hashes":"SHA256=0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF,MD5=0123456789ABCDEF0123456789ABCDEF"}}},
		"normalized":{"processId":8524,"parentProcessId":3484,"processGuid":"{aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee}"}
	}`)
	if mapped.Event.Type != "process.create" {
		t.Fatalf("type = %s", mapped.Event.Type)
	}
	if mapped.Event.Attributes["data.win.eventdata.commandLine"] != "cmd.exe /c whoami" {
		t.Fatalf("command line = %#v", mapped.Event.Attributes["data.win.eventdata.commandLine"])
	}
	if _, ok := mapped.Event.Attributes["normalized.processId"]; ok {
		t.Fatal("normalized pid repeated eventdata.processId")
	}
	if mapped.Event.Attributes["data.win.system.processID"] != "3484" || mapped.Event.Attributes["data.win.eventdata.processId"] != "8524" {
		t.Fatal("logging pid and payload pid were merged")
	}
	assertEntity(t, mapped, "process", "{aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee}")
	assertEntity(t, mapped, "process", "{11111111-2222-3333-4444-555555555555}")
	assertEntity(t, mapped, "account", "dmevals\\pbeesly")
	assertEntity(t, mapped, "account", "system")
	assertEntity(t, mapped, "host", "scranton.dmevals.local")
	assertEntity(t, mapped, "file_hash", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if !hasRelation(mapped, "spawned") || !hasRelation(mapped, "executed_on") {
		t.Fatalf("relations = %#v", mapped.Relations)
	}
	for _, entity := range mapped.Entities {
		if entity.Type == "process" && entity.Value == "8524" {
			t.Fatal("pid was used as a process entity")
		}
	}
}

func TestSysmonNetwork(t *testing.T) {
	mapped := mustMapJSON(t, `{
		"timestamp":"2020-05-02T03:01:00Z",
		"data":{"win":{"system":{"channel":"Microsoft-Windows-Sysmon/Operational","eventID":"3","computer":"NASHUA.dmevals.local"},
			"eventdata":{"processGuid":"{aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee}","sourceIp":"10.0.0.5","destinationIp":"10.0.0.8","sourcePort":"51515","destinationPort":"443","protocol":"tcp","destinationHostname":"files.example"}}}
	}`)
	if mapped.Event.Type != "network.connection" {
		t.Fatalf("type = %s", mapped.Event.Type)
	}
	assertEntity(t, mapped, "ip", "10.0.0.5")
	assertEntity(t, mapped, "ip", "10.0.0.8")
	assertEntity(t, mapped, "host", "files.example")
	if mapped.Event.Attributes["data.win.eventdata.destinationPort"] != "443" {
		t.Fatalf("port = %#v", mapped.Event.Attributes["data.win.eventdata.destinationPort"])
	}
	if !hasRelation(mapped, "connected_to") {
		t.Fatal("network endpoints were not related")
	}
}

func TestSysmonProcessAccessKeepsGUIDSpellings(t *testing.T) {
	raw := `{"timestamp":"2020-05-02T03:02:00Z","data":{"win":{"system":{"channel":"Microsoft-Windows-Sysmon/Operational","eventID":"10","computer":"NEWYORK.dmevals.local"},"eventdata":{"sourceProcessGuid":"{aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee}","sourceProcessGUID":"{bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee}","targetProcessGuid":"{cccccccc-cccc-cccc-dddd-eeeeeeeeeeee}"}}}}`
	mapped := mustMapJSON(t, raw)
	if mapped.Event.Type != "process.access" {
		t.Fatalf("type = %s", mapped.Event.Type)
	}
	if mapped.Event.Attributes["data.win.eventdata.sourceProcessGuid"] == mapped.Event.Attributes["data.win.eventdata.sourceProcessGUID"] {
		t.Fatal("attribute spellings were merged")
	}
	assertEntity(t, mapped, "process", "{aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee}")
	assertEntity(t, mapped, "process", "{bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee}")
	assertEntity(t, mapped, "process", "{cccccccc-cccc-cccc-dddd-eeeeeeeeeeee}")
	if !hasRelation(mapped, "accessed") {
		t.Fatal("source and target processes were not related")
	}
}

func TestSecurityProcessCreateAndPowerShell(t *testing.T) {
	created := mustMapJSON(t, `{
		"timestamp":"2020-05-02T03:03:00Z",
		"data":{"win":{"system":{"channel":"Security","providerName":"Microsoft-Windows-Security-Auditing","eventID":"4688","computer":"UTICA.dmevals.local"},
			"eventdata":{"newProcessName":"C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe","commandLine":"powershell.exe -enc AA==","subjectUserName":"pbeesly","subjectUserSid":"S-1-5-21-1","newProcessId":"0x1234","logonId":"0x3e7"}}}
	}`)
	if created.Event.Type != "process.create" {
		t.Fatalf("4688 type = %s", created.Event.Type)
	}
	if created.Event.Attributes["data.win.eventdata.commandLine"] == "" || created.Event.Attributes["data.win.eventdata.logonId"] != "0x3e7" {
		t.Fatalf("4688 attributes = %#v", created.Event.Attributes)
	}
	assertEntity(t, created, "account", "pbeesly")
	assertEntity(t, created, "file", "C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe")
	for _, entity := range created.Entities {
		if entity.Type == "process" {
			t.Fatal("4688 pid became a process entity")
		}
	}

	script := mustMapJSON(t, `{
		"timestamp":"2020-05-02T03:04:00Z",
		"data":{"win":{"system":{"channel":"Microsoft-Windows-PowerShell/Operational","eventID":"4104"},
			"eventdata":{"scriptBlockText":"Get-Process","scriptBlockId":"block-1","path":"C:\\scripts\\a.ps1"}}}
	}`)
	if script.Event.Type != "script.execution" || script.Event.Attributes["data.win.eventdata.scriptBlockText"] != "Get-Process" {
		t.Fatalf("4104 = %s %#v", script.Event.Type, script.Event.Attributes["data.win.eventdata.scriptBlockText"])
	}
	stored := mustMapJSON(t, `{
		"timestamp":"2021-05-16T17:13:14Z",
		"source_data_id":"931c73b1221840579f5256214508fa0a",
		"source_dataset":"beth",
		"full_log":"original line",
		"syscall":{"args":[{"name":"pathname","type":"char*","value":"/etc/passwd"}]},
		"dns":{"query_type":["A"],"answer_ttl":[17]}
	}`)
	if stored.Event.Attributes["source_data_id"] != "931c73b1221840579f5256214508fa0a" || stored.Event.Attributes["source_dataset"] != "beth" {
		t.Fatalf("stored identity = %#v", stored.Event.Attributes["source_data_id"])
	}
	if _, ok := stored.Event.Attributes["full_log"]; ok {
		t.Fatal("full_log repeated the stored fields")
	}
	if _, ok := stored.Event.Attributes["syscall.args"]; ok {
		t.Fatal("object array was repeated as JSON")
	}
	if _, ok := stored.Event.Attributes["dns.query_type.0"]; ok {
		t.Fatal("scalar array was repeated by index")
	}
	if stored.Event.Attributes["syscall.args.0.value"] != "/etc/passwd" || stored.Event.Attributes["dns.query_type"] != `["A"]` || stored.Event.Attributes["dns.answer_ttl"] != "[17]" {
		t.Fatalf("stored payload = %#v", stored.Event.Attributes)
	}
}

func TestEchoedCopiesStayOffTheCard(t *testing.T) {
	beth := mustMapJSON(t, `{
		"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"source_data_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"timestamp":"2021-05-16T22:19:29.624533Z",
		"@timestamp":"2021-05-16T22:19:29.624533Z",
		"host":{"name":"ip-10-100-1-105"},
		"data":{"system_name":"ip-10-100-1-105"},
		"source":{"batch_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		"event":{"kind":"process","name":"openat"},
		"process":{"name":"systemd-journal"},
		"file":{"path":"/etc/passwd"},
		"syscall":{"args":[{"name":"pathname","value":"/etc/passwd"}]}
	}`)
	for _, key := range []string{"id", "@timestamp", "data.system_name", "source.batch_id", "file.path"} {
		if _, ok := beth.Event.Attributes[key]; ok {
			t.Fatalf("beth card kept %s", key)
		}
	}
	if beth.Event.Attributes["source_data_id"] == nil || beth.Event.Attributes["host.name"] == nil {
		t.Fatal("beth identity or host was removed")
	}

	alert := mustMapJSON(t, `{
		"id":"1686059580.4999186",
		"source_data_id":"6852df1a-ceb6-5167-a8df-143950db01a2",
		"timestamp":"2022-01-24T23:39:08.000000Z",
		"@timestamp":"2022-01-24T23:39:08.000000Z",
		"rule":{"description":"ClamAV database update","groups":["clamd","freshclam"],"level":3},
		"full_log":"Jan 24 23:39:08 mail freshclam"
	}`)
	if alert.Event.Title != "ClamAV database update" {
		t.Fatalf("title = %s", alert.Event.Title)
	}
	for _, key := range []string{"@timestamp", "rule.description", "full_log", "rule.groups.0"} {
		if _, ok := alert.Event.Attributes[key]; ok {
			t.Fatalf("alert card kept %s", key)
		}
	}
	if alert.Event.Attributes["id"] != "1686059580.4999186" || alert.Event.Attributes["source_data_id"] == nil || alert.Event.Attributes["rule.groups"] == nil {
		t.Fatalf("alert identity = %#v", alert.Event.Attributes)
	}

	apt := mustMapJSON(t, `{
		"timestamp":"2020-05-02T03:28:17.28Z",
		"@timestamp":"2020-05-02T03:28:20.167Z",
		"data":{"win":{"system":{"channel":"Microsoft-Windows-Sysmon/Operational","message":"Process accessed","processID":3496},
			"eventdata":{"sourceProcessGUID":"{6bbf237a-cafb-5eac-1000-000000000400}","processId":"900","utcTime":"2020-05-02 03:28:17.280"}}},
		"normalized":{"sourceProcessGuid":"{6bbf237a-cafb-5eac-1000-000000000400}","processId":900,"executionProcessId":3496},
		"otrf":{"original":{"channel":"Microsoft-Windows-Sysmon/Operational"},"timestamps":{"@timestamp":"2020-05-02T03:28:20.167Z","UtcTime":"2020-05-02 03:28:17.280","EventTime":"2020-05-01 23:28:17"}}
	}`)
	if _, ok := apt.Event.Attributes["@timestamp"]; !ok {
		t.Fatal("different @timestamp was hidden")
	}
	for _, key := range []string{"normalized.sourceProcessGuid", "normalized.processId", "normalized.executionProcessId", "data.win.system.message", "otrf.original.channel", "otrf.timestamps.@timestamp", "otrf.timestamps.UtcTime"} {
		if _, ok := apt.Event.Attributes[key]; ok {
			t.Fatalf("apt card kept %s", key)
		}
	}
	if apt.Event.Attributes["otrf.timestamps.EventTime"] != "2020-05-01 23:28:17" {
		t.Fatal("distinct collector time was hidden")
	}
}

func TestNumericEventIDStaysOnThePage(t *testing.T) {
	mapped := mustMapJSON(t, `{
		"timestamp":"2020-05-02T03:03:30Z",
		"data":{"win":{"system":{"channel":"Security","providerName":"Microsoft-Windows-Security-Auditing","eventID":4688,"computer":"UTICA.dmevals.local"}}}
	}`)
	if mapped.Event.Type != "process.create" {
		t.Fatalf("type = %s", mapped.Event.Type)
	}
	if mapped.Event.Attributes["data.win.system.eventID"] != "4688" {
		t.Fatalf("eventID = %#v", mapped.Event.Attributes["data.win.system.eventID"])
	}
}

func TestBethTelemetryIsVisibleWithoutARule(t *testing.T) {
	connect := mustMapJSON(t, `{
		"timestamp":"2021-05-16T17:13:17.091638Z",
		"host":{"name":"ip-10-100-1-105","ip":"10.100.1.105"},
		"event":{"kind":"process","name":"connect"},
		"process":{"name":"ssm-agent-worke","pid":1343,"parent_pid":1274,"user_id":0},
		"network":{"family":"AF_INET","destination_ip":"169.254.169.254","destination_port":80},
		"data":{"system_name":"ip-10-100-1-105","srcip":"10.100.1.105","dstip":"169.254.169.254"}
	}`)
	if connect.Event.Title != "connect ssm-agent-worke 169.254.169.254" || connect.Event.Type != "network.connection" {
		t.Fatalf("connect = %s %s", connect.Event.Title, connect.Event.Type)
	}
	if connect.Event.Attributes["process.name"] != "ssm-agent-worke" || connect.Event.Attributes["process.pid"] != int64(1343) {
		t.Fatalf("process attributes = %#v", connect.Event.Attributes)
	}
	if !hasEntity(connect, "host", "ip-10-100-1-105") || !hasEntity(connect, "ip", "169.254.169.254") {
		t.Fatalf("entities = %#v", connect.Entities)
	}
	dns := mustMapJSON(t, `{
		"timestamp":"2021-05-16T17:13:14Z",
		"host":{"name":"dns-monitor"},
		"event":{"kind":"dns","name":"dns"},
		"dns":{"query":"ssm.us-east-2.amazonaws.com"},
		"data":{"system_name":"dns-monitor","srcip":"10.100.1.95","dstip":"10.100.0.2"}
	}`)
	if dns.Event.Title != "dns ssm.us-east-2.amazonaws.com" || dns.Event.Type != "dns.query" {
		t.Fatalf("dns = %s %s", dns.Event.Title, dns.Event.Type)
	}
	opened := mustMapJSON(t, `{
		"timestamp":"2021-05-16T17:10:04Z",
		"event":{"kind":"process","name":"security_file_open"},
		"process":{"name":"systemd"},
		"file":{"path":"/etc/passwd"}
	}`)
	if opened.Event.Title != "security_file_open systemd /etc/passwd" || opened.Event.Type != "process.audit" {
		t.Fatalf("file = %s %s", opened.Event.Title, opened.Event.Type)
	}
	if !hasEntity(opened, "file", "/etc/passwd") {
		t.Fatalf("file entity = %#v", opened.Entities)
	}
}

func hasEntity(mapped mappedAlert, kind, value string) bool {
	for _, entity := range mapped.Entities {
		if entity.Type == kind && entity.Value == value {
			return true
		}
	}
	return false
}

func TestMissingOptionalWindowsFields(t *testing.T) {
	mapped := mustMapJSON(t, `{"timestamp":"2020-05-02T03:05:00Z"}`)
	if mapped.Event.Title != "Wazuh event" || mapped.Event.Severity != "unknown" || mapped.Event.Type != "security.alert" {
		t.Fatalf("empty document = %s %s %s", mapped.Event.Title, mapped.Event.Type, mapped.Event.Severity)
	}
	if len(mapped.Entities) != 0 {
		t.Fatalf("empty entities = %#v", mapped.Entities)
	}
}

func TestWindowsFieldQueries(t *testing.T) {
	guid, err := dqlToQuery(`data.win.eventdata.parentProcessGuid:"{11111111-2222-3333-4444-555555555555}"`)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := guid["term"].(map[string]any)["data.win.eventdata.parentProcessGuid"]; !ok {
		t.Fatalf("parent guid query = %#v", guid)
	}
	spelling, err := dqlToQuery(`data.win.eventdata.sourceProcessGUID:"{bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee}"`)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := spelling["term"].(map[string]any)["data.win.eventdata.sourceProcessGUID"]; !ok {
		t.Fatalf("GUID spelling was rewritten: %#v", spelling)
	}
	command, err := dqlToQuery(`data.win.eventdata.commandLine:"cmd.exe /c whoami"`)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(command)
	if !strings.Contains(string(encoded), "data.win.eventdata.commandLine.keyword") || !strings.Contains(string(encoded), "data.win.eventdata.commandLine") {
		t.Fatalf("text query is not mapping-compatible: %s", encoded)
	}
	pid, err := dqlToQuery(`normalized.processId:8524`)
	if err != nil {
		t.Fatal(err)
	}
	if pid["term"].(map[string]any)["normalized.processId"].(map[string]any)["value"] != int64(8524) {
		t.Fatalf("numeric pid query = %#v", pid)
	}
	eventID, err := dqlToQuery(`event.id:1003`)
	if err != nil {
		t.Fatal(err)
	}
	if eventID["term"].(map[string]any)["event.id"].(map[string]any)["value"] != int64(1003) {
		t.Fatalf("event id query = %#v", eventID)
	}
	dataset, err := dqlToQuery(`otrf.dataset:"otrf:security-datasets:apt29-day1-manual"`)
	if err != nil {
		t.Fatal(err)
	}
	if dataset["term"].(map[string]any)["otrf.dataset"].(map[string]any)["value"] != "otrf:security-datasets:apt29-day1-manual" {
		t.Fatalf("dataset query = %#v", dataset)
	}
	joinKey, err := dqlToQuery(`source_data_id:6852df1a-ceb6-5167-a8df-143950db01a2`)
	if err != nil {
		t.Fatal(err)
	}
	if joinKey["term"].(map[string]any)["source_data_id"].(map[string]any)["value"] != "6852df1a-ceb6-5167-a8df-143950db01a2" {
		t.Fatalf("source_data_id query = %#v", joinKey)
	}
	returned, err := dqlToQuery(`syscall.return_value:-2`)
	if err != nil {
		t.Fatal(err)
	}
	if returned["term"].(map[string]any)["syscall.return_value"].(map[string]any)["value"] != int64(-2) {
		t.Fatalf("return value query = %#v", returned)
	}
	gdpr, err := dqlToQuery(`rule.gdpr:IV_35.7.d`)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ = json.Marshal(gdpr)
	if !strings.Contains(string(encoded), "rule.gdpr.keyword") {
		t.Fatalf("compliance query misses the keyword subfield: %s", encoded)
	}
	mail, err := dqlToQuery(`rule.mail:false`)
	if err != nil {
		t.Fatal(err)
	}
	if mail["term"].(map[string]any)["rule.mail"].(map[string]any)["value"] != false {
		t.Fatalf("mail query = %#v", mail)
	}
	access, err := dqlToQuery(`data.win.eventdata.signatureStatus:Valid`)
	if err != nil {
		t.Fatal(err)
	}
	if access["term"].(map[string]any)["data.win.eventdata.signatureStatus"].(map[string]any)["value"] != "Valid" {
		t.Fatalf("unlisted eventdata query = %#v", access)
	}
	if _, err := dqlToQuery(`full_log:clamav`); err == nil {
		t.Fatal("full_log was accepted")
	}
	argument, err := dqlToQuery(`syscall.args.0.value:"/etc/passwd"`)
	if err != nil {
		t.Fatal(err)
	}
	if argument["term"].(map[string]any)["syscall.args.value"].(map[string]any)["value"] != "/etc/passwd" {
		t.Fatalf("indexed argument query = %#v", argument)
	}
	if _, err := sortClauses([]capability.EventSort{{Field: "data.win.eventdata.commandLine", Direction: "asc"}}, "_id"); err == nil {
		t.Fatal("text field was sortable")
	}
	if _, err := sortClauses([]capability.EventSort{{Field: "normalized.processGuid", Direction: "asc"}}, "_id"); err != nil {
		t.Fatal(err)
	}
	provider := &Provider{client: &Client{}}
	request := capability.SearchEventsRequest{
		TimeFrom: time.Date(2020, 5, 2, 2, 55, 0, 0, time.UTC),
		TimeTo:   time.Date(2020, 5, 2, 3, 29, 0, 0, time.UTC),
		GroupBy:  []string{"data.win.eventdata.commandLine"},
	}
	if err := provider.ValidateEventQuery(request, true); err == nil {
		t.Fatal("text field was groupable")
	}
	description := provider.EventQueryDescription()
	seen := map[string]capability.EventField{}
	for _, field := range description.Fields {
		seen[field.Name] = field
	}
	for _, name := range []string{"normalized.processGuid", "data.win.eventdata.parentProcessGuid", "data.win.eventdata.commandLine", "data.win.eventdata.scriptBlockText"} {
		field, ok := seen[name]
		if !ok || !field.Column {
			t.Fatalf("field %s is not described", name)
		}
	}
	if seen["data.win.eventdata.commandLine"].Sort || seen["data.win.eventdata.commandLine"].Group {
		t.Fatal("command line was advertised as sortable")
	}
	if !seen["normalized.processGuid"].Sort || !seen["normalized.processId"].Sort {
		t.Fatal("process identifiers were not sortable")
	}
	for _, name := range []string{"otrf.dataset", "source_data_id", "syscall.return_value", "rule.gdpr"} {
		if _, ok := seen[name]; !ok {
			t.Fatalf("field %s is not described", name)
		}
	}
	if _, ok := seen["full_log"]; ok {
		t.Fatal("full_log is exposed")
	}
	for _, path := range sourceIncludes {
		if path == "full_log" {
			t.Fatal("projection includes full_log")
		}
	}
	fields, err := entityFields("process", "{aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee}")
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range fields {
		if strings.Contains(field.Path, "parent") || strings.Contains(field.Path, "source") || strings.Contains(field.Path, "target") {
			t.Fatalf("process lookup includes %s", field.Path)
		}
	}
}

func mustMapJSON(t *testing.T, raw string) mappedAlert {
	t.Helper()
	doc, err := parseDocument(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := mapHit("wazuh-alerts-4.x-2024.06.01", "abc", doc, time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return mapped
}

func assertEntity(t *testing.T, mapped mappedAlert, kind, value string) {
	t.Helper()
	for _, entity := range mapped.Entities {
		if entity.Type == kind && entity.Value == value {
			return
		}
	}
	t.Fatalf("missing %s %s in %#v", kind, value, mapped.Entities)
}

func hasRelation(mapped mappedAlert, kind string) bool {
	for _, relation := range mapped.Relations {
		if relation.Type == kind {
			return true
		}
	}
	return false
}
