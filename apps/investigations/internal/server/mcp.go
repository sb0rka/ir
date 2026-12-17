package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/sb0rka/ir/apps/investigations/internal/domain/model"
	"github.com/sb0rka/ir/apps/investigations/internal/gatewayclient"
	"github.com/sb0rka/ir/apps/investigations/internal/store"
	"github.com/sb0rka/ir/apps/investigations/internal/transport/httperr"
	"github.com/sb0rka/ir/apps/investigations/internal/transport/socctx"
	"github.com/sb0rka/ir/packages/contract/events"
	gatewaycontract "github.com/sb0rka/ir/packages/contract/gateway"
	"github.com/sb0rka/ir/packages/contract/graph"
	"github.com/sb0rka/ir/packages/contract/hypotheses"
	"github.com/sb0rka/ir/packages/contract/investigations"
	"github.com/sb0rka/ir/packages/contract/reference"
)

type investigationArgs struct {
	Projection      string              `json:"projection,omitempty" jsonschema:"raw (default) or grouped; grouped returns lossless expansion restricted to this investigation or hypothesis, never the entire tree"`
	InvestigationID openapi_types.UUID  `json:"investigation_id" jsonschema:"Investigation UUID"`
	HypothesisID    *openapi_types.UUID `json:"hypothesis_id,omitempty" jsonschema:"Optional hypothesis UUID; when set, read only its graph projection"`
}

type listEventsArgs struct {
	InvestigationID openapi_types.UUID `json:"investigation_id" jsonschema:"Investigation UUID"`
	Limit           *events.Limit      `json:"limit,omitempty" jsonschema:"Page size from 1 to 200"`
	Cursor          *events.Cursor     `json:"cursor,omitempty" jsonschema:"Cursor returned by the previous page"`
}

type listInvestigationsArgs struct {
	ParentID *openapi_types.UUID `json:"parent_id,omitempty" jsonschema:"Investigation UUID whose direct children to list; omit to list root investigations"`
	Q        *string             `json:"q,omitempty" jsonschema:"Substring of the title"`
	Limit    *int                `json:"limit,omitempty" jsonschema:"Page size from 1 to 200"`
	Cursor   *string             `json:"cursor,omitempty" jsonschema:"Cursor returned by the previous page"`
}

type listedInvestigation struct {
	ID        string    `json:"id"`
	ParentID  *string   `json:"parent_id,omitempty"`
	Title     string    `json:"title"`
	Status    string    `json:"status"`
	Children  int       `json:"children"`
	UpdatedAt time.Time `json:"updated_at"`
}

type listInvestigationsResult struct {
	Investigations []listedInvestigation `json:"investigations"`
	NextCursor     *string               `json:"next_cursor,omitempty"`
}

type listHypothesesArgs struct {
	InvestigationID openapi_types.UUID `json:"investigation_id" jsonschema:"Investigation UUID"`
	Limit           *int               `json:"limit,omitempty" jsonschema:"Page size from 1 to 200"`
	Cursor          *string            `json:"cursor,omitempty" jsonschema:"Cursor returned by the previous page"`
}

type listedHypothesis struct {
	ID        string `json:"id"`
	Statement string `json:"statement"`
	Status    string `json:"status"`
}

type listHypothesesResult struct {
	Hypotheses []listedHypothesis `json:"hypotheses"`
	NextCursor *string            `json:"next_cursor,omitempty"`
}

// MCP-facing AgentResultBatch fields carry descriptions that generated OpenAPI
// structs omit — without them agents confuse event_ref/entity_ref with URNs or
// source objects.
type mcpAgentEventSelection struct {
	Ref           string `json:"ref" jsonschema:"Batch-local id referenced by nodes[].event_ref"`
	SourceCode    string `json:"source_code" jsonschema:"Gateway source_code copied from MCP results"`
	SourceEventId string `json:"source_event_id" jsonschema:"Gateway source_event_id copied from MCP results"`
}

type mcpAgentEntitySelection struct {
	Ref            string `json:"ref" jsonschema:"Batch-local id referenced by nodes[].entity_ref"`
	SourceCode     string `json:"source_code" jsonschema:"Gateway source_code copied from MCP results"`
	SourceEntityId string `json:"source_entity_id" jsonschema:"Gateway source_entity_id copied from MCP results (e.g. account:dkrylova\\administrator). Value must contain a single backslash; doubled backslashes are tolerated"`
}

type mcpAgentNode struct {
	Ref       string              `json:"ref" jsonschema:"Batch-local node id used by edges source_ref/target_ref and evidence_event_refs"`
	Why       string              `json:"why" jsonschema:"Why this node belongs on the graph: what the event/entity shows for the task"`
	EventRef  *string             `json:"event_ref,omitempty" jsonschema:"Batch-local events[].ref from this same request — not a URN and not a source object"`
	EntityRef *string             `json:"entity_ref,omitempty" jsonschema:"Batch-local entities[].ref from this same request — not a URN and not a source object"`
	EventId   *openapi_types.UUID `json:"event_id,omitempty" jsonschema:"UUID of an event already attached to this investigation"`
	EntityId  *openapi_types.UUID `json:"entity_id,omitempty" jsonschema:"UUID of an entity already attached to this investigation"`
	NodeId    *openapi_types.UUID `json:"node_id,omitempty" jsonschema:"UUID of an existing graph node"`
}

type mcpAgentEdge struct {
	SourceRef         string   `json:"source_ref" jsonschema:"Batch-local nodes[].ref of the edge source"`
	TargetRef         string   `json:"target_ref" jsonschema:"Batch-local nodes[].ref of the edge target"`
	RelationCode      string   `json:"relation_code" jsonschema:"Relation code from get_investigation_reference matching source/target kinds"`
	Why               string   `json:"why" jsonschema:"Concise evidence-based rationale; stored as proposed for analyst review"`
	Confidence        *float32 `json:"confidence,omitempty" jsonschema:"Optional confidence from 0 to 1"`
	EvidenceEventRefs []string `json:"evidence_event_refs" jsonschema:"Batch-local nodes[].ref values of event nodes from this same batch"`
}

type addAgentResultsArgs struct {
	InvestigationID      openapi_types.UUID                   `json:"investigation_id" jsonschema:"Investigation UUID"`
	HypothesisID         *openapi_types.UUID                  `json:"hypothesis_id,omitempty" jsonschema:"Optional active hypothesis UUID; when set, add explicit results to its graph projection"`
	Events               []mcpAgentEventSelection             `json:"events" jsonschema:"Gateway events to import; empty when nodes use event_id or node_id only"`
	Entities             []mcpAgentEntitySelection            `json:"entities" jsonschema:"Gateway entities to import; empty when nodes use entity_id or node_id only"`
	Nodes                []mcpAgentNode                       `json:"nodes" jsonschema:"Each node needs ref plus exactly one locator: event_ref, entity_ref, event_id, entity_id, or node_id"`
	Edges                []mcpAgentEdge                       `json:"edges" jsonschema:"Proposed evidence-backed edges between nodes in this batch"`
	EntityGroupProposals *[]investigations.AgentGroupProposal `json:"entity_group_proposals,omitempty" jsonschema:"Optional proposed resolved_entity groups using batch-local node refs; proposals never confirm grouping"`
	EventGroupProposals  *[]investigations.AgentGroupProposal `json:"event_group_proposals,omitempty" jsonschema:"Optional proposed event groups using batch-local node refs; proposals never confirm grouping"`
}

