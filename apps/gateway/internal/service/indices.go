package service

import (
	"context"

	"github.com/sb0rka/ir/apps/gateway/internal/capability"
	"github.com/sb0rka/ir/apps/gateway/internal/domain"
)

// SourceIndexList is the catalog a project may choose from. Selected is the
// pattern stored in the project configuration, including a pattern the source
// could not expand into concrete names.
type SourceIndexList struct {
	Items    []domain.SourceIndex
	Selected string
}

func (service *Service) ListSourceIndices(ctx context.Context, access ProjectAccess, source string) (SourceIndexList, error) {
	providers, err := service.registry.Select([]string{source}, domain.CapabilityIndexSelection)
	if err != nil {
		return SourceIndexList{}, err
	}
	provider := providers[0]
	requestCtx, cancel := context.WithTimeout(ctx, service.requestTimeout)
	defer cancel()
	var result SourceIndexList
	err = service.callProvider(requestCtx, access, provider, func(attemptCtx context.Context, providerAccess capability.Access) error {
		if len(providerAccess.Indices) > 0 {
			result.Selected = providerAccess.Indices[0].Pattern
		}
		var innerErr error
		result.Items, innerErr = provider.Indices.ListIndices(attemptCtx, providerAccess)
		return innerErr
	})
	if err != nil {
		return SourceIndexList{}, err
	}
	if result.Items == nil {
		result.Items = []domain.SourceIndex{}
	}
	return result, nil
}
