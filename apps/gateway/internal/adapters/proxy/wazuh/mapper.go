package wazuh

import (
	"net"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/sb0rka/ir/apps/gateway/internal/domain"
)

type mappedAlert struct {
	Event     domain.Event
	Entities  []domain.Entity
	Relations []domain.Relation
}

type mentionState struct {
	ref   domain.EntityRef
	roles []string
}

type entityBuilder struct {
	fetchedAt    time.Time
	eventID      string
	occurredAt   time.Time
	entities     []domain.Entity
	relations    []domain.Relation
	mentionRoles []mentionState
	mentionIdx   map[string]int
	entityIdx    map[string]struct{}
	relationIdx  map[string]struct{}
}

func mapHit(index, documentID string, doc document, fetchedAt time.Time) (mappedAlert, error) {
	index = strings.TrimSpace(index)
	documentID = strings.TrimSpace(documentID)
	if index == "" || documentID == "" {
		return mappedAlert{}, &ResponseError{Operation: "event search", Message: "alert identity is missing"}
	}
	occurredAt, err := parseOccurredAt(doc)
	if err != nil {
		return mappedAlert{}, err
	}
	externalID := index + "/" + documentID
	groups := doc.strs("rule.groups")
	title := boundText(doc.str("rule.description"), 512)
	if title == "" && strings.TrimSpace(doc.str("rule.id")) != "" {
		title = "Wazuh rule " + boundText(doc.str("rule.id"), 64)
	}
	if title == "" {
		title = windowsTitle(doc)
	}
	if title == "" {
		title = telemetryTitle(doc)
	}
	if title == "" {
		title = "Wazuh event"
	}
	eventType := mapEventType(groups)
	if !hasRuleGroups(groups) {
		winType := mapWindowsEventType(doc.str("data.win.system.channel"), doc.str("data.win.system.providerName"), doc.str("data.win.system.eventID"))
		if winType != "" {
			eventType = winType
		} else if telemetryType := mapTelemetryEventType(doc); telemetryType != "" {
			eventType = telemetryType
		}
	}
	windows := windowsContextActive(groups, doc)
	attrs := map[string]any{}
	putRegisteredAttributes(attrs, doc, groups, windows)
	addStoredFields(attrs, doc)
	if hasGroup(groups, "audit_command") || hasGroup(groups, "sudo") || doc.str("data.audit.command") != "" {
		if command := doc.str("data.command"); command != "" {
			putAttr(attrs, "data.audit.command", basename(command))
		}
	}
	level := -1
	if n, ok := doc.long("rule.level"); ok {
		level = int(n)
	}

	builder := &entityBuilder{
		fetchedAt:   fetchedAt,
		eventID:     externalID,
		occurredAt:  occurredAt,
		mentionIdx:  map[string]int{},
		entityIdx:   map[string]struct{}{},
		relationIdx: map[string]struct{}{},
	}
	addFamilyContext(builder, doc, groups)
	suppressEchoedFields(attrs, title)

	event := domain.Event{
		Type:       eventType,
		Title:      title,
		Severity:   mapSeverity(level),
		OccurredAt: occurredAt,
		Entities:   builder.mentions(),
		Attributes: attrs,
		Provenance: domain.Provenance{
			Source:     SourceCode,
			ExternalID: externalID,
			SourceURL:  "wazuh://" + externalID,
			FetchedAt:  fetchedAt,
		},
	}
	return mappedAlert{Event: event, Entities: builder.entities, Relations: builder.relations}, nil
}

