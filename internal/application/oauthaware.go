package application

import (
	"context"
	"fmt"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// OAuthAwareResolver chains static vault API keys with interactive OAuth
// sessions: providers bound to an oauth_profile draw bearer material from the
// manager's vault namespace, everyone else falls back unchanged.
type OAuthAwareResolver struct {
	fallback ports.ProviderCredentialResolver
	oauth    *OAuthManager
	mapping  map[string]string // provider name -> oauth profile
}

func NewOAuthAwareResolver(fallback ports.ProviderCredentialResolver,
	oauthMgr *OAuthManager, mapping map[string]string) *OAuthAwareResolver {

	return &OAuthAwareResolver{fallback: fallback, oauth: oauthMgr, mapping: mapping}
}

func (r *OAuthAwareResolver) ResolveProviderCredential(
	ctx context.Context, provider string, ref domain.SecretRef) ([]byte, error) {

	if profile, ok := r.mapping[provider]; ok {
		material, err := r.oauth.AccessCredential(ctx, profile)
		if err != nil {
			return nil, fmt.Errorf("%w (run 'agents proxy oauth login %s')",
				ErrOAuthLoginRequired, profile)
		}
		return material, nil
	}
	return r.fallback.ResolveProviderCredential(ctx, provider, ref)
}

var _ ports.ProviderCredentialResolver = (*OAuthAwareResolver)(nil)

// OAuthProfileForProvider exposes the mapping to refresh logic.
func (r *OAuthAwareResolver) ProfileFor(provider string) string {
	return r.mapping[provider]
}
