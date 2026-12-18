package wazuh

import (
	"regexp"
	"strconv"
	"strings"
)

// extraFieldName is a stored field that is not in the closed table. It is
// filtered as a keyword. full_log is excluded: the prepared indexes store it
// with index:false, and a query on it fails in OpenSearch.
var extraFieldName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)*$`)

type fieldType string

const (
	fieldKeyword fieldType = "keyword"
	fieldText    fieldType = "text"
	fieldLong    fieldType = "long"
	fieldDate    fieldType = "date"
	fieldIP      fieldType = "ip"
	fieldBoolean fieldType = "boolean"
)

// fieldSpec is one closed-catalog field. Query fields can be filtered. Attr is
// the attribute length; zero means the value is not copied onto the event.
// Entity is the search kind. IP and host lookup stay in the field map.
type fieldSpec struct {
	Name            string
	Path            string
	Type            fieldType
	CaseInsensitive bool
	Query           bool
	Attr            int
	List            bool
	Number          string
	Basename        bool
	Group           string
	Windows         bool
	Entity          string
	Wildcard        bool
}

var fieldCatalog map[string]fieldSpec
var sourceIncludes []string

func init() {
	fieldCatalog = make(map[string]fieldSpec, len(fieldRegistry))
	seen := map[string]struct{}{}
	for _, spec := range fieldRegistry {
		if spec.Name == "" {
			spec.Name = spec.Path
		}
		if spec.Query {
			fieldCatalog[spec.Name] = spec
		}
		if spec.Path == "" || spec.Name != spec.Path {
			continue
		}
		if _, ok := seen[spec.Path]; ok {
			continue
		}
		seen[spec.Path] = struct{}{}
		sourceIncludes = append(sourceIncludes, spec.Path)
	}
}

func kw(path string, ci bool, attr int) fieldSpec {
	return fieldSpec{Name: path, Path: path, Type: fieldKeyword, CaseInsensitive: ci, Query: true, Attr: attr}
}

func win(path string, ci bool, attr int) fieldSpec {
	spec := kw(path, ci, attr)
	spec.Windows = true
	return spec
}

func textField(path string, attr int) fieldSpec {
	return fieldSpec{Name: path, Path: path, Type: fieldText, Query: true, Attr: attr, Windows: true}
}

// queryText matches either a keyword mapping or a text field with a .keyword
// subfield. AI-ADS mapped several alert arrays that way.
func queryText(path string) fieldSpec {
	return fieldSpec{Name: path, Path: path, Type: fieldText, Query: true}
}

func boolField(path string) fieldSpec {
	return fieldSpec{Name: path, Path: path, Type: fieldBoolean, Query: true}
}

func numberField(path, mode string, windows bool) fieldSpec {
	return fieldSpec{Name: path, Path: path, Type: fieldLong, Query: true, Number: mode, Windows: windows}
}

func listField(path string) fieldSpec {
	return fieldSpec{Name: path, Path: path, Type: fieldKeyword, Query: true, List: true}
}

func projectOnly(path string) fieldSpec {
	return fieldSpec{Name: path, Path: path}
}

// fieldRegistry is the only field table. Query, projection, attributes and
// entity search are derived from it; do not append to the maps elsewhere.
var fieldRegistry = []fieldSpec{
	{Name: "time", Path: "timestamp", Type: fieldDate, Query: true},
	{Name: "timestamp", Path: "timestamp", Type: fieldDate, Query: true},
	{Name: "@timestamp", Path: "@timestamp", Type: fieldDate, Query: true},
	kw("id", false, 0),
	kw("source_data_id", false, 64),
	kw("source_dataset", false, 64),
	kw("source_scenario", false, 64),

	kw("rule.id", false, 256),
	numberField("rule.level", "level", false),
	listField("rule.groups"),
	kw("rule.description", false, 0),
	numberField("rule.firedtimes", "count", false),
	queryText("rule.gdpr"),
	queryText("rule.gpg13"),
	queryText("rule.nist_800_53"),
	queryText("rule.pci_dss"),
	queryText("rule.tsc"),
	boolField("rule.mail"),
	listField("rule.mitre.id"),
	listField("rule.mitre.tactic"),
	listField("rule.mitre.technique"),
	numberField("rule.frequency", "count", false),

	kw("agent.id", false, 256),
	kw("agent.name", true, 256),
	kw("agent.ip", false, 256),
	kw("manager.name", false, 256),
	kw("decoder.name", false, 256),
	kw("location", false, 256),
	kw("input.type", false, 32),
	kw("predecoder.hostname", true, 256),
	queryText("predecoder.program_name"),
	queryText("predecoder.timestamp"),

	{Name: "data.srcip", Path: "data.srcip", Type: fieldKeyword, Query: true},
	{Name: "data.dstip", Path: "data.dstip", Type: fieldKeyword, Query: true},
	kw("data.srcport", false, 256),
	kw("data.dstport", false, 256),
	{Name: "data.srcuser", Path: "data.srcuser", Type: fieldKeyword, CaseInsensitive: true, Query: true, Entity: "account"},
	{Name: "data.dstuser", Path: "data.dstuser", Type: fieldKeyword, CaseInsensitive: true, Query: true, Entity: "account"},
	kw("data.protocol", false, 256),
	{Name: "data.url", Path: "data.url", Type: fieldKeyword, Query: true, Attr: 256, Entity: "url"},
	kw("data.id", false, 256),
	kw("data.status", false, 256),
	{Name: "data.system_name", Path: "data.system_name", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 256},
	kw("event.kind", false, 32),
	kw("event.name", false, 64),
	numberField("event.id", "id", false),
	kw("process.name", true, 256),
	numberField("process.pid", "id", false),
	numberField("process.parent_pid", "id", false),
	numberField("process.user_id", "id", false),
	kw("host.name", true, 256),
	kw("host.ip", false, 64),
	{Name: "file.path", Path: "file.path", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Entity: "file"},
	kw("dns.query", true, 512),
	kw("network.destination_ip", false, 64),
	numberField("network.destination_port", "id", false),
	kw("network.family", false, 32),
	kw("network.unix_path", false, 1024),
	numberField("network.flow_info", "id", false),
	numberField("network.scope_id", "id", false),
	numberField("syscall.args_count", "id", false),
	numberField("syscall.return_value", "id", false),
	kw("syscall.args.name", false, 64),
	kw("syscall.args.type", false, 64),
	kw("syscall.args.value", false, 1024),
	kw("dns.query_names", false, 1024),
	kw("dns.query_class", false, 32),
	kw("dns.query_type", false, 32),
	kw("dns.answers", false, 1024),
	numberField("dns.answer_ttl", "id", false),
	numberField("dns.answer_count", "id", false),
	numberField("dns.response_code", "id", false),
	numberField("dns.opcode", "id", false),
	kw("dns.sensor_id", false, 256),
	kw("source.batch_id", false, 64),
	kw("source.origin", false, 32),
	kw("source.wrapper_time", false, 32),
	kw("data.integration", false, 256),
	projectOnly("data.title"),
	projectOnly("data.file"),
	projectOnly("data.command"),

	win("data.win.system.eventID", false, 1024),
	win("data.win.system.computer", true, 0),
	win("data.win.system.channel", false, 1024),
	win("data.win.system.providerName", false, 1024),
	win("data.win.system.providerGuid", true, 1024),
	win("data.win.system.eventRecordID", false, 1024),
	win("data.win.system.processID", false, 1024),
	win("data.win.system.threadID", false, 1024),
	win("data.win.system.keywords", false, 1024),
	win("data.win.system.task", false, 1024),
	win("data.win.system.opcode", false, 1024),
	win("data.win.system.version", false, 1024),
	win("data.win.system.systemTime", false, 1024),
	textField("data.win.system.message", 8192),

	{Name: "data.win.eventdata.processGuid", Path: "data.win.eventdata.processGuid", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "process"},
	win("data.win.eventdata.parentProcessGuid", true, 1024),
	win("data.win.eventdata.sourceProcessGuid", true, 1024),
	win("data.win.eventdata.targetProcessGuid", true, 1024),
	win("data.win.eventdata.sourceProcessGUID", true, 1024),
	win("data.win.eventdata.targetProcessGUID", true, 1024),
	win("data.win.eventdata.logonGuid", true, 1024),
	win("data.win.eventdata.targetLogonGuid", true, 1024),
	win("data.win.eventdata.processId", false, 1024),
	win("data.win.eventdata.parentProcessId", false, 1024),
	win("data.win.eventdata.sourceProcessId", false, 1024),
	win("data.win.eventdata.targetProcessId", false, 1024),
	win("data.win.eventdata.newProcessId", false, 1024),
	{Name: "data.win.eventdata.image", Path: "data.win.eventdata.image", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "file"},
	{Name: "data.win.eventdata.parentImage", Path: "data.win.eventdata.parentImage", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "file"},
	{Name: "data.win.eventdata.sourceImage", Path: "data.win.eventdata.sourceImage", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "file"},
	{Name: "data.win.eventdata.targetImage", Path: "data.win.eventdata.targetImage", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "file"},
	{Name: "data.win.eventdata.newProcessName", Path: "data.win.eventdata.newProcessName", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "file"},
	{Name: "data.win.eventdata.parentProcessName", Path: "data.win.eventdata.parentProcessName", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "file"},
	win("data.win.eventdata.currentDirectory", true, 1024),
	textField("data.win.eventdata.commandLine", 8192),
	textField("data.win.eventdata.parentCommandLine", 8192),
	textField("data.win.eventdata.callTrace", 8192),
	{Name: "data.win.eventdata.user", Path: "data.win.eventdata.user", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "account"},
	{Name: "data.win.eventdata.accountName", Path: "data.win.eventdata.accountName", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "account"},
	{Name: "data.win.eventdata.subjectUserName", Path: "data.win.eventdata.subjectUserName", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "account"},
	win("data.win.eventdata.subjectDomainName", true, 1024),
	win("data.win.eventdata.subjectUserSid", true, 1024),
	{Name: "data.win.eventdata.targetUserName", Path: "data.win.eventdata.targetUserName", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "account"},
	win("data.win.eventdata.targetDomainName", true, 1024),
	win("data.win.eventdata.targetUserSid", true, 1024),
	win("data.win.eventdata.userID", true, 1024),
	win("data.win.eventdata.accountType", false, 1024),
	win("data.win.eventdata.domain", true, 1024),
	win("data.win.eventdata.ruleName", false, 1024),
	win("data.win.eventdata.utcTime", false, 1024),
	win("data.win.eventdata.grantedAccess", false, 1024),
	win("data.win.eventdata.sourceThreadId", false, 1024),
	win("data.win.eventdata.sourceIp", false, 1024),
	win("data.win.eventdata.destinationIp", false, 1024),
	win("data.win.eventdata.sourcePort", false, 1024),
	win("data.win.eventdata.destinationPort", false, 1024),
	win("data.win.eventdata.protocol", true, 1024),
	win("data.win.eventdata.destinationHostname", true, 1024),
	win("data.win.eventdata.initiated", false, 1024),
	win("data.win.eventdata.ipAddress", false, 1024),
	win("data.win.eventdata.ipPort", false, 1024),
	win("data.win.eventdata.logonType", false, 1024),
	{Name: "data.win.eventdata.targetFilename", Path: "data.win.eventdata.targetFilename", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "file"},
	{Name: "data.win.eventdata.imageLoaded", Path: "data.win.eventdata.imageLoaded", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "file"},
	{Name: "data.win.eventdata.hashes", Path: "data.win.eventdata.hashes", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "file_hash", Wildcard: true},
	{Name: "data.win.eventdata.targetObject", Path: "data.win.eventdata.targetObject", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "registry"},
	win("data.win.eventdata.eventType", false, 1024),
	win("data.win.eventdata.newName", true, 1024),
	textField("data.win.eventdata.details", 8192),
	textField("data.win.eventdata.scriptBlockText", 8192),
	win("data.win.eventdata.scriptBlockId", false, 1024),
	{Name: "data.win.eventdata.path", Path: "data.win.eventdata.path", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "file"},
	win("data.win.eventdata.logonId", true, 1024),
	win("data.win.eventdata.targetLogonId", true, 1024),

	{Name: "normalized.processGuid", Path: "normalized.processGuid", Type: fieldKeyword, CaseInsensitive: true, Query: true, Attr: 1024, Windows: true, Entity: "process"},
	win("normalized.parentProcessGuid", true, 1024),
	win("normalized.sourceProcessGuid", true, 1024),
	win("normalized.targetProcessGuid", true, 1024),
	numberField("normalized.processId", "id", true),
	numberField("normalized.parentProcessId", "id", true),
	numberField("normalized.sourceProcessId", "id", true),
	numberField("normalized.targetProcessId", "id", true),
	numberField("normalized.newProcessId", "id", true),
	numberField("normalized.executionProcessId", "id", true),

	kw("otrf.dataset", false, 256),
	kw("otrf.utc_offset", false, 16),
	kw("otrf.timestamp_source", false, 64),
	kw("otrf.original.channel", false, 1024),
	kw("otrf.original.keywords", false, 64),
	kw("otrf.nxlog.host", false, 1024),
	numberField("otrf.nxlog.port", "id", false),
	kw("otrf.nxlog.tags", false, 64),
	kw("otrf.nxlog.version", false, 16),
	kw("otrf.nxlog.sourceModuleName", false, 64),
	kw("otrf.nxlog.sourceModuleType", false, 64),
	kw("otrf.nxlog.severity", false, 16),
	numberField("otrf.nxlog.severityValue", "id", false),
	kw("otrf.nxlog.eventReceivedTime", false, 40),
	kw("otrf.timestamps.@timestamp", false, 64),
	kw("otrf.timestamps.EventReceivedTime", false, 64),
	kw("otrf.timestamps.EventTime", false, 64),
	kw("otrf.timestamps.UtcTime", false, 64),
	kw("otrf.timestamps.CreationUtcTime", false, 64),
	kw("otrf.timestamps.PreviousCreationUtcTime", false, 64),
	kw("otrf.timestamps.ProcessCreationTime", false, 64),
	kw("otrf.timestamps.ClientCreationTime", false, 64),
	kw("otrf.timestamps.DeviceTime", false, 64),
	kw("otrf.timestamps.NewTime", false, 64),
	kw("otrf.timestamps.OldTime", false, 64),
	kw("otrf.timestamps.PreviousTime", false, 64),
	kw("otrf.timestamps.StartTime", false, 64),
	kw("otrf.timestamps.StopTime", false, 64),

	{Name: "syscheck.path", Path: "syscheck.path", Type: fieldKeyword, Query: true, Attr: 256, Group: "syscheck"},
	{Name: "syscheck.event", Path: "syscheck.event", Type: fieldKeyword, Query: true, Attr: 256, Group: "syscheck"},
	{Name: "syscheck.md5_after", Path: "syscheck.md5_after", Type: fieldKeyword, Query: true, Attr: 256, Group: "syscheck", Entity: "file_hash"},
	{Name: "syscheck.sha1_after", Path: "syscheck.sha1_after", Type: fieldKeyword, Query: true, Attr: 256, Group: "syscheck", Entity: "file_hash"},
	{Name: "syscheck.sha256_after", Path: "syscheck.sha256_after", Type: fieldKeyword, Query: true, Attr: 256, Group: "syscheck", Entity: "file_hash"},

	kw("data.vulnerability.cve", false, 256),
	kw("data.vulnerability.severity", false, 256),
	kw("data.vulnerability.package.name", false, 256),
	kw("data.vulnerability.package.version", false, 256),
	kw("data.vulnerability.status", false, 256),
	{Name: "data.vulnerability.cvss.cvss3.base_score", Path: "data.vulnerability.cvss.cvss3.base_score", Type: fieldKeyword, Query: true, Number: "float"},
	projectOnly("data.vulnerability.title"),

	{Name: "data.virustotal.source.md5", Path: "data.virustotal.source.md5", Type: fieldKeyword, Query: true, Attr: 256, Entity: "file_hash"},
	{Name: "data.virustotal.source.sha1", Path: "data.virustotal.source.sha1", Type: fieldKeyword, Query: true, Attr: 256, Entity: "file_hash"},
	{Name: "data.virustotal.source.file", Path: "data.virustotal.source.file", Type: fieldKeyword, Query: true, Attr: 256, Basename: true},
	kw("data.virustotal.positives", false, 256),

	kw("data.aws.source", false, 256),
	kw("data.aws.accountId", false, 256),
	kw("data.aws.region", false, 256),
	kw("data.aws.type", false, 256),
	kw("data.aws.title", false, 256),
	kw("data.aws.service.action.networkConnectionAction.remoteIpDetails.ipAddressV4", false, 0),
	kw("data.aws.service.action.awsApiCallAction.remoteIpDetails.ipAddressV4", false, 0),
	projectOnly("data.aws.service.action.actionType"),
	projectOnly("data.aws.service.action.networkConnectionAction.connectionDirection"),
	projectOnly("data.aws.service.action.networkConnectionAction.localIpDetails.ipAddressV4"),

	{Name: "data.office365.UserId", Path: "data.office365.UserId", Type: fieldKeyword, CaseInsensitive: true, Query: true, Entity: "account"},
	kw("data.office365.ClientIP", false, 0),
	kw("data.office365.Operation", false, 256),
	kw("data.office365.Workload", false, 256),

	{Name: "data.github.actor", Path: "data.github.actor", Type: fieldKeyword, CaseInsensitive: true, Query: true, Entity: "account"},
	{Name: "data.github.user", Path: "data.github.user", Type: fieldKeyword, Entity: "account"},
	kw("data.github.org", false, 256),
	kw("data.github.action", false, 256),
	kw("data.github.repo", false, 256),

	kw("data.gcp.jsonPayload.sourceIP", false, 0),
	kw("data.gcp.jsonPayload.vmInstanceName", true, 0),
	{Name: "data.gcp.jsonPayload.queryName", Path: "data.gcp.jsonPayload.queryName", Entity: "domain"},
	kw("data.gcp.resource.labels.project_id", false, 256),

	{Name: "data.audit.command", Path: "data.audit.command", Type: fieldKeyword, Query: true, Attr: 256, Basename: true},
	{Name: "data.audit.exe", Path: "data.audit.exe", Type: fieldKeyword, Query: true, Attr: 256, Basename: true},
	kw("data.audit.success", false, 256),
	kw("data.audit.type", false, 256),
	projectOnly("data.audit.file.name"),

	{Name: "data.docker.Action", Path: "data.docker.Action", Type: fieldKeyword, Query: true, Attr: 256, Group: "docker"},
	{Name: "data.docker.Type", Path: "data.docker.Type", Type: fieldKeyword, Query: true, Attr: 256, Group: "docker"},
	{Name: "data.osquery.name", Path: "data.osquery.name", Type: fieldKeyword, Query: true, Attr: 256, Group: "osquery"},
	{Name: "data.osquery.action", Path: "data.osquery.action", Type: fieldKeyword, Query: true, Attr: 256, Group: "osquery"},
	{Name: "data.osquery.pack", Path: "data.osquery.pack", Type: fieldKeyword, Query: true, Attr: 256, Group: "osquery"},

	kw("GeoLocation.country_name", false, 256),
	kw("GeoLocation.city_name", false, 256),
	kw("data.ms-graph.ipAddress", false, 0),
	kw("data.ms-graph.title", false, 256),
	kw("data.ms-graph.severity", false, 256),
	kw("data.ms-graph.category", false, 256),
}

func lookupField(name string) (fieldSpec, bool) {
	name = strings.TrimSpace(name)
	if spec, ok := resolveField(name); ok {
		return spec, true
	}
	// The card numbers object-array elements (syscall.args.0.value). The index
	// stores the object itself, so the filter uses syscall.args.value.
	folded := stripIndexSegments(name)
	if folded != name {
		if spec, ok := resolveField(folded); ok {
			return spec, true
		}
	}
	return fieldSpec{}, false
}

func resolveField(name string) (fieldSpec, bool) {
	if spec, ok := fieldCatalog[name]; ok {
		return spec, true
	}
	if name == "full_log" || !extraFieldName.MatchString(name) || len(name) > 128 {
		return fieldSpec{}, false
	}
	return fieldSpec{Name: name, Path: name, Type: fieldKeyword, Query: true}, true
}

func stripIndexSegments(name string) string {
	parts := strings.Split(name, ".")
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if _, err := strconv.Atoi(part); err == nil {
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(kept, ".")
}

func (spec fieldSpec) sortable() bool  { return spec.Type != fieldText }
func (spec fieldSpec) groupable() bool { return spec.Type != fieldText }

func putRegisteredAttributes(attrs map[string]any, doc document, groups []string, windows bool) {
	for _, spec := range fieldRegistry {
		if spec.Windows && !windows {
			continue
		}
		if spec.Group != "" && !hasGroup(groups, spec.Group) {
			continue
		}
		key := spec.Path
		if spec.List {
			putAttrList(attrs, key, doc.strs(key))
			continue
		}
		switch spec.Number {
		case "level":
			if n, ok := doc.long(key); ok {
				attrs[key] = int(n)
			}
		case "count":
			if n, ok := doc.long(key); ok && n != 0 {
				attrs[key] = int(n)
			}
		case "id":
			if n, ok := doc.long(key); ok {
				attrs[key] = n
			}
		case "float":
			if n, ok := doc.float(key); ok && n > 0 {
				attrs[key] = n
			}
		default:
			if spec.Attr == 0 {
				continue
			}
			value := doc.str(key)
			if spec.Basename {
				value = basename(value)
			}
			putAttrBound(attrs, key, value, spec.Attr)
		}
	}
}

// exactQuery matches a keyword mapping on Path and a text/keyword mapping on Path.keyword.
// A term against the absent form is an unmapped clause and does not fail the search.
func exactQuery(spec fieldSpec, value any) map[string]any {
	if spec.Type != fieldText {
		body := map[string]any{"value": value}
		if spec.CaseInsensitive {
			body["case_insensitive"] = true
		}
		return map[string]any{"term": map[string]any{spec.Path: body}}
	}
	text, _ := value.(string)
	return map[string]any{"bool": map[string]any{
		"should": []any{
			map[string]any{"term": map[string]any{spec.Path: map[string]any{"value": text}}},
			map[string]any{"term": map[string]any{spec.Path + ".keyword": map[string]any{"value": text}}},
		},
		"minimum_should_match": 1,
	}}
}

func containsQuery(spec fieldSpec, value string) (map[string]any, error) {
	if (spec.Type != fieldKeyword && spec.Type != fieldText) || value == "" || len(value) > 256 {
		return nil, &RequestError{Operation: "event search", Message: "contains is not supported for this field"}
	}
	pattern := "*" + escapeWildcard(value) + "*"
	clause := map[string]any{"value": pattern, "case_insensitive": true}
	if spec.Type == fieldKeyword {
		return map[string]any{"wildcard": map[string]any{spec.Path: clause}}, nil
	}
	return map[string]any{"bool": map[string]any{
		"should": []any{
			map[string]any{"wildcard": map[string]any{spec.Path: clause}},
			map[string]any{"wildcard": map[string]any{spec.Path + ".keyword": clause}},
			map[string]any{"match": map[string]any{spec.Path: map[string]any{"query": value}}},
		},
		"minimum_should_match": 1,
	}}, nil
}

func wildcardQuery(spec fieldSpec, pattern string) (map[string]any, error) {
	if (spec.Type != fieldKeyword && spec.Type != fieldText) || len(pattern) > 256 || strings.Count(pattern, "*") > 4 {
		return nil, sourceRequestError("invalid_source_request", "unsupported DQL wildcard")
	}
	clause := map[string]any{"value": pattern}
	if spec.Type == fieldKeyword {
		return map[string]any{"wildcard": map[string]any{spec.Path: clause}}, nil
	}
	return map[string]any{"bool": map[string]any{
		"should": []any{
			map[string]any{"wildcard": map[string]any{spec.Path: clause}},
			map[string]any{"wildcard": map[string]any{spec.Path + ".keyword": clause}},
		},
		"minimum_should_match": 1,
	}}, nil
}