func (args addAgentResultsArgs) toBatch() investigations.AgentResultBatch {
	batch := investigations.AgentResultBatch{
		Events:               make([]investigations.AgentEventSelection, len(args.Events)),
		Entities:             make([]investigations.AgentEntitySelection, len(args.Entities)),
		Nodes:                make([]investigations.AgentNode, len(args.Nodes)),
		Edges:                make([]investigations.AgentEdge, len(args.Edges)),
		EntityGroupProposals: args.EntityGroupProposals,
		EventGroupProposals:  args.EventGroupProposals,
	}
	for i, event := range args.Events {
		batch.Events[i] = investigations.AgentEventSelection{
			Ref: event.Ref, SourceCode: event.SourceCode, SourceEventId: event.SourceEventId,
		}
	}
	for i, entity := range args.Entities {
		batch.Entities[i] = investigations.AgentEntitySelection{
			Ref: entity.Ref, SourceCode: entity.SourceCode, SourceEntityId: entity.SourceEntityId,
		}
	}
	for i, node := range args.Nodes {
		batch.Nodes[i] = investigations.AgentNode{
			Ref: node.Ref, Why: node.Why, EventRef: node.EventRef, EntityRef: node.EntityRef,
			EventId: node.EventId, EntityId: node.EntityId, NodeId: node.NodeId,
		}
	}
	for i, edge := range args.Edges {
		batch.Edges[i] = investigations.AgentEdge{
			SourceRef: edge.SourceRef, TargetRef: edge.TargetRef, RelationCode: edge.RelationCode,
			Why: edge.Why, Confidence: edge.Confidence, EvidenceEventRefs: edge.EvidenceEventRefs,
		}
	}
	return batch
}

func (s *Server) MCPHandler() http.Handler {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "sb0rka-investigation",
		Version: "1.0.0",
	}, nil)
	mcp.AddTool[investigationArgs, any](server, mcpTool[investigationArgs](
		"get_investigation_graph",
		"Read this investigation or hypothesis graph, including proposed agent edges. projection defaults to raw; grouped folds confirmed tree-local groups without importing sibling evidence.",
	), s.getInvestigationGraphTool)
	mcp.AddTool[listEventsArgs, any](server, mcpTool[listEventsArgs](
		"list_investigation_events",
		"Read one page of the investigation timeline.",
	), s.listInvestigationEventsTool)
	mcp.AddTool[listInvestigationsArgs, any](server, mcpTool[listInvestigationsArgs](
		"list_investigations",
		"List investigations in the authenticated project. Without parent_id only root investigations are returned; a row with children > 0 has child investigations, list them with parent_id set to that row's id. "+
			"Returns id, parent_id, title, status, children, and updated_at. Use this when the user did not give an investigation UUID.",
	), s.listInvestigationsTool)
	mcp.AddTool[listHypothesesArgs, any](server, mcpTool[listHypothesesArgs](
		"list_investigation_hypotheses",
		"List hypotheses of one investigation. Returns id, statement, and status (proposed, active, resolved); writes with hypothesis_id are accepted only for an active hypothesis. "+
			"Use this when the user refers to a hypothesis but does not give its UUID.",
	), s.listInvestigationHypothesesTool)
	mcp.AddTool[addAgentResultsArgs, any](server, mcpTool[addAgentResultsArgs](
		"add_investigation_agent_results",
		"Atomically add graph nodes, proposed evidence-backed edges, and optional entity/event group proposals. "+
			"Group proposals require batch-local node references, evidence and reasons; they never confirm grouping. "+
			"Optionally scope the nodes to an active hypothesis. "+
			"Prefer import_entity_events when the task is to find events for one entity and put them on the graph. "+
			"To import Gateway evidence manually: put events[{ref,source_code,source_event_id}] and entities[{ref,source_code,source_entity_id}], "+
			"then nodes use event_ref/entity_ref equal to those batch-local refs (never URNs or {source_code,...} objects). "+
			"Already-attached evidence uses event_id/entity_id/node_id instead. Never put an IR UUID into source_entity_id/source_event_id. "+
			"Everything written here stays proposed until an analyst reviews it, and review happens on edges: every event node must have at least one edge (source_ref = that event node, evidence_event_refs = [that node]) to an entity node — the host/account the issue names, via nodes[].entity_id when it is already on the graph or entities[] with source_entity_id \"<type>:<value>\" copied from the event's entities. Event nodes without edges are rejected. "+
			"Example: events:[{ref:\"e0\",source_code:\"mock\",source_event_id:\"evt-1\"}], "+
			"entities:[{ref:\"a0\",source_code:\"mock\",source_entity_id:\"ent-1\"}], "+
			"nodes:[{ref:\"n-event\",why:\"matched task evidence\",event_ref:\"e0\"},{ref:\"n-entity\",why:\"task target\",entity_ref:\"a0\"}], "+
			"edges:[{source_ref:\"n-event\",target_ref:\"n-entity\",relation_code:\"actor\",why:\"…\",evidence_event_refs:[\"n-event\"]}].",
	), s.addInvestigationAgentResultsTool)
	mcp.AddTool[importEntityEventsArgs, any](server, withEventQueryGrammar(mcpTool[importEntityEventsArgs](
		"import_entity_events",
		"Find Gateway events for one entity and import them onto the investigation graph with proposed role edges. "+
			"Pass entity.entity_id when the issue/graph already has an IR UUID, or entity.type+entity.value otherwise. "+
			"If the issue names a predicate or order, pass it via filter/sort instead of hand-building a Gateway batch. "+
			"Never put an IR UUID into type/value. Prefer this over manually assembling add_investigation_agent_results for the common enrich-entity workflow. "+
			"Example: entity:{entity_id:\"b71336ed-25f7-42fa-840a-688ceb087c74\"}, time_range optional, limit defaults to 50.",
	)), s.importEntityEventsTool)
	mcp.AddTool[struct{}, any](server, mcpTool[struct{}](
		"get_investigation_reference",
		"Read IR entity and relation dictionaries. Check relation endpoint kinds and direction before submitting edges.",
	), s.getInvestigationReferenceTool)
	addGatewayTools(server, s)

	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{Stateless: true})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		}
		handler.ServeHTTP(w, r)
	})
}

func mcpTool[T any](name, description string) *mcp.Tool {
	schema, err := jsonschema.For[T](&jsonschema.ForOptions{TypeSchemas: map[reflect.Type]*jsonschema.Schema{
		reflect.TypeFor[uuid.UUID](): {Type: "string", Format: "uuid"},
		reflect.TypeFor[time.Time](): {Type: "string", Format: "date-time"},
	}})
	if err != nil {
		panic(err)
	}
	return &mcp.Tool{Name: name, Description: description, InputSchema: schema}
}

// Both import and search expose the same explicit native-language boundary.
func withEventQueryGrammar(tool *mcp.Tool) *mcp.Tool {
	schema, ok := tool.InputSchema.(*jsonschema.Schema)
	if !ok || schema == nil {
		return tool
	}
	if filter := schema.Properties["filter"]; filter != nil {
		filter.Description += " wazuh_dql uses field:value, field:*, ranges and unquoted * wildcards on keywords. " +
			"pt_pdql uses field = \"value\", field contains \"value\", ranges and null checks, with no in operator. " +
			"Use AND/OR/NOT and parentheses. With no filter_language, use the source's legacy predicate syntax, e.g. field = \"value\". " +
			"Use predicates without pipelines or raw DSL. Response flags (truncated, total, limit) are not filter fields."
	}
	return tool
}

