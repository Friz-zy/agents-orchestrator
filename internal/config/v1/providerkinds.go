package v1

import "strings"

// ProviderKind is one built-in OpenAI-compatible provider template
// (architecture reference: sst/opencode and KiloCode maintain data-driven
// provider tables instead of per-vendor adapters). Operators may instantiate
// ANY number of provider entries per kind — e.g. several OpenAI accounts
// with different keys — because every providers[] entry is independent.
type ProviderKind struct {
	// DefaultBaseURL is pre-filled when an instance omits base_url.
	DefaultBaseURL string
	// KeyEnvHint documents where operators usually obtain the key.
	KeyEnvHint string
	// BrowserLogin marks vendors known to expose interactive OAuth flows;
	// such instances typically pair with an oauth_profiles entry.
	BrowserLogin bool
}

// BuiltinProviderKinds is the curated template table. Vendors whose base URL
// is deployment-specific (Azure, enterprise gateways) intentionally have no
// default here — the operator supplies base_url explicitly, exactly like
// opencode treats unknown providers.
var BuiltinProviderKinds = map[string]ProviderKind{
	"openai":     {DefaultBaseURL: "https://api.openai.com/v1", KeyEnvHint: "OPENAI_API_KEY"},
	"openrouter": {DefaultBaseURL: "https://openrouter.ai/api/v1", KeyEnvHint: "OPENROUTER_API_KEY"},
	"groq":       {DefaultBaseURL: "https://api.groq.com/openai/v1", KeyEnvHint: "GROQ_API_KEY"},
	"together":   {DefaultBaseURL: "https://api.together.xyz/v1", KeyEnvHint: "TOGETHER_API_KEY"},
	"deepseek":   {DefaultBaseURL: "https://api.deepseek.com/v1", KeyEnvHint: "DEEPSEEK_API_KEY"},
	"mistral":    {DefaultBaseURL: "https://api.mistral.ai/v1", KeyEnvHint: "MISTRAL_API_KEY"},
	"xai":        {DefaultBaseURL: "https://api.x.ai/v1", KeyEnvHint: "XAI_API_KEY"},
	"ollama":     {DefaultBaseURL: "http://127.0.0.1:11434/v1", KeyEnvHint: "-"},
	"vllm":       {DefaultBaseURL: "http://127.0.0.1:8000/v1", KeyEnvHint: "-"},
}

// NormalizeProviderInstance fills kind-derived defaults into one provider
// entry. Returns an error for unknown kinds. Empty kind means a fully custom
// OpenAI-compatible endpoint (base_url mandatory).
func NormalizeProviderInstance(kind, name, baseURL string) (string, string, error) {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return "", strings.TrimSpace(baseURL), nil
	}
	def, ok := BuiltinProviderKinds[kind]
	if !ok {
		return "", "", &UnknownProviderKindError{Kind: kind}
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = def.DefaultBaseURL
	}
	return kind, baseURL, nil
}

// UnknownProviderKindError signals a typo'd or unsupported kind value.
type UnknownProviderKindError struct{ Kind string }

func (e *UnknownProviderKindError) Error() string {
	return "unknown provider kind " + strconv_Quote(e.Kind)
}

func strconv_Quote(s string) string {
	b := []byte{'"'}
	for _, r := range s {
		switch r {
		case '"', '\\':
			b = append(b, '\\', byte(r))
		default:
			b = append(b, string(r)...)
		}
	}
	return string(append(b, '"'))
}

// EffectiveBaseURL resolves the dispatch URL for a provider instance: an
// explicit base_url wins; otherwise the kind template supplies the default.
// Unknown kinds with an explicit URL pass through unchanged.
func EffectiveBaseURL(kind, baseURL string) (string, error) {
	if strings.TrimSpace(baseURL) != "" {
		if _, ok := BuiltinProviderKinds[strings.TrimSpace(kind)]; strings.TrimSpace(kind) != "" && !ok {
			return "", &UnknownProviderKindError{Kind: kind}
		}
		return strings.TrimSpace(baseURL), nil
	}
	def, ok := BuiltinProviderKinds[strings.TrimSpace(kind)]
	if !ok {
		return "", &UnknownProviderKindError{Kind: kind}
	}
	return def.DefaultBaseURL, nil
}
