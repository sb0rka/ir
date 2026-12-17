package sources

import (
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/sb0rka/ir/apps/gateway/internal/adapters/proxy/wazuh"
	"github.com/sb0rka/ir/apps/gateway/internal/capability"
	gatewayproxy "github.com/sb0rka/ir/apps/gateway/internal/proxy"
	"github.com/sb0rka/ir/apps/gateway/internal/registry"
	coreconfig "github.com/sb0rka/sb0rka/packages/core/config"
)

func wazuhDefinition() Definition {
	return Definition{Code: wazuh.SourceCode, CredentialSelector: wazuh.CredentialSelector, Load: loadWazuh, DecodeAccess: wazuhAccess}
}

func loadWazuh(defaultTimeout time.Duration) (ConfiguredSource, bool, error) {
	baseURL := coreconfig.GetStringEnv("SOURCE_WAZUH_BASE_URL", "")
	if baseURL == "" {
		return ConfiguredSource{}, false, nil
	}
	if err := validateSourceURL(wazuh.SourceCode, "base URL", baseURL); err != nil {
		return ConfiguredSource{}, false, err
	}
	timeout, err := coreconfig.GetDurationEnvStrict("SOURCE_WAZUH_TIMEOUT_SEC", defaultTimeout, time.Second)
	if err != nil {
		return ConfiguredSource{}, false, err
	}
	if timeout <= 0 {
		return ConfiguredSource{}, false, errors.New("Wazuh timeout must be positive")
	}
	skip, err := coreconfig.GetBoolEnvStrict("SOURCE_WAZUH_SKIP_TLS_VERIFY", false)
	if err != nil {
		return ConfiguredSource{}, false, err
	}
	settings := wazuh.ClientConfig{HTTP: gatewayproxy.HTTPClientConfig{BaseURL: baseURL, Timeout: timeout, TLSCAFile: coreconfig.GetStringEnv("SOURCE_WAZUH_TLS_CA_FILE", ""), SkipTLSVerify: skip}}
	return ConfiguredSource{Code: wazuh.SourceCode, Fingerprint: settingsFingerprint(settings.HTTP), Build: func(options BuildOptions) (registry.Provider, error) {
		cfg := settings
		cfg.HTTP.SkipTLSVerify = cfg.HTTP.SkipTLSVerify || options.SkipTLSVerify
		return wazuh.NewProvider(cfg)
	}}, true, nil
}

func wazuhAccess(config SourceConfig) (capability.Access, error) {
	fields := config.Fields
	username, userOK := fields["username"]
	password, passOK := fields["password"]
	if !userOK || !passOK || username == "" || password == "" || strings.Contains(username, ":") || strings.IndexFunc(username, unicode.IsControl) >= 0 || strings.IndexFunc(password, unicode.IsControl) >= 0 {
		return capability.Access{}, errors.New("Wazuh credentials are incomplete or invalid")
	}
	scopes, err := wazuhScopes(config)
	if err != nil {
		return capability.Access{}, err
	}
	return capability.Access{
		Basic:   &capability.BasicCredentials{Username: username, Password: password},
		Indices: scopes,
	}, nil
}

func wazuhScopes(config SourceConfig) ([]capability.IndexScope, error) {
	if _, exists := config.Fields["index"]; exists {
		return nil, errors.New("Wazuh index must be an indexes array")
	}
	if _, exists := config.Fields["document_id_field"]; exists {
		return nil, errors.New("Wazuh index must be an indexes array")
	}
	if len(config.Indexes) > 0 {
		scopes := make([]capability.IndexScope, 0, len(config.Indexes))
		seen := map[string]struct{}{}
		for _, entry := range config.Indexes {
			pattern := strings.TrimSpace(entry.Name)
			documentID := strings.TrimSpace(entry.DocumentIDField)
			if documentID == "" {
				documentID = wazuh.DefaultDocumentIDField
			}
			if err := wazuh.ValidateIndexSettings(pattern, documentID); err != nil {
				return nil, err
			}
			if _, exists := seen[pattern]; exists {
				return nil, errors.New("Wazuh indexes must be unique")
			}
			seen[pattern] = struct{}{}
			scopes = append(scopes, capability.IndexScope{Pattern: pattern, DocumentIDField: documentID})
		}
		return scopes, nil
	}
	return []capability.IndexScope{{Pattern: wazuh.DefaultIndexPattern, DocumentIDField: wazuh.DefaultDocumentIDField}}, nil
}