func (s *Server) getInvestigationGraphTool(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	args investigationArgs,
) (*mcp.CallToolResult, any, error) {
	id, err := requireMCPInvestigation(args.InvestigationID)
	if err != nil {
		return mcpFailure(err)
	}
	if err := requireMCPHypothesis(args.HypothesisID); err != nil {
		return mcpFailure(err)
	}
	if args.Projection != "" && args.Projection != "raw" && args.Projection != "grouped" {
		return mcpFailure(errors.New("invalid arguments: projection must be raw or grouped"))
	}
	if args.Projection == "grouped" {
		value, err := s.groupProjection(ctx, id, args.HypothesisID, false, nil, nil)
		if err != nil {
			return mcpFailure(err)
		}
		return nil, value, nil
	}
	if args.HypothesisID != nil {
		response, err := s.GetHypothesisGraph(ctx, graph.GetHypothesisGraphRequestObject{
			InvestigationId: id,
			HypothesisId:    *args.HypothesisID,
			Params:          graph.GetHypothesisGraphParams{},
		})
		if err != nil {
			return mcpFailure(err)
		}
		value, ok := response.(graph.GetHypothesisGraph200JSONResponse)
		if !ok {
			return mcpFailure(errors.New("tool returned an unexpected response"))
		}
		return nil, graph.HypothesisGraph(value), nil
	}
	response, err := s.GetGraph(ctx, graph.GetGraphRequestObject{
		InvestigationId: id,
		Params:          graph.GetGraphParams{},
	})
	if err != nil {
		return mcpFailure(err)
	}
	value, ok := response.(graph.GetGraph200JSONResponse)
	if !ok {
		return mcpFailure(errors.New("tool returned an unexpected response"))
	}
	return nil, graph.Graph(value), nil
}

func (s *Server) listInvestigationEventsTool(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	args listEventsArgs,
) (*mcp.CallToolResult, any, error) {
	id, err := requireMCPInvestigation(args.InvestigationID)
	if err != nil {
		return mcpFailure(err)
	}
	if args.Limit != nil && (*args.Limit < 1 || *args.Limit > 200) {
		return mcpFailure(errors.New("invalid arguments: limit must be between 1 and 200"))
	}
	response, err := s.ListEvents(ctx, events.ListEventsRequestObject{
		InvestigationId: id,
		Params: events.ListEventsParams{
			Limit:  args.Limit,
			Cursor: args.Cursor,
		},
	})
	if err != nil {
		return mcpFailure(err)
	}
	value, ok := response.(events.ListEvents200JSONResponse)
	if !ok {
		return mcpFailure(errors.New("tool returned an unexpected response"))
	}
	return nil, events.EventPage(value), nil
}

func (s *Server) addInvestigationAgentResultsTool(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	args addAgentResultsArgs,
) (*mcp.CallToolResult, any, error) {
	id, err := requireMCPInvestigation(args.InvestigationID)
	if err != nil {
		return mcpFailure(err)
	}
	if err := requireMCPHypothesis(args.HypothesisID); err != nil {
		return mcpFailure(err)
	}
	if len(args.Events) > 500 || len(args.Entities) > 2000 {
		return mcpFailure(errors.New("invalid arguments: expected at most 500 events and at most 2000 entities"))
	}

	body := investigations.AddAgentResultsJSONRequestBody(args.toBatch())
	for _, edge := range args.Edges {
		if edge.Confidence != nil && (*edge.Confidence < 0 || *edge.Confidence > 1) {
			return mcpFailure(errors.New("invalid arguments: edge confidence must be between 0 and 1"))
		}
	}

	if args.HypothesisID != nil {
		response, err := s.AddHypothesisAgentResults(ctx, investigations.AddHypothesisAgentResultsRequestObject{
			InvestigationId: id,
			HypothesisId:    *args.HypothesisID,
			Params:          investigations.AddHypothesisAgentResultsParams{},
			Body:            &body,
		})
		if err != nil {
			return mcpFailure(err)
		}
		value, ok := response.(investigations.AddHypothesisAgentResults201JSONResponse)
		if !ok {
			return mcpFailure(errors.New("tool returned an unexpected response"))
		}
		return nil, investigations.ContextImportResult(value), nil
	}

	response, err := s.AddAgentResults(ctx, investigations.AddAgentResultsRequestObject{
		InvestigationId: id,
		Body:            &body,
	})
	if err != nil {
		return mcpFailure(err)
	}
	value, ok := response.(investigations.AddAgentResults201JSONResponse)
	if !ok {
		return mcpFailure(errors.New("tool returned an unexpected response"))
	}
	return nil, investigations.ContextImportResult(value), nil
}

func (s *Server) listInvestigationsTool(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	args listInvestigationsArgs,
) (*mcp.CallToolResult, any, error) {
	if args.ParentID != nil && *args.ParentID == uuid.Nil {
		return mcpFailure(errors.New("invalid arguments: parent_id must be a non-zero UUID"))
	}
	response, err := s.ListInvestigations(ctx, investigations.ListInvestigationsRequestObject{
		Params: investigations.ListInvestigationsParams{
			ParentId: args.ParentID, Q: args.Q, Limit: args.Limit, Cursor: args.Cursor,
		},
	})
	if err != nil {
		return mcpFailure(err)
	}
	page, ok := response.(investigations.ListInvestigations200JSONResponse)
	if !ok {
		return mcpFailure(errors.New("tool returned an unexpected response"))
	}
	items := make([]listedInvestigation, 0, len(page.Investigations))
	for _, item := range page.Investigations {
		listed := listedInvestigation{
			ID: item.Id.String(), Title: item.Title, Status: string(item.Status),
			Children: item.Counters.Children, UpdatedAt: item.UpdatedAt,
		}
		if item.ParentId != nil {
			parentID := item.ParentId.String()
			listed.ParentID = &parentID
		}
		items = append(items, listed)
	}
	return nil, listInvestigationsResult{Investigations: items, NextCursor: page.NextCursor}, nil
}

func (s *Server) listInvestigationHypothesesTool(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	args listHypothesesArgs,
) (*mcp.CallToolResult, any, error) {
	id, err := requireMCPInvestigation(args.InvestigationID)
	if err != nil {
		return mcpFailure(err)
	}
	response, err := s.ListHypotheses(ctx, hypotheses.ListHypothesesRequestObject{
		InvestigationId: id,
		Params:          hypotheses.ListHypothesesParams{Limit: args.Limit, Cursor: args.Cursor},
	})
	if err != nil {
		return mcpFailure(err)
	}
	page, ok := response.(hypotheses.ListHypotheses200JSONResponse)
	if !ok {
		return mcpFailure(errors.New("tool returned an unexpected response"))
	}
	items := make([]listedHypothesis, 0, len(page.Hypotheses))
	for _, item := range page.Hypotheses {
		items = append(items, listedHypothesis{ID: item.Id.String(), Statement: item.Statement, Status: string(item.Status)})
	}
	return nil, listHypothesesResult{Hypotheses: items, NextCursor: page.NextCursor}, nil
}

func (s *Server) getInvestigationReferenceTool(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	_ struct{},
) (*mcp.CallToolResult, any, error) {
	response, err := s.GetReference(ctx, reference.GetReferenceRequestObject{})
	if err != nil {
		return mcpFailure(err)
	}
	value, ok := response.(reference.GetReference200JSONResponse)
	if !ok {
		return mcpFailure(errors.New("tool returned an unexpected response"))
	}
	return nil, reference.Reference(value), nil
}

func requireMCPInvestigation(id openapi_types.UUID) (uuid.UUID, error) {
	if id == uuid.Nil {
		return uuid.Nil, errors.New("invalid arguments: investigation_id must be a non-zero UUID")
	}
	return id, nil
}

func requireMCPHypothesis(id *openapi_types.UUID) error {
	if id != nil && *id == uuid.Nil {
		return errors.New("invalid arguments: hypothesis_id must be a non-zero UUID")
	}
	return nil
}

func mcpFailure(err error) (*mcp.CallToolResult, any, error) {
	message := "internal server error"
	var domain *httperr.Error
	if errors.As(err, &domain) {
		message = domain.Message
	} else if err != nil && strings.HasPrefix(err.Error(), "invalid arguments") {
		message = err.Error()
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: message}},
		IsError: true,
	}, nil, nil
}

