package wazuh

import (
	"strings"

	"github.com/sb0rka/ir/apps/gateway/internal/domain"
)

func telemetryTitle(doc document) string {
	parts := make([]string, 0, 4)
	for _, part := range []string{doc.str("event.name"), doc.str("process.name"), doc.str("dns.query"), doc.str("network.destination_ip"), doc.str("file.path")} {
		part = boundText(part, 180)
		if part == "" {
			continue
		}
		parts = append(parts, part)
		if len(parts) == 3 {
			break
		}
	}
	return boundText(strings.Join(parts, " "), 512)
}

func mapTelemetryEventType(doc document) string {
	kind := strings.ToLower(strings.TrimSpace(doc.str("event.kind")))
	name := strings.ToLower(strings.TrimSpace(doc.str("event.name")))
	switch {
	case kind == "dns" || name == "dns":
		return "dns.query"
	case name == "connect":
		return "network.connection"
	case kind == "process" || name != "":
		return "process.audit"
	default:
		return ""
	}
}

func windowsTitle(doc document) string {
	parts := make([]string, 0, 3)
	for _, part := range []string{doc.str("data.win.system.providerName"), doc.str("data.win.system.channel"), doc.str("data.win.system.eventID")} {
		part = boundText(part, 160)
		if part == "" {
			continue
		}
		parts = append(parts, part)
	}
	return boundText(strings.Join(parts, " "), 512)
}

func hasRuleGroups(groups []string) bool {
	for _, group := range groups {
		if strings.TrimSpace(group) != "" {
			return true
		}
	}
	return false
}

type windowsFamily struct {
	match string
	byID  map[string]string
}

// windowsFamilies maps a channel or provider family and an event id to an event type.
// The first matching family wins, and an unknown id in a known family stays a windows event.
var windowsFamilies = []windowsFamily{
	{match: "sysmon", byID: map[string]string{
		"1": "process.create", "5": "process.terminate", "3": "network.connection", "7": "image.load",
		"8": "process.access", "10": "process.access", "2": "file.change", "11": "file.change",
		"15": "file.change", "23": "file.change", "12": "registry.change", "13": "registry.change",
		"14": "registry.change", "22": "dns.query",
	}},
	{match: "powershell", byID: map[string]string{"4103": "script.execution", "4104": "script.execution", "800": "script.execution"}},
	{match: "security", byID: map[string]string{
		"4624": "authentication.success", "4648": "authentication.success", "4625": "authentication.failure",
		"4688": "process.create", "4689": "process.terminate",
	}},
}

func mapWindowsEventType(channel, provider, eventID string) string {
	if strings.TrimSpace(eventID) == "" && strings.TrimSpace(channel) == "" && strings.TrimSpace(provider) == "" {
		return ""
	}
	id := strings.TrimSpace(eventID)
	label := strings.ToLower(channel + " " + provider)
	for _, family := range windowsFamilies {
		if !strings.Contains(label, family.match) {
			continue
		}
		if eventType, ok := family.byID[id]; ok {
			return eventType
		}
		return "windows.event"
	}
	return "windows.event"
}

