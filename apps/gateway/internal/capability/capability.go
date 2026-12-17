package capability

import (
	"context"
	"time"

	"github.com/sb0rka/ir/apps/gateway/internal/domain"
	"github.com/sb0rka/ir/apps/gateway/internal/fieldmap"
)

// Access is constructed by the service from project-scoped Secrets. Public
// request bodies never provide credentials, vendor URLs, or source instances.
// Indices is the project allowlist. The first entry is the default. A request
// may name one of those entries exactly; it cannot introduce a new index.
type IndexScope struct {
	Pattern         string
	DocumentIDField string
}

type Access struct {
	Cookie  string
	Basic   *BasicCredentials
	Indices []IndexScope
}

type BasicCredentials struct {
	Username string
	Password string
}

type SearchFindingsRequest struct {
	Filter         string
	CreatedAtRange *domain.TimeRange
	TimeRange      domain.TimeRange
	Kinds          []string
	Limit          int
	Cursor         string
}

type FindingPage struct {
	Findings   []domain.Finding
	Status     string
	NextCursor string
	// Total is the vendor match count when known; nil when the source did not report one.
	Total *int64
}

type FindingSource interface {
	SearchFindings(context.Context, Access, SearchFindingsRequest) (FindingPage, error)
	ResolveFinding(context.Context, Access, domain.SourceObjectRef, bool) (ContextPage, error)
}

type SearchSessionsRequest struct {
	Filter    string
	TimeRange domain.TimeRange
	Limit     int
	Cursor    string
}

type SessionPage struct {
	Sessions   []domain.Session
	Status     string
	NextCursor string
	// Total is the vendor match count when known; nil when the source did not report one.
	Total *int64
}

type SessionSource interface {
	SearchSessions(context.Context, Access, SearchSessionsRequest) (SessionPage, error)
	ResolveSession(context.Context, Access, domain.SourceObjectRef) (ContextPage, error)
}

type SearchEventsRequest struct {
	CommonFilter   fieldmap.CommonFilter
	FilterLanguage string
	TimeFrom       time.Time
	TimeTo         time.Time
	Entities       []domain.EntityRef
	Filter         string
	Columns        []string
	Sort           []EventSort
	GroupBy        []string
	GroupValues    []*string
	Limit          int
	Cursor         string
	// Index is one allowlisted pattern. Empty selects Indices[0].
	Index string
}

type EventSort struct {
	Field     string
	Direction string
}

type EventPage struct {
	// ReplayCursor fixes the start of this page, including a newly opened PIT.
	ReplayCursor string
	Events       []domain.Event
	Entities     []domain.Entity
	Relations    []domain.Relation
	Status       string
	NextCursor   string
	// Total is the vendor match count when known; nil when the source did not report one.
	Total *int64
}

type ResolveContextRequest struct {
	EventIDs  []string
	EntityIDs []string
}

// EventCursorCloser releases a vendor snapshot after its stream is consumed.
type EventCursorCloser interface {
	CloseEventCursor(context.Context, Access, string) error
}

type EventSource interface {
	SearchEvents(context.Context, Access, SearchEventsRequest) (EventPage, error)
	ResolveContext(context.Context, Access, ResolveContextRequest) (ContextPage, error)
}

type AggregateEventsRequest struct {
	CommonFilter   fieldmap.CommonFilter
	FilterLanguage string
	TimeFrom       time.Time
	TimeTo         time.Time
	Entities       []domain.EntityRef
	Filter         string
	GroupBy        []string
	Sort           []EventSort
	Limit          int
	// Index is one allowlisted pattern. Empty selects Indices[0].
	Index string
}

type EventGroupPage struct {
	Groups []domain.EventGroup
	Status string
}

type EventAggregator interface {
	AggregateEvents(context.Context, Access, AggregateEventsRequest) (EventGroupPage, error)
}

type ContextPage struct {
	Findings    []domain.Finding
	Sessions    []domain.Session
	Events      []domain.Event
	Entities    []domain.Entity
	Relations   []domain.Relation
	Resolutions []domain.ObjectResolution
}

type LookupEntityRequest struct {
	Entity    domain.EntityRef
	TimeRange domain.TimeRange
}

type LookupEntityResult struct {
	Entities  []domain.Entity
	Relations []domain.Relation
	Verdicts  []domain.Verdict
}

type EntityLookup interface {
	LookupEntity(context.Context, Access, LookupEntityRequest) (LookupEntityResult, error)
}

type AnalyzeArtifactRequest struct {
	Name   string
	MIME   string
	Hashes domain.Hashes
}

type ArtifactAnalyzer interface {
	AnalyzeArtifact(context.Context, Access, AnalyzeArtifactRequest) (domain.Analysis, error)
	GetAnalysis(context.Context, Access, string) (domain.Analysis, error)
}

type SearchEndpointsRequest struct {
	Limit  int
	Cursor string
}

type EndpointPage struct {
	Items      []domain.Endpoint
	NextCursor string
}

type EndpointSource interface {
	SearchEndpoints(context.Context, Access, SearchEndpointsRequest) (EndpointPage, error)
}

type ResponseCatalog interface {
	ListResponseActions(context.Context, Access, string) ([]domain.ResponseAction, error)
}

type AccountUserinfoSource interface {
	GetAccountUserinfo(context.Context, Access) (domain.AccountUserinfo, error)
}

// SourceProber checks every backend represented by one logical provider. A
// successful probe may still be degraded when only some configured stores or
// SIEM backends respond.
type SourceProber interface {
	Probe(context.Context, Access) (string, error)
}

// IndexCatalog lists indexes the project credentials can read. It does not search them.
type IndexCatalog interface {
	ListIndices(context.Context, Access) ([]domain.SourceIndex, error)
}