// MCP-facing Gateway entity conditions spell out the IR-vs-source ID split that
// generated OpenAPI structs leave undescribed.
type mcpEntityRef struct {
	Type  string `json:"type" jsonschema:"Canonical kind from graph/timeline/Gateway results: account, host, ip, domain, … — never an IR entity UUID"`
	Value string `json:"value" jsonschema:"Entity value such as dkrylova\\administrator — never an investigation entity_id. Value must contain a single backslash; doubled backslashes are tolerated"`
}

type mcpSearchEventsArgs struct {
	CommonFilter      *gatewaycontract.CommonEventFilter                 `json:"common_filter,omitempty" jsonschema:"Exact hosts and ips. Values within a field are OR; hosts and ips are AND."`
	FilterLanguage    *gatewaycontract.SearchEventsRequestFilterLanguage `json:"filter_language,omitempty" jsonschema:"Native language supported by the selected sources."`
	Sources           *[]string                                          `json:"sources,omitempty" jsonschema:"Project source codes."`
	TimeRange         gatewaycontract.TimeRange                          `json:"time_range" jsonschema:"Required occurrence-time interval"`
	Entities          *[]mcpEntityRef                                    `json:"entities,omitempty" jsonschema:"Use entity type and value, never IR entity_id."`
	Filter            *string                                            `json:"filter,omitempty" jsonschema:"Optional event-field predicate. Use entities for identity conditions."`
	Columns           *[]string                                          `json:"columns,omitempty" jsonschema:"Optional allowlisted SIEM fields to expose"`
	Sort              *[]gatewaycontract.EventSort                       `json:"sort,omitempty" jsonschema:"Optional SIEM sort rules"`
	GroupBy           *[]string                                          `json:"group_by,omitempty" jsonschema:"Optional SIEM group_by fields when drilling into an aggregation"`
	GroupValues       *[]*string                                         `json:"group_values,omitempty" jsonschema:"Group values aligned with group_by"`
	Limit             *int                                               `json:"limit,omitempty" jsonschema:"Max merged events per page (1-100). Defaults to 20 when omitted; use 100 when reading a whole result set"`
	Cursor            *string                                            `json:"cursor,omitempty" jsonschema:"Repeat with cursor=next_cursor and the same arguments until next_cursor is absent."`
	IncludeAttributes *bool                                              `json:"include_attributes,omitempty" jsonschema:"Set true to inspect event content such as command lines, paths or alert text. Defaults to false."`
	SourceIndices     *map[string]string                                 `json:"source_indices,omitempty" jsonschema:"Optional source code to allowlisted index from configured_indices. Omit a source to use its first configured index."`
}

func (a mcpSearchEventsArgs) toContract() gatewaycontract.SearchEventsRequest {
	limit := a.Limit
	if limit == nil {
		defaultLimit := 20
		limit = &defaultLimit
	}
	out := gatewaycontract.SearchEventsRequest{
		CommonFilter: a.CommonFilter, FilterLanguage: a.FilterLanguage, Sources: a.Sources, TimeRange: a.TimeRange, Filter: a.Filter, Columns: a.Columns,
		Sort: a.Sort, GroupBy: a.GroupBy, GroupValues: a.GroupValues, Limit: limit, Cursor: a.Cursor, SourceIndices: a.SourceIndices,
	}
	if a.Entities != nil {
		entities := make([]gatewaycontract.EntityRef, len(*a.Entities))
		for i, entity := range *a.Entities {
			entities[i] = gatewaycontract.EntityRef{
				Type:  entity.Type,
				Value: normalizeEntityValue(entity.Type, entity.Value),
			}
		}
		out.Entities = &entities
	}
	return out
}

type mcpLookupEntityArgs struct {
	Entity    mcpEntityRef              `json:"entity" jsonschema:"Entity to enrich using type+value from MCP results — not an IR UUID"`
	Sources   *[]string                 `json:"sources,omitempty" jsonschema:"Codes from gateway_list_sources; omit to fan out to every allowed lookup source"`
	TimeRange gatewaycontract.TimeRange `json:"time_range" jsonschema:"Required occurrence-time interval for source records"`
}

func (a mcpLookupEntityArgs) toContract() gatewaycontract.LookupEntityRequest {
	return gatewaycontract.LookupEntityRequest{
		Entity: gatewaycontract.EntityRef{
			Type:  a.Entity.Type,
			Value: normalizeEntityValue(a.Entity.Type, a.Entity.Value),
		},
		Sources:   a.Sources,
		TimeRange: a.TimeRange,
	}
}

type importEntitySelector struct {
	EntityID *openapi_types.UUID `json:"entity_id,omitempty" jsonschema:"IR entity UUID already known from the issue or investigation — preferred"`
	Type     *string             `json:"type,omitempty" jsonschema:"Canonical entity kind when entity_id is unknown — never an IR UUID"`
	Value    *string             `json:"value,omitempty" jsonschema:"Entity value such as dkrylova\\administrator when entity_id is unknown"`
}

type importEntityEventsArgs struct {
	CommonFilter        *gatewaycontract.CommonEventFilter                 `json:"common_filter,omitempty"`
	FilterLanguage      *gatewaycontract.SearchEventsRequestFilterLanguage `json:"filter_language,omitempty" jsonschema:"Native language from gateway_list_event_fields."`
	InvestigationID     openapi_types.UUID                                 `json:"investigation_id" jsonschema:"Investigation UUID"`
	HypothesisID        *openapi_types.UUID                                `json:"hypothesis_id,omitempty" jsonschema:"Optional active hypothesis UUID"`
	Entity              importEntitySelector                               `json:"entity" jsonschema:"Exactly one of entity_id or type+value"`
	TimeRange           *gatewaycontract.TimeRange                         `json:"time_range,omitempty" jsonschema:"Optional search window; defaults to investigation timeline ±24h or last 30 days"`
	Sources             *[]string                                          `json:"sources,omitempty" jsonschema:"Project source codes. Omit both sources and filter_language for automatic selection."`
	Filter              *string                                            `json:"filter,omitempty" jsonschema:"Optional predicate combined with the entity condition."`
	Sort                *[]gatewaycontract.EventSort                       `json:"sort,omitempty" jsonschema:"Defaults to time desc — the newest events; use time asc for the start of the window"`
	Limit               *int                                               `json:"limit,omitempty" jsonschema:"Max events to import (1-100, default 50)"`
	IncludeParticipants *bool                                              `json:"include_participants,omitempty" jsonschema:"When true, also import other entities mentioned on the events. Default false"`
	SourceIndices       *map[string]string                                 `json:"source_indices,omitempty" jsonschema:"Optional source code to allowlisted index. Omit to use the indices stored on the investigation."`
}

type importEntityEventsSummary struct {
	Entity           importEntityEventsEntitySummary `json:"entity"`
	EventsFound      int                             `json:"events_found"`
	EventsImported   int                             `json:"events_imported"`
	EventsTotal      *int64                          `json:"events_total,omitempty"`
	EventsTotalExact bool                            `json:"events_total_exact"`
	Truncated        bool                            `json:"truncated"`
	Filter           *string                         `json:"filter,omitempty"`
	Sort             *[]gatewaycontract.EventSort    `json:"sort,omitempty"`
	NextCursor       *string                         `json:"next_cursor,omitempty"`
	SourceStates     []gatewaycontract.SourceState   `json:"source_states,omitempty"`
	SourceErrors     []gatewaycontract.SourceError   `json:"source_errors,omitempty"`
}

type importEntityEventsEntitySummary struct {
	EntityID *string `json:"entity_id,omitempty"`
	Type     string  `json:"type"`
	Value    string  `json:"value"`
}

type importEntityEventsResult struct {
	investigations.ContextImportResult
	Summary importEntityEventsSummary `json:"summary"`
}