func addWindowsContext(builder *entityBuilder, doc document, groups []string) {
	if !windowsContextActive(groups, doc) {
		return
	}
	builder.add("account", doc.str("data.win.eventdata.targetUserName"), "account")
	builder.add("ip", doc.str("data.win.eventdata.ipAddress"), "src")
	winHost := builder.add("host", doc.str("data.win.system.computer"), "object")
	winIP := builder.add("ip", doc.str("data.win.eventdata.ipAddress"))
	if winHost.Type != "" && winIP.Type != "" {
		builder.relate("connected_to", winIP, winHost)
	}
	builder.add("host", doc.str("data.system_name"), "object")
	builder.add("account", doc.str("data.dstuser"), "account")

	processRef := addProcess(builder, doc.str("data.win.eventdata.processGuid"), "object")
	if ref := addProcess(builder, doc.str("normalized.processGuid"), "object"); processRef.Type == "" {
		processRef = ref
	}
	parentRef := addProcess(builder, doc.str("data.win.eventdata.parentProcessGuid"), "actor")
	if ref := addProcess(builder, doc.str("normalized.parentProcessGuid"), "actor"); parentRef.Type == "" {
		parentRef = ref
	}
	if parentRef.Type != "" && processRef.Type != "" {
		builder.relate("spawned", parentRef, processRef)
	}
	sourceRef := firstProcess(builder, "actor", doc.str("data.win.eventdata.sourceProcessGuid"), doc.str("data.win.eventdata.sourceProcessGUID"), doc.str("normalized.sourceProcessGuid"))
	targetRef := firstProcess(builder, "object", doc.str("data.win.eventdata.targetProcessGuid"), doc.str("data.win.eventdata.targetProcessGUID"), doc.str("normalized.targetProcessGuid"))
	if sourceRef.Type != "" && targetRef.Type != "" {
		builder.relate("accessed", sourceRef, targetRef)
	}
	if processRef.Type != "" && winHost.Type != "" {
		builder.relate("executed_on", processRef, winHost)
	}

	builder.add("account", doc.str("data.win.eventdata.user"), "actor")
	builder.add("account", doc.str("data.win.eventdata.accountName"), "account")
	builder.add("account", doc.str("data.win.eventdata.subjectUserName"), "actor")

	src := builder.add("ip", doc.str("data.win.eventdata.sourceIp"), "src")
	dst := builder.add("ip", doc.str("data.win.eventdata.destinationIp"), "dst")
	if src.Type != "" && dst.Type != "" {
		builder.relate("connected_to", src, dst)
	}
	builder.add("host", doc.str("data.win.eventdata.destinationHostname"), "dst")

	addFile(builder, doc.str("data.win.eventdata.image"), "file")
	addFile(builder, doc.str("data.win.eventdata.parentImage"), "file")
	addFile(builder, doc.str("data.win.eventdata.sourceImage"), "file")
	addFile(builder, doc.str("data.win.eventdata.targetImage"), "file")
	addFile(builder, doc.str("data.win.eventdata.newProcessName"), "file")
	addFile(builder, doc.str("data.win.eventdata.parentProcessName"), "file")
	addFile(builder, doc.str("data.win.eventdata.targetFilename"), "file")
	addFile(builder, doc.str("data.win.eventdata.imageLoaded"), "file")
	addFile(builder, doc.str("data.win.eventdata.path"), "file")
	addWindowsHashes(builder, doc.str("data.win.eventdata.hashes"))
	builder.add("registry", doc.str("data.win.eventdata.targetObject"), "object")
}

func windowsContextActive(groups []string, doc document) bool {
	if hasGroup(groups, "win_authentication_failed") || hasGroup(groups, "windows") {
		return true
	}
	for _, path := range []string{
		"data.win.system.computer", "data.win.system.eventID", "data.win.system.channel", "data.win.system.providerName", "data.win.system.message",
		"data.win.eventdata.targetUserName", "data.win.eventdata.ipAddress", "data.win.eventdata.processId", "data.win.eventdata.processGuid", "data.win.eventdata.parentProcessGuid",
		"data.win.eventdata.sourceProcessGuid", "data.win.eventdata.targetProcessGuid", "data.win.eventdata.sourceProcessGUID", "data.win.eventdata.targetProcessGUID",
		"data.win.eventdata.commandLine", "data.win.eventdata.image", "data.win.eventdata.user", "data.win.eventdata.scriptBlockText", "data.win.eventdata.hashes",
		"data.win.eventdata.targetFilename", "data.win.eventdata.targetObject", "data.win.eventdata.sourceIp", "data.win.eventdata.newProcessName",
		"normalized.processGuid", "normalized.parentProcessGuid",
	} {
		if strings.TrimSpace(doc.str(path)) != "" {
			return true
		}
	}
	if _, ok := doc.long("normalized.processId"); ok {
		return true
	}
	if _, ok := doc.long("normalized.parentProcessId"); ok {
		return true
	}
	return false
}

func addProcess(builder *entityBuilder, guid, role string) domain.EntityRef {
	guid = canonicalProcessGUID(guid)
	if guid == "" {
		return domain.EntityRef{}
	}
	return builder.add("process", guid, role)
}

func firstProcess(builder *entityBuilder, role string, guids ...string) domain.EntityRef {
	var found domain.EntityRef
	for _, guid := range guids {
		ref := addProcess(builder, guid, role)
		if found.Type == "" {
			found = ref
		}
	}
	return found
}

func canonicalProcessGUID(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func addFile(builder *entityBuilder, path, role string) {
	builder.add("file", strings.TrimSpace(path), role)
}

func addWindowsHashes(builder *entityBuilder, raw string) {
	for _, part := range strings.Split(raw, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "md5", "sha1", "sha256", "imphash":
			builder.add("file_hash", value, "file")
		}
	}
}

func putAttrBound(attrs map[string]any, key, value string, limit int) {
	value = boundText(value, limit)
	if value == "" {
		return
	}
	attrs[key] = value
}