func (builder *entityBuilder) add(kind, value string, roles ...string) domain.EntityRef {
	kind = strings.ToLower(strings.TrimSpace(kind))
	value = domain.CanonicalValue(kind, value)
	if kind == "" || value == "" {
		return domain.EntityRef{}
	}
	if len(value) > 512 || strings.IndexFunc(value, unicode.IsControl) >= 0 || sensitiveAssignment.MatchString(value) {
		return domain.EntityRef{}
	}
	if kind == "url" {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Host == "" || parsed.User != nil || sensitiveURLQuery(value) {
			return domain.EntityRef{}
		}
	}
	if kind == "ip" && net.ParseIP(value) == nil {
		return domain.EntityRef{}
	}
	switch kind {
	case "file_hash", "md5", "sha1", "sha256", "hash":
		kind = "file_hash"
		if !validHash(value) {
			return domain.EntityRef{}
		}
	}
	ref := domain.EntityRef{Type: kind, Value: value}
	key := kind + "\x00" + value
	if index, ok := builder.mentionIdx[key]; ok {
		builder.mentionRoles[index].roles = mergeRoles(builder.mentionRoles[index].roles, roles)
	} else {
		builder.mentionIdx[key] = len(builder.mentionRoles)
		builder.mentionRoles = append(builder.mentionRoles, mentionState{ref: ref, roles: mergeRoles(nil, roles)})
	}
	if _, exists := builder.entityIdx[key]; !exists {
		builder.entityIdx[key] = struct{}{}
		provenance := domain.Provenance{
			Source:     SourceCode,
			ExternalID: kind + ":" + value,
			FetchedAt:  builder.fetchedAt,
		}
		builder.entities = append(builder.entities, domain.NewEntity(kind, value, provenance))
	}
	return ref
}

func (builder *entityBuilder) relate(relationType string, source, target domain.EntityRef) {
	if source.Type == "" || target.Type == "" || relationType == "" {
		return
	}
	id := builder.eventID + ":" + relationType + ":" + source.Type + ":" + source.Value + ":" + target.Type + ":" + target.Value
	if _, exists := builder.relationIdx[id]; exists {
		return
	}
	builder.relationIdx[id] = struct{}{}
	occurred := builder.occurredAt
	builder.relations = append(builder.relations, domain.Relation{
		Type:         relationType,
		SourceEntity: source,
		TargetEntity: target,
		OccurredAt:   &occurred,
		Provenance: domain.Provenance{
			Source:     SourceCode,
			ExternalID: id,
			FetchedAt:  builder.fetchedAt,
		},
	})
}

func (builder *entityBuilder) mentions() []domain.EntityMention {
	result := make([]domain.EntityMention, 0, len(builder.mentionRoles))
	for _, item := range builder.mentionRoles {
		result = append(result, domain.EntityMention{EntityRef: item.ref, Roles: append([]string(nil), item.roles...)})
	}
	return result
}

func mergeRoles(existing, added []string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(existing)+len(added))
	for _, role := range append(existing, added...) {
		role = strings.ToLower(strings.TrimSpace(role))
		if role == "" {
			continue
		}
		if _, ok := seen[role]; ok {
			continue
		}
		seen[role] = struct{}{}
		result = append(result, role)
	}
	return result
}

func validHash(value string) bool {
	switch len(value) {
	case 32, 40, 64:
	default:
		return false
	}
	for _, character := range value {
		if (character < '0' || character > '9') && (character < 'a' || character > 'f') {
			return false
		}
	}
	return true
}