func (s *Server) importEntityEventsTool(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	args importEntityEventsArgs,
) (*mcp.CallToolResult, any, error) {
	investigationID, err := requireMCPInvestigation(args.InvestigationID)
	if err != nil {
		return mcpFailure(err)
	}
	if err := requireMCPHypothesis(args.HypothesisID); err != nil {
		return mcpFailure(err)
	}
	limit := 50
	if args.Limit != nil {
		limit = *args.Limit
	}
	if limit < 1 || limit > 100 {
		return mcpFailure(errors.New("invalid arguments: limit must be between 1 and 100"))
	}
	includeParticipants := args.IncludeParticipants != nil && *args.IncludeParticipants

	scope, err := s.scope(ctx)
	if err != nil {
		return mcpFailure(err)
	}
	bearer, ok := socctx.BearerFromContext(ctx)
	if !ok {
		return mcpFailure(httperr.ErrUnauthorized)
	}
	investigation, err := s.db.GetInvestigation(ctx, scope.ProjectID, investigationID.String())
	if err != nil {
		return mcpFailure(err)
	}
	if args.HypothesisID != nil {
		hypothesis, err := s.db.GetHypothesis(ctx, scope.ProjectID, investigationID.String(), args.HypothesisID.String())
		if err != nil {
			return mcpFailure(err)
		}
		if hypothesis.Status != "active" {
			return mcpFailure(hypothesisStoreError(&store.ConflictError{IDs: []string{args.HypothesisID.String()}}))
		}
	}

	resolvedEntity, err := s.resolveImportEntity(ctx, scope.ProjectID, investigationID.String(), args.Entity)
	if err != nil {
		return mcpFailure(err)
	}
	timeRange, err := s.resolveImportTimeRange(ctx, scope.ProjectID, investigationID.String(), args.TimeRange)
	if err != nil {
		return mcpFailure(err)
	}
	entities := &[]gatewaycontract.EntityRef{{
		Type:  resolvedEntity.Type,
		Value: resolvedEntity.Value,
	}}

	searchReq := gatewaycontract.SearchEventsRequest{
		CommonFilter: args.CommonFilter, FilterLanguage: args.FilterLanguage,
		Sources:       args.Sources,
		TimeRange:     timeRange,
		Entities:      entities,
		Filter:        args.Filter,
		Sort:          args.Sort,
		Limit:         &limit,
		SourceIndices: args.SourceIndices,
	}
	if searchReq.SourceIndices == nil {
		searchReq.SourceIndices = sourceIndicesCopy(investigation.SourceIndices)
	}
	if args.Sources == nil && args.FilterLanguage == nil {
		selectCompatible := true
		searchReq.SelectCompatibleSources = &selectCompatible
	}
	var (
		foundEvents      []gatewaycontract.Event
		pageEntities     []gatewaycontract.Entity
		sourceStates     []gatewaycontract.SourceState
		sourceErrors     []gatewaycontract.SourceError
		eventsTotal      *int64
		eventsTotalExact bool
		totalWarnings    []string
		firstPage        = true
		nextCursor       *string
		truncated        bool
	)
	for {
		remaining := limit - len(foundEvents)
		searchReq.Limit = &remaining
		raw, err := s.gateway.SearchEvents(ctx, scope.ProjectID, bearer, searchReq)
		if err != nil {
			var upstream *gatewayclient.HTTPError
			if errors.As(err, &upstream) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: upstream.Message}}, IsError: true}, nil, nil
			}
			return mcpFailure(httperr.New(http.StatusBadGateway, httperr.CodeSourceUnavailable, "Gateway is unavailable"))
		}
		var page gatewaycontract.SearchEventsResponse
		if err := json.Unmarshal(raw, &page); err != nil {
			return mcpFailure(err)
		}
		if firstPage {
			eventsTotal, eventsTotalExact, totalWarnings = searchEventsTotal(page)
			firstPage = false
		} else {
			_, pageExact, _ := searchEventsTotal(page)
			eventsTotalExact = eventsTotalExact && pageExact
		}
		sourceStates = append(sourceStates, page.SourceStates...)
		sourceErrors = append(sourceErrors, page.SourceErrors...)
		pageEntities = append(pageEntities, page.Entities...)
		for _, state := range page.SourceStates {
			truncated = truncated || state.Status != "complete"
		}
		for _, event := range page.Events {
			foundEvents = append(foundEvents, event)
			if len(foundEvents) >= limit {
				break
			}
		}
		if len(foundEvents) >= limit {
			truncated = truncated || page.NextCursor != nil && *page.NextCursor != ""
			nextCursor = page.NextCursor
			break
		}
		if len(page.Events) == 0 && len(page.SourceErrors) > 0 {
			// Return the retry position instead of spinning on a failed source.
			truncated = true
			nextCursor = page.NextCursor
			break
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			nextCursor = nil
			break
		}
		searchReq.Cursor = page.NextCursor
	}
	if len(foundEvents) > limit {
		foundEvents = foundEvents[:limit]
		truncated = true
	}

	summary := importEntityEventsSummary{
		Entity: importEntityEventsEntitySummary{
			Type:  resolvedEntity.Type,
			Value: resolvedEntity.Value,
		},
		EventsFound:      len(foundEvents),
		EventsTotal:      eventsTotal,
		EventsTotalExact: eventsTotalExact,
		Truncated:        truncated || eventsTotal != nil && *eventsTotal > int64(len(foundEvents)),
		Filter:           args.Filter,
		Sort:             args.Sort,
		NextCursor:       nextCursor,
		SourceStates:     sourceStates,
		SourceErrors:     sourceErrors,
	}
	if resolvedEntity.EntityID != "" {
		id := resolvedEntity.EntityID
		summary.Entity.EntityID = &id
	}

	if len(foundEvents) == 0 {
		empty := investigations.ContextImportResult{Warnings: totalWarnings}
		return nil, importEntityEventsResult{ContextImportResult: empty, Summary: summary}, nil
	}

	batch, err := buildEntityEventsBatch(resolvedEntity, foundEvents, includeParticipants, timeRange, args.Filter, args.Sort)
	if err != nil {
		return mcpImportFailure(summary, err)
	}
	var hypothesisID *string
	if args.HypothesisID != nil {
		value := args.HypothesisID.String()
		hypothesisID = &value
	}

	eventRefs := make(map[string]string, len(batch.Events))
	entityRefs := make(map[string]string, len(batch.Entities))
	eventSources := make(map[string]gatewayclient.EventSourceRef, len(batch.Events))
	entitySources := make(map[string]gatewayclient.EntitySourceRef, len(batch.Entities))
	for _, event := range batch.Events {
		ref := strings.TrimSpace(event.Ref)
		sourceKey := sourceRecordKey(event.SourceCode, event.SourceEventId)
		eventRefs[ref] = sourceKey
		eventSources[ref] = gatewayclient.EventSourceRef{SourceCode: event.SourceCode, SourceEventId: event.SourceEventId}
	}
	for _, entity := range batch.Entities {
		ref := strings.TrimSpace(entity.Ref)
		sourceEntityID := normalizeSourceEntityID(entity.SourceEntityId)
		sourceKey := sourceRecordKey(entity.SourceCode, sourceEntityID)
		entityRefs[ref] = sourceKey
		entitySources[ref] = gatewayclient.EntitySourceRef{SourceCode: entity.SourceCode, SourceEntityId: sourceEntityID}
	}

	// Persist search hits directly — re-resolving each UUID through Gateway
	// times out before a full page of SIEM events can be re-fetched.
	resolved := selectionFromSearchEvents(foundEvents, pageEntities)
	if resolvedEntity.Type != "" && resolvedEntity.Value != "" {
		markSearchEntityDirect(&resolved, resolvedEntity.Type, resolvedEntity.Value)
	}
	stats, err := s.commitAgentBatch(ctx, scope, investigationID.String(), hypothesisID, batch, eventRefs, entityRefs, eventSources, entitySources, resolved)
	if err != nil {
		return mcpImportFailure(summary, err)
	}
	result, err := importResult(stats)
	if err != nil {
		return mcpImportFailure(summary, err)
	}
	result.Warnings = append(totalWarnings, result.Warnings...)
	summary.EventsImported = result.Events
	return nil, importEntityEventsResult{ContextImportResult: result, Summary: summary}, nil
}

