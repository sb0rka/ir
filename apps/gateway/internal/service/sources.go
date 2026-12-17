package service

import (
	"context"
	"time"

	"github.com/sb0rka/ir/apps/gateway/internal/capability"
	"github.com/sb0rka/ir/apps/gateway/internal/domain"
)

const sourceStatusTTL = 15 * time.Second

// Source availability follows current project credentials and registered
// server-owned backends. It never calls a vendor or caches plaintext.
func (service *Service) SourceAvailable(ctx context.Context, access ProjectAccess, source string) bool {
	provider, registered := service.registry.Provider(source)
	if !registered || access.ProjectID == "" || access.Bearer == "" {
		return false
	}
	_, err := service.loadCredentials(ctx, access, provider)
	return err == nil
}

func (service *Service) AvailableSources(ctx context.Context, access ProjectAccess) []string {
	available := []string{}
	for _, source := range service.registry.Sources() {
		if service.SourceAvailable(ctx, access, source.Code) {
			available = append(available, source.Code)
		}
	}
	return available
}

func (service *Service) Supports(sourceCode string, capabilityName domain.Capability) bool {
	provider, ok := service.registry.Provider(sourceCode)
	if !ok {
		return false
	}
	for _, item := range provider.Source.Capabilities {
		if item == capabilityName {
			return true
		}
	}
	return false
}

func (service *Service) ListSources(ctx context.Context, access ProjectAccess, allowedSources []string, refresh bool) []domain.Source {
	allowed := make(map[string]bool, len(allowedSources))
	for _, source := range allowedSources {
		allowed[source] = true
	}
	registered := service.registry.Sources()
	items := make([]domain.Source, 0, len(registered))
	for _, source := range registered {
		if allowed[source.Code] {
			items = append(items, source)
		}
	}

	requestCtx, cancel := context.WithTimeout(ctx, service.requestTimeout)
	defer cancel()
	type probeResult struct {
		index   int
		status  string
		indices []string
	}
	results := make(chan probeResult, len(items))
	for index := range items {
		index := index
		go func() {
			key := credentialKey{projectID: access.ProjectID, sourceCode: items[index].Code}
			provider, ok := service.registry.Provider(items[index].Code)
			var names []string
			if ok {
				if credentials, credErr := service.loadCredentials(requestCtx, access, provider); credErr == nil {
					names = configuredIndexNames(credentials.access.Indices)
				}
			}
			if !refresh {
				if status, ok := service.cachedSourceStatus(key); ok {
					results <- probeResult{index: index, status: status, indices: names}
					return
				}
			}
			if !ok || provider.Prober == nil {
				results <- probeResult{index: index, status: "offline", indices: names}
				return
			}
			status := "offline"
			err := service.callProvider(requestCtx, access, provider, func(attemptCtx context.Context, providerAccess capability.Access) error {
				var innerErr error
				status, innerErr = provider.Prober.Probe(attemptCtx, providerAccess)
				return innerErr
			})
			if err != nil || (status != "online" && status != "degraded") {
				status = "offline"
			} else if requestCtx.Err() == nil {
				service.cacheSourceStatus(key, status)
			}
			results <- probeResult{index: index, status: status, indices: names}
		}()
	}
	for range items {
		result := <-results
		items[result.index].Status = result.status
		items[result.index].ConfiguredIndices = result.indices
	}
	return items
}

func configuredIndexNames(scopes []capability.IndexScope) []string {
	if len(scopes) == 0 {
		return nil
	}
	names := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		names = append(names, scope.Pattern)
	}
	return names
}

func (service *Service) cachedSourceStatus(key credentialKey) (string, bool) {
	service.statusMu.Lock()
	defer service.statusMu.Unlock()
	item, ok := service.statuses[key]
	if !ok || time.Now().After(item.expiresAt) {
		delete(service.statuses, key)
		return "", false
	}
	return item.status, true
}

func (service *Service) cacheSourceStatus(key credentialKey, status string) {
	service.statusMu.Lock()
	defer service.statusMu.Unlock()
	now := time.Now()
	if len(service.statuses) >= credentialCacheLimit {
		for cachedKey, item := range service.statuses {
			if now.After(item.expiresAt) {
				delete(service.statuses, cachedKey)
			}
		}
	}
	if len(service.statuses) >= credentialCacheLimit {
		for cachedKey := range service.statuses {
			delete(service.statuses, cachedKey)
			break
		}
	}
	service.statuses[key] = sourceStatusSnapshot{status: status, expiresAt: now.Add(sourceStatusTTL)}
}

func (service *Service) invalidateSourceStatus(key credentialKey) {
	service.statusMu.Lock()
	defer service.statusMu.Unlock()
	delete(service.statuses, key)
}