func addFamilyContext(builder *entityBuilder, doc document, groups []string) {
	agentHost := builder.add("host", doc.str("agent.name"), "mentions")
	agentIP := builder.add("ip", doc.str("agent.ip"), "mentions")
	if agentHost.Type != "" && agentIP.Type != "" {
		builder.relate("has_interface", agentHost, agentIP)
	}

	eventType := mapEventType(groups)
	builder.add("host", doc.str("host.name"), "object")
	builder.add("host", doc.str("data.system_name"), "object")
	builder.add("ip", doc.str("host.ip"), "mentions")
	builder.add("ip", doc.str("network.destination_ip"), "dst")
	builder.add("file", doc.str("file.path"), "file")
	srcIP := builder.add("ip", doc.str("data.srcip"), "src")
	dstIP := builder.add("ip", doc.str("data.dstip"), "dst")
	srcUser := builder.add("account", doc.str("data.srcuser"), "actor")
	_ = builder.add("account", doc.str("data.dstuser"), "object", "account")
	if doc.str("data.url") != "" {
		builder.add("url", doc.str("data.url"), "object")
	}

	addWindowsContext(builder, doc, groups)

	if hasGroup(groups, "syscheck") {
		hash := doc.str("syscheck.sha256_after")
		if hash == "" {
			hash = doc.str("syscheck.sha1_after")
		}
		if hash == "" {
			hash = doc.str("syscheck.md5_after")
		}
		builder.add("file_hash", hash, "file")
	}

	if doc.str("data.aws.source") != "" || hasGroup(groups, "aws") || hasGroup(groups, "aws_guardduty") {
		remote := doc.str("data.aws.service.action.networkConnectionAction.remoteIpDetails.ipAddressV4")
		if remote == "" {
			remote = doc.str("data.aws.service.action.awsApiCallAction.remoteIpDetails.ipAddressV4")
		}
		local := doc.str("data.aws.service.action.networkConnectionAction.localIpDetails.ipAddressV4")
		direction := strings.ToUpper(doc.str("data.aws.service.action.networkConnectionAction.connectionDirection"))
		remoteRef := domain.EntityRef{}
		localRef := domain.EntityRef{}
		if direction == "INBOUND" {
			remoteRef = builder.add("ip", remote, "src")
			localRef = builder.add("ip", local, "object")
		} else {
			remoteRef = builder.add("ip", remote, "dst")
			localRef = builder.add("ip", local, "object")
		}
		if localRef.Type != "" && remoteRef.Type != "" {
			builder.relate("connected_to", localRef, remoteRef)
		}
	}

	if hasGroup(groups, "office365") || doc.str("data.office365.UserId") != "" {
		builder.add("account", doc.str("data.office365.UserId"), "actor")
		builder.add("ip", doc.str("data.office365.ClientIP"), "src")
	}
	if hasGroup(groups, "ms-graph") || doc.str("data.ms-graph.ipAddress") != "" {
		builder.add("ip", doc.str("data.ms-graph.ipAddress"), "src")
	}
	if hasGroup(groups, "github") || doc.str("data.github.actor") != "" {
		builder.add("account", doc.str("data.github.actor"), "actor")
		builder.add("account", doc.str("data.github.user"), "object")
	}
	if hasGroup(groups, "gcp") || doc.str("data.gcp.jsonPayload.sourceIP") != "" {
		builder.add("ip", doc.str("data.gcp.jsonPayload.sourceIP"), "src")
		builder.add("host", doc.str("data.gcp.jsonPayload.vmInstanceName"), "object")
		builder.add("domain", strings.TrimSuffix(doc.str("data.gcp.jsonPayload.queryName"), "."), "object")
	}
	if hasGroup(groups, "virustotal") || doc.str("data.virustotal.source.sha1") != "" {
		builder.add("file_hash", doc.str("data.virustotal.source.sha1"), "file")
		builder.add("file_hash", doc.str("data.virustotal.source.md5"), "file")
	}

	if eventType == "authentication.success" || eventType == "authentication.failure" {
		if srcUser.Type != "" && agentHost.Type != "" {
			builder.relate("authenticated_to", srcUser, agentHost)
		}
		if srcIP.Type != "" && agentHost.Type != "" {
			builder.relate("connected_to", srcIP, agentHost)
		}
	} else if srcIP.Type != "" && agentHost.Type != "" && (hasGroup(groups, "web") || hasGroup(groups, "accesslog") || hasGroup(groups, "sshd")) {
		builder.relate("connected_to", srcIP, agentHost)
	}
	if srcIP.Type != "" && dstIP.Type != "" {
		builder.relate("connected_to", srcIP, dstIP)
	}
}