// The search response reports match totals independently of vendor field names.
func searchEventsTotal(page gatewaycontract.SearchEventsResponse) (*int64, bool, []string) {
	if page.Total == nil || *page.Total < 0 {
		return nil, false, []string{"events_total unavailable: source search did not report a match total"}
	}
	exact := len(page.SourceErrors) == 0 && len(page.SourceStates) > 0
	for _, state := range page.SourceStates {
		exact = exact && state.Status == "complete" && state.Total != nil
	}
	total := *page.Total
	return &total, exact, nil
}

func markSearchEntityDirect(resolved *resolvedGatewayContext, typeCode, value string) {
	snapshotID := entityKey(typeCode, normalizeEntityValue(typeCode, value))
	for i := range resolved.Selection.Entities {
		if resolved.Selection.Entities[i].SnapshotID == snapshotID {
			resolved.Selection.Entities[i].Direct = true
			return
		}
	}
}

func mcpImportFailure(summary importEntityEventsSummary, err error) (*mcp.CallToolResult, any, error) {
	message := "internal server error"
	var domain *httperr.Error
	if errors.As(err, &domain) {
		message = domain.Message
	} else if err != nil && strings.HasPrefix(err.Error(), "invalid arguments") {
		message = err.Error()
	} else if err != nil {
		message = err.Error()
	}
	summary.EventsImported = 0
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: message}},
		IsError: true,
	}, importEntityEventsResult{Summary: summary}, nil
}

type resolvedImportEntity struct {
	EntityID string
	Type     string
	Value    string
	Sources  []model.EntitySource
	Attached bool
}

func (s *Server) resolveImportEntity(ctx context.Context, projectID, investigationID string, selector importEntitySelector) (resolvedImportEntity, error) {
	hasID := selector.EntityID != nil && *selector.EntityID != uuid.Nil
	hasTypeValue := selector.Type != nil && strings.TrimSpace(*selector.Type) != "" &&
		selector.Value != nil && strings.TrimSpace(*selector.Value) != ""
	if hasID == hasTypeValue {
		return resolvedImportEntity{}, errors.New("invalid arguments: entity requires exactly one of entity_id or type+value")
	}
	if hasID {
		card, err := s.db.GetEntityCard(ctx, projectID, selector.EntityID.String())
		if err != nil {
			return resolvedImportEntity{}, storeError(err)
		}
		attached := false
		for _, occurrence := range card.Occurrences {
			if occurrence.InvestigationID == investigationID {
				attached = true
				break
			}
		}
		if !attached {
			return resolvedImportEntity{}, httperr.ErrNotFound
		}
		value := card.Entity.CanonicalKey
		if card.Entity.DisplayName != nil && strings.TrimSpace(*card.Entity.DisplayName) != "" {
			value = *card.Entity.DisplayName
		}
		return resolvedImportEntity{
			EntityID: card.Entity.ID,
			Type:     card.Entity.TypeCode,
			Value:    normalizeEntityValue(card.Entity.TypeCode, value),
			Sources:  card.Entity.Sources,
			Attached: true,
		}, nil
	}
	typeCode := strings.TrimSpace(*selector.Type)
	value := normalizeEntityValue(typeCode, *selector.Value)
	if looksLikeBareUUID(value) {
		return resolvedImportEntity{}, errors.New("invalid arguments: entity.value must not be an IR UUID; use entity.entity_id")
	}
	return resolvedImportEntity{Type: typeCode, Value: value}, nil
}

func (s *Server) resolveImportTimeRange(
	ctx context.Context,
	projectID, investigationID string,
	override *gatewaycontract.TimeRange,
) (gatewaycontract.TimeRange, error) {
	if override != nil {
		if override.From.IsZero() || !override.From.Before(override.To) {
			return gatewaycontract.TimeRange{}, errors.New("invalid arguments: time_range.from must be earlier than time_range.to")
		}
		return *override, nil
	}
	from, to, err := s.db.InvestigationTimelineBounds(ctx, projectID, investigationID)
	if err != nil {
		return gatewaycontract.TimeRange{}, storeError(err)
	}
	if from != nil && to != nil && !from.IsZero() && !to.IsZero() {
		return gatewaycontract.TimeRange{
			From: from.Add(-24 * time.Hour),
			To:   to.Add(24 * time.Hour),
		}, nil
	}
	now := time.Now().UTC()
	return gatewaycontract.TimeRange{From: now.Add(-30 * 24 * time.Hour), To: now}, nil
}

