package httptransport

import (
	"net/http"

	"github.com/sb0rka/ir/apps/gateway/api"
	"github.com/sb0rka/ir/apps/gateway/internal/domain"
)

func (server *Server) ListSourceIndices(w http.ResponseWriter, r *http.Request, source string, _ api.ListSourceIndicesParams) {
	if _, agent := r.Context().Value(agentAccessContextKey{}).(agentRequestAccess); agent {
		server.writeServiceError(w, &domain.RequestError{
			Code:    "source_forbidden",
			Message: "index list is available to user sessions only",
		})
		return
	}
	if !server.sourceAllowed(r.Context(), source) {
		server.writeServiceError(w, sourceForbidden(source))
		return
	}
	list, err := server.service.ListSourceIndices(r.Context(), projectAccess(r), source)
	if err != nil {
		server.writeServiceError(w, err)
		return
	}
	items := make([]api.SourceIndex, 0, len(list.Items))
	for _, item := range list.Items {
		kind := api.SourceIndexKind(item.Kind)
		if !kind.Valid() {
			continue
		}
		items = append(items, api.SourceIndex{Name: item.Name, Kind: kind})
	}
	respondJSON(w, http.StatusOK, api.SourceIndexList{Items: items, Selected: list.Selected})
}