func buildEntityEventsBatch(
	entity resolvedImportEntity,
	events []gatewaycontract.Event,
	includeParticipants bool,
	timeRange gatewaycontract.TimeRange,
	filter *string,
	sortRules *[]gatewaycontract.EventSort,
) (investigations.AgentResultBatch, error) {
	batch := investigations.AgentResultBatch{
		Events:   make([]investigations.AgentEventSelection, 0, len(events)),
		Entities: nil,
		Nodes:    nil,
		Edges:    nil,
	}
	entityNodeRef := "n-entity"
	entitySelectionRef := "a0"
	confidence := float32(1)
	targetWhy := fmt.Sprintf("target entity of import_entity_events: %s %s", entity.Type, entity.Value)

	if entity.Attached && entity.EntityID != "" {
		entityUUID, err := uuid.Parse(entity.EntityID)
		if err != nil {
			return investigations.AgentResultBatch{}, err
		}
		id := openapi_types.UUID(entityUUID)
		batch.Nodes = append(batch.Nodes, investigations.AgentNode{Ref: entityNodeRef, Why: targetWhy, EntityId: &id})
	} else {
		sourceCode, sourceEntityID := pickEntitySource(entity, events)
		if sourceCode == "" || sourceEntityID == "" {
			return investigations.AgentResultBatch{}, errors.New("invalid arguments: could not determine source_entity_id for the target entity")
		}
		batch.Entities = append(batch.Entities, investigations.AgentEntitySelection{
			Ref: entitySelectionRef, SourceCode: sourceCode, SourceEntityId: normalizeSourceEntityID(sourceEntityID),
		})
		ref := entitySelectionRef
		batch.Nodes = append(batch.Nodes, investigations.AgentNode{Ref: entityNodeRef, Why: targetWhy, EntityRef: &ref})
	}

	seenEvents := map[string]struct{}{}
	participantRefs := map[string]string{} // type\x00value -> entity selection ref
	for i, event := range events {
		key := event.SourceCode + "\x00" + event.SourceEventId
		if _, ok := seenEvents[key]; ok {
			continue
		}
		seenEvents[key] = struct{}{}
		eventRef := fmt.Sprintf("e%d", i)
		nodeRef := fmt.Sprintf("n-event-%d", i)
		batch.Events = append(batch.Events, investigations.AgentEventSelection{
			Ref: eventRef, SourceCode: event.SourceCode, SourceEventId: event.SourceEventId,
		})
		batch.Nodes = append(batch.Nodes, investigations.AgentNode{
			Ref: nodeRef, Why: importEventNodeWhy(entity, event, timeRange, filter, sortRules), EventRef: &eventRef,
		})

		matched := false
		for _, mention := range event.Entities {
			mentionValue := normalizeEntityValue(mention.Type, mention.Value)
			isTarget := strings.EqualFold(mention.Type, entity.Type) &&
				strings.EqualFold(mentionValue, entity.Value)
			if isTarget {
				matched = true
				roles := mention.Roles
				if len(roles) == 0 {
					roles = []gatewaycontract.EntityMentionRoles{gatewaycontract.EntityMentionRolesMentions}
				}
				for _, role := range roles {
					batch.Edges = append(batch.Edges, investigations.AgentEdge{
						SourceRef: nodeRef, TargetRef: entityNodeRef, RelationCode: string(role),
						Why: fmt.Sprintf("role %s of %s observed in %s event %s at %s",
							role, entity.Value, event.SourceCode, event.SourceEventId, event.OccurredAt.UTC().Format(time.RFC3339)),
						Confidence:        &confidence,
						EvidenceEventRefs: []string{nodeRef},
					})
				}
				continue
			}
			if !includeParticipants {
				continue
			}
			partKey := strings.ToLower(mention.Type) + "\x00" + mentionValue
			partRef, ok := participantRefs[partKey]
			if !ok {
				partRef = fmt.Sprintf("a%d", len(participantRefs)+1)
				participantRefs[partKey] = partRef
				sourceEntityID := mention.Type + ":" + mentionValue
				batch.Entities = append(batch.Entities, investigations.AgentEntitySelection{
					Ref: partRef, SourceCode: event.SourceCode, SourceEntityId: normalizeSourceEntityID(sourceEntityID),
				})
				partNode := "n-" + partRef
				batch.Nodes = append(batch.Nodes, investigations.AgentNode{
					Ref: partNode,
					Why: fmt.Sprintf("participant entity %s %s observed in %s event %s imported by import_entity_events",
						mention.Type, mentionValue, event.SourceCode, event.SourceEventId),
					EntityRef: &partRef,
				})
				participantRefs[partKey+"\x00node"] = partNode
			}
			partNode := participantRefs[partKey+"\x00node"]
			roles := mention.Roles
			if len(roles) == 0 {
				roles = []gatewaycontract.EntityMentionRoles{gatewaycontract.EntityMentionRolesMentions}
			}
			for _, role := range roles {
				batch.Edges = append(batch.Edges, investigations.AgentEdge{
					SourceRef: nodeRef, TargetRef: partNode, RelationCode: string(role),
					Why: fmt.Sprintf("role %s of %s observed in %s event %s at %s",
						role, mentionValue, event.SourceCode, event.SourceEventId, event.OccurredAt.UTC().Format(time.RFC3339)),
					Confidence:        &confidence,
					EvidenceEventRefs: []string{nodeRef},
				})
			}
		}
		if !matched {
			// Still connect the target entity with a generic mentions edge so the
			// search hit is not left as an isolated event node.
			batch.Edges = append(batch.Edges, investigations.AgentEdge{
				SourceRef: nodeRef, TargetRef: entityNodeRef, RelationCode: string(gatewaycontract.EntityMentionRolesMentions),
				Why: fmt.Sprintf("entity %s matched search for event %s from %s at %s",
					entity.Value, event.SourceEventId, event.SourceCode, event.OccurredAt.UTC().Format(time.RFC3339)),
				Confidence:        &confidence,
				EvidenceEventRefs: []string{nodeRef},
			})
		}
	}
	return batch, nil
}

func importEventNodeWhy(
	entity resolvedImportEntity,
	event gatewaycontract.Event,
	timeRange gatewaycontract.TimeRange,
	filter *string,
	sortRules *[]gatewaycontract.EventSort,
) string {
	roles := make([]string, 0)
	for _, mention := range event.Entities {
		if !strings.EqualFold(mention.Type, entity.Type) ||
			!strings.EqualFold(normalizeEntityValue(mention.Type, mention.Value), entity.Value) {
			continue
		}
		if len(mention.Roles) == 0 {
			roles = append(roles, string(gatewaycontract.EntityMentionRolesMentions))
			continue
		}
		for _, role := range mention.Roles {
			roles = append(roles, string(role))
		}
	}
	if len(roles) == 0 {
		roles = append(roles, string(gatewaycontract.EntityMentionRolesMentions))
	}
	return fmt.Sprintf(
		"matched import_entity_events for %s %s in %s, window %s..%s, filter %s, sort %s, role %s",
		entity.Type, entity.Value, event.SourceCode,
		timeRange.From.UTC().Format(time.RFC3339), timeRange.To.UTC().Format(time.RFC3339),
		formatImportFilter(filter), formatImportSort(sortRules), strings.Join(roles, ","),
	)
}

func formatImportFilter(filter *string) string {
	if filter == nil || strings.TrimSpace(*filter) == "" {
		return "none"
	}
	return fmt.Sprintf("%q", strings.TrimSpace(*filter))
}

func formatImportSort(rules *[]gatewaycontract.EventSort) string {
	if rules == nil || len(*rules) == 0 {
		return "time desc (default)"
	}
	values := make([]string, 0, len(*rules))
	for _, rule := range *rules {
		values = append(values, strings.TrimSpace(rule.Field)+" "+string(rule.Direction))
	}
	return strings.Join(values, ",")
}

func pickEntitySource(entity resolvedImportEntity, events []gatewaycontract.Event) (sourceCode, sourceEntityID string) {
	for _, source := range entity.Sources {
		if strings.TrimSpace(source.SourceCode) != "" && strings.TrimSpace(source.SourceEntityID) != "" {
			return source.SourceCode, source.SourceEntityID
		}
	}
	for _, event := range events {
		for _, mention := range event.Entities {
			if strings.EqualFold(mention.Type, entity.Type) &&
				strings.EqualFold(normalizeEntityValue(mention.Type, mention.Value), entity.Value) {
				return event.SourceCode, mention.Type + ":" + normalizeEntityValue(mention.Type, mention.Value)
			}
		}
	}
	if entity.Type != "" && entity.Value != "" && len(events) > 0 {
		return events[0].SourceCode, entity.Type + ":" + entity.Value
	}
	return "", ""
}

type mcpEvidenceExportArgs struct {
	ExportID string `json:"export_id" jsonschema:"Gateway export UUID, never a vendor task ID"`
}
type mcpEvidenceReadArgs struct {
	ExportID string `json:"export_id" jsonschema:"Gateway export UUID"`
	Offset   int64  `json:"offset,omitempty" jsonschema:"Byte offset, defaults to zero"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Chunk bytes, defaults to 16384, maximum 65536"`
}

func addGatewayTools(server *mcp.Server, s *Server) {
	mcp.AddTool(server, mcpTool[struct{}]("gateway_list_event_fields", "List common fields and each project source's native fields, operators and filter languages."), gatewayHandler(s, func(ctx context.Context, _ struct{}, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		return s.gateway.ListEventFields(ctx, scope.ProjectID, bearer)
	}))
	mcp.AddTool(server, mcpTool[gatewaycontract.EvidenceReference](
		"gateway_create_evidence_export", "Explicitly request full payload or file evidence from a source object ref. For this pilot, do not download malware or suspicious attachments; use supplied dumps or synthetic content for checks. NAD session PCAP export is unsupported; a supplied PCAP is analyzed separately. Poll status until ready or partial. Exports expire after one hour and after a Gateway restart.",
	), gatewayHandler(s, func(ctx context.Context, args gatewaycontract.EvidenceReference, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		return s.gateway.CreateEvidenceExport(ctx, scope.ProjectID, bearer, args)
	}))
	mcp.AddTool(server, mcpTool[mcpEvidenceExportArgs](
		"gateway_get_evidence_export", "Get evidence preparation status, metadata and any partial-export error.",
	), gatewayHandler(s, func(ctx context.Context, args mcpEvidenceExportArgs, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		return s.gateway.GetEvidenceExport(ctx, scope.ProjectID, bearer, args.ExportID)
	}))
	mcp.AddTool(server, mcpTool[mcpEvidenceReadArgs](
		"gateway_read_evidence_content", "Read full evidence in Base64 chunks. Default 16 KiB, maximum 64 KiB. Follow next_offset until eof=true; concatenate decoded bytes. Partial exports remain partial even at EOF.",
	), gatewayHandler(s, func(ctx context.Context, args mcpEvidenceReadArgs, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		return s.gateway.ReadEvidenceContent(ctx, scope.ProjectID, bearer, args.ExportID, args.Offset, args.Limit)
	}))

	mcp.AddTool(server, mcpTool[struct{}](
		"gateway_list_sources", "List project-allowed Gateway sources, their capabilities, and configured_indices. Use capabilities to pick SIEM vs NAD before searching. Use configured_indices as the allowlist for source_indices.",
	), gatewayHandler(s, func(ctx context.Context, _ struct{}, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		return s.gateway.ListSources(ctx, scope.ProjectID, bearer)
	}))
	mcp.AddTool(server, withEventQueryGrammar(mcpTool[mcpSearchEventsArgs](
		"gateway_search_events",
		"Search project events. For native predicates, use gateway_list_event_fields to choose sources that support the required fields and operators. "+
			"Pass source_indices to select an allowlisted index from configured_indices; omit a source to use its first configured index. "+
			"Search separately per filter_language. Check source_states and source_errors for gaps. Verify a known source_event_id with gateway_resolve_context.",
	)), gatewayHandler(s, func(ctx context.Context, args mcpSearchEventsArgs, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		raw, err := s.gateway.SearchEvents(ctx, scope.ProjectID, bearer, args.toContract())
		if err != nil {
			return nil, err
		}
		if args.IncludeAttributes != nil && *args.IncludeAttributes {
			return raw, nil
		}
		return slimSearchEventsResponse(raw)
	}))
	mcp.AddTool(server, mcpTool[gatewaycontract.AggregateEventsRequest](
		"gateway_aggregate_events", "Group and count events using source-supported fields. Pass source_indices to select an allowlisted index from configured_indices.",
	), gatewayHandler(s, func(ctx context.Context, args gatewaycontract.AggregateEventsRequest, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		return s.gateway.AggregateEvents(ctx, scope.ProjectID, bearer, args)
	}))
	mcp.AddTool(server, mcpTool[mcpLookupEntityArgs](
		"gateway_lookup_entity",
		"Enrich one entity through project-allowed sources. "+
			"Pass entity.type + entity.value from graph/timeline/Gateway results (e.g. type=account, value=dkrylova\\administrator). "+
			"Never pass an investigation entity_id UUID as value. Prefer SIEM sources for accounts; NAD is for network identities.",
	), gatewayHandler(s, func(ctx context.Context, args mcpLookupEntityArgs, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		return s.gateway.LookupEntity(ctx, scope.ProjectID, bearer, args.toContract())
	}))
	mcp.AddTool(server, mcpTool[gatewaycontract.ResolveContextRequest](
		"gateway_resolve_context",
		"Resolve selected finding, session, event, or entity references into normalized context. Read-only: persist only explicitly selected events and entities through add_investigation_agent_results or import_entity_events. Use source_code/source_*_id refs — not IR UUIDs. Prefer this to verify one known source_event_id.",
	), gatewayHandler(s, func(ctx context.Context, args gatewaycontract.ResolveContextRequest, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		value, err := s.gateway.ResolveContext(ctx, scope.ProjectID, bearer, args)
		if err != nil {
			return nil, err
		}
		return json.Marshal(value)
	}))
	mcp.AddTool(server, mcpTool[gatewaycontract.SearchFindingsRequest](
		"gateway_search_findings", "Search source-native incidents, correlations, and attacks. NAD filter is a restricted predicate, not raw BQL. SIEM created_at_range filters incident creation; time_range filters detection.",
	), gatewayHandler(s, func(ctx context.Context, args gatewaycontract.SearchFindingsRequest, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		return s.gateway.SearchFindings(ctx, scope.ProjectID, bearer, args)
	}))
	mcp.AddTool(server, mcpTool[gatewaycontract.SourceObjectRef](
		"gateway_get_finding", "Resolve one source-native finding and its current context.",
	), gatewayHandler(s, func(ctx context.Context, args gatewaycontract.SourceObjectRef, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		if strings.TrimSpace(args.SourceCode) == "" || strings.TrimSpace(args.ExternalId) == "" ||
			!gatewaycontract.FindingKind(args.RecordType).Valid() || args.TimeRange.From.IsZero() || !args.TimeRange.From.Before(args.TimeRange.To) {
			return nil, errors.New("invalid arguments: source_code, finding record_type, external_id, and an increasing time_range are required")
		}
		return s.gateway.GetFinding(ctx, scope.ProjectID, bearer, args)
	}))
	mcp.AddTool(server, mcpTool[gatewaycontract.SearchSessionsRequest](
		"gateway_search_sessions", "Search source-native network sessions. Optional NAD filter supports allowed fields, ==, ~, AND/OR or &&/||, and parentheses before the result limit.",
	), gatewayHandler(s, func(ctx context.Context, args gatewaycontract.SearchSessionsRequest, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		return s.gateway.SearchSessions(ctx, scope.ProjectID, bearer, args)
	}))
	mcp.AddTool(server, mcpTool[gatewaycontract.SourceObjectRef](
		"gateway_get_session", "Resolve one source-native network session.",
	), gatewayHandler(s, func(ctx context.Context, args gatewaycontract.SourceObjectRef, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		if strings.TrimSpace(args.SourceCode) == "" || strings.TrimSpace(args.ExternalId) == "" || args.RecordType != gatewaycontract.SourceObjectRefRecordTypeNadSession ||
			args.SourceInstance == nil || strings.TrimSpace(*args.SourceInstance) == "" || args.TimeRange.From.IsZero() || !args.TimeRange.From.Before(args.TimeRange.To) {
			return nil, errors.New("invalid arguments: source_code, nad_session record_type, external_id, source_instance, and an increasing time_range are required")
		}
		return s.gateway.GetSession(ctx, scope.ProjectID, bearer, args)
	}))
	mcp.AddTool(server, mcpTool[gatewaycontract.SearchEndpointsRequest](
		"gateway_search_endpoints", "Search endpoint inventory through project-allowed sources.",
	), gatewayHandler(s, func(ctx context.Context, args gatewaycontract.SearchEndpointsRequest, scope socctx.Scope, bearer string) (json.RawMessage, error) {
		return s.gateway.SearchEndpoints(ctx, scope.ProjectID, bearer, args)
	}))
}

func slimSearchEventsResponse(raw json.RawMessage) (json.RawMessage, error) {
	var page gatewaycontract.SearchEventsResponse
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, err
	}
	for i := range page.Events {
		page.Events[i].Attributes = nil
	}
	return json.Marshal(page)
}

func gatewayHandler[T any](s *Server, call func(context.Context, T, socctx.Scope, string) (json.RawMessage, error)) func(context.Context, *mcp.CallToolRequest, T) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, args T) (*mcp.CallToolResult, any, error) {
		scope, err := s.scope(ctx)
		if err != nil {
			return mcpFailure(err)
		}
		bearer, ok := socctx.BearerFromContext(ctx)
		if !ok {
			return mcpFailure(httperr.ErrUnauthorized)
		}
		raw, err := call(ctx, args, scope, bearer)
		if err != nil {
			if strings.HasPrefix(err.Error(), "invalid arguments") {
				return mcpFailure(err)
			}
			var upstream *gatewayclient.HTTPError
			if errors.As(err, &upstream) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: upstream.Message}}, IsError: true}, nil, nil
			}
			return mcpFailure(httperr.New(http.StatusBadGateway, httperr.CodeSourceUnavailable, "Gateway is unavailable"))
		}
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			return mcpFailure(err)
		}
		return nil, value, nil
	}
}
