// Package bootstrap performs explicit dependency composition (ADR-006). There
// is no package-global state and no implicit $HOME path outside bootstrap
// configuration. All data_dir resolution happens here.
package bootstrap

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/adapters/artifacts"
	"github.com/rzv/agents-orchestrator/internal/adapters/container"
	"github.com/rzv/agents-orchestrator/internal/adapters/datadir"
	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/logstore"
	"github.com/rzv/agents-orchestrator/internal/adapters/oauth"
	"github.com/rzv/agents-orchestrator/internal/adapters/openaicompat"
	"github.com/rzv/agents-orchestrator/internal/adapters/pathcanon"
	"github.com/rzv/agents-orchestrator/internal/adapters/pricing"
	"github.com/rzv/agents-orchestrator/internal/adapters/shell"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/adapters/tmux"
	"github.com/rzv/agents-orchestrator/internal/adapters/vault"
	"github.com/rzv/agents-orchestrator/internal/adapters/workspace"
	"github.com/rzv/agents-orchestrator/internal/adapters/worktree"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/config/v1"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// EnvDataDir is the environment variable that overrides the data directory.
// When unset, bootstrap defaults to <user-home>/.agents.
const EnvDataDir = "ORCHESTRATOR_DATA_DIR"

// Container holds the composed Phase-0 use cases and their adapters. The SQLite
// store and Phase-1 use cases are opened on demand via Open (the init/validate
// commands do not need a database).
type Container struct {
	DataDir  *datadir.Manager
	Init     *application.InitDataDir
	Validate *application.ValidateConfig

	store *sqlite.Store
	phase *Phase1
}

// Options configures bootstrap resolution.
type Options struct {
	// DataDir explicitly overrides the data directory. If empty, the
	// ORCHESTRATOR_DATA_DIR environment variable is consulted, then
	// <home>/.agents.
	DataDir string
}

// New resolves the data directory and composes the Phase-0 dependency graph.
func New(opts Options) (*Container, error) {
	root, err := resolveDataDir(opts.DataDir)
	if err != nil {
		return nil, err
	}
	dd := datadir.New(root)
	return &Container{
		DataDir:  dd,
		Init:     application.NewInitDataDir(dd, dd),
		Validate: application.NewValidateConfig(dd),
	}, nil
}

// Phase1 holds the SQLite-backed durable store and the Phase-1 application use
// cases composed over it. CLI commands for project/task/session/audit operate
// exclusively through these use cases (plan 005 §5 Phase 1).
type Phase1 struct {
	Store           *sqlite.Store
	Config          v1.Config
	RegisterProject *application.RegisterProject
	CreateTask      *application.CreateTask
	TransitionTask  *application.TransitionTask
	GetTask         *application.GetTask
	CreateSession   *application.CreateSession
	CancelSession   *application.CancelSession
	RetrySession    *application.RetrySession
	GetSession      *application.GetSession
	ReadAudit       *application.ReadAudit
	VerifyAudit     *application.VerifyAudit
	StartSession    *application.StartSession
	ReadLogs        *application.ReadLogs
	Reconcile       *application.ReconcileSessions
	DecideApproval  *application.DecideApproval
	GetApproval     *application.GetApproval
	ListApprovals   *application.ListApprovals
	ListArtifacts   *application.ListArtifacts
	AttachSession   *application.AttachSession
	Secrets         *application.SecretManager
	Run             *application.FastRun
	Continuation    *application.Continuation
	ProxyRegistry   *application.ProxyRegistry
	MCPRegistry     *application.MCPServerRegistry
	ProxyKeys       *application.ProxyKeyService
	ProxyGateway    *application.Gateway
	ProxyMetrics    *application.ProxyMetrics
	OAuthManager    *application.OAuthManager
}

// Open ensures the data directory exists, opens the SQLite store (running
// migrations) and composes the Phase-1 use cases. The returned Phase1 owns the
// store; callers should defer Close. It is safe to call once per process.
func (c *Container) Open(ctx context.Context) (*Phase1, error) {
	if c.store != nil {
		return c.phase, nil
	}
	cfg, err := c.readValidatedConfig(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.DataDir.Ensure(ctx); err != nil {
		return nil, fmt.Errorf("bootstrap: ensure data dir: %w", err)
	}
	if err := c.DataDir.EnsureKeyFile(); err != nil {
		return nil, fmt.Errorf("bootstrap: ensure vault key: %w", err)
	}
	store, err := sqlite.Open(ctx, c.DataDir.DBPath())
	if err != nil {
		return nil, fmt.Errorf("bootstrap: open store: %w", err)
	}
	c.store = store
	p1, err := c.phase1(ctx, cfg)
	if err != nil {
		_ = store.Close()
		c.store = nil
		return nil, err
	}
	if err := p1.VerifyAudit.Execute(ctx); err != nil {
		_ = store.Close()
		c.store = nil
		return nil, fmt.Errorf("bootstrap: audit integrity failure: %w", err)
	}
	if err := p1.Reconcile.Execute(ctx); err != nil {
		_ = store.Close()
		c.store = nil
		return nil, fmt.Errorf("bootstrap: reconcile sessions: %w", err)
	}
	c.phase = p1
	return p1, nil
}

// readValidatedConfig reads the configuration once and applies the complete
// validation pipeline before Phase-2 execution dependencies are composed.
func (c *Container) readValidatedConfig(ctx context.Context) (v1.Config, error) {
	raw, err := c.DataDir.ReadConfig(ctx)
	if err != nil {
		return v1.Config{}, fmt.Errorf("bootstrap: read config: %w", err)
	}
	if err := application.ValidateYAML(raw); err != nil {
		return v1.Config{}, fmt.Errorf("bootstrap: validate config: %w", err)
	}
	cfg, err := v1.DecodeYAMLStrict(raw)
	if err != nil {
		return v1.Config{}, fmt.Errorf("bootstrap: decode validated config: %w", err)
	}
	return cfg, nil
}

// phase1 composes the use cases over the already-open store.
func (c *Container) phase1(ctx context.Context, cfg v1.Config) (*Phase1, error) {
	ids := idgen.NewGenerator()
	clock := idgen.NewClock()
	canon := pathcanon.New()
	store := c.store
	keyVault, err := vault.Open(c.DataDir.Root(), c.DataDir.KeyPath())
	if err != nil {
		return nil, fmt.Errorf("bootstrap: open vault: %w", err)
	}
	timeout, err := time.ParseDuration(cfg.Runner.Timeout)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: parse validated runner timeout: %w", err)
	}
	// ADR-014: local runners are constructed once; profiles may select them
	// independently. Container profiles receive their own immutable runner
	// instance when their image differs from the node fallback.
	runners := map[domain.RunnerType]ports.Runner{
		domain.RunnerTypeShell: shell.New(),
		domain.RunnerTypeTmux:  tmux.New(),
	}
	profileRunners := map[string]ports.Runner{}
	containerRunners := map[string]ports.Runner{}
	containerOptions, cerr := buildContainerRuntimeOptions(cfg.Runner.Container, c.DataDir.Root())
	if cerr != nil {
		return nil, fmt.Errorf("bootstrap: container runtime contract: %w", cerr)
	}
	if cfg.Runner.Container.Image != "" {
		containerRunner, cerr := container.New(cfg.Runner.Container.Binary, cfg.Runner.Container.Image, cfg.Runner.Container.MountTarget, containerOptions)
		if cerr != nil {
			return nil, fmt.Errorf("bootstrap: container runner: %w", cerr)
		}
		runners[domain.RunnerTypeContainer] = containerRunner
		containerRunners[containerRunnerKey(cfg.Runner.Container.Binary, cfg.Runner.Container.Image, cfg.Runner.Container.MountTarget)] = containerRunner
	}
	profileNames := make([]string, 0, len(cfg.Run.Profiles))
	for name := range cfg.Run.Profiles {
		profileNames = append(profileNames, name)
	}
	sort.Strings(profileNames)
	for _, name := range profileNames {
		profile := cfg.Run.Profiles[name]
		runnerType := profile.Runner
		if runnerType == "" {
			runnerType = cfg.Runner.Type
		}
		if runnerType != string(domain.RunnerTypeContainer) {
			runner, ok := runners[domain.RunnerType(runnerType)]
			if !ok {
				return nil, fmt.Errorf("bootstrap: profile %q runner %q is unavailable", name, runnerType)
			}
			profileRunners[name] = runner
			continue
		}
		image, mountTarget, err := configuredContainerProfile(cfg.Runner.Container, profile)
		if err != nil {
			return nil, fmt.Errorf("bootstrap: profile %q: %w", name, err)
		}
		key := containerRunnerKey(cfg.Runner.Container.Binary, image, mountTarget)
		runner, ok := containerRunners[key]
		if !ok {
			runner, err = container.New(cfg.Runner.Container.Binary, image, mountTarget, containerOptions)
			if err != nil {
				return nil, fmt.Errorf("bootstrap: profile %q container runner: %w", name, err)
			}
			containerRunners[key] = runner
		}
		profileRunners[name] = runner
	}
	resolver, err := application.NewProfileRunnerResolver(domain.RunnerType(cfg.Runner.Type), runners, profileRunners)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: validated runner type is unavailable: %w", err)
	}
	attacher, _ := runners[domain.RunnerTypeTmux].(ports.TerminalAttacher)
	p := &Phase1{
		Store:           store,
		Config:          cfg,
		RegisterProject: application.NewRegisterProject(store, ids, clock, canon),
		CreateTask:      application.NewCreateTask(store, ids, clock),
		TransitionTask:  application.NewTransitionTask(store, ids, clock),
		GetTask:         application.NewGetTask(store),
		CreateSession:   application.NewCreateSession(store, ids, clock),
		CancelSession:   application.NewCancelSessionWithRunner(store, ids, clock, resolver),
		RetrySession:    application.NewRetrySession(store, ids, clock),
		GetSession:      application.NewGetSession(store),
		ReadAudit:       application.NewReadAudit(store),
		VerifyAudit:     application.NewVerifyAudit(store),
		StartSession:    application.NewStartSession(store, ids, clock, resolver, worktree.New(c.DataDir.Root()), keyVault, logstore.New(c.DataDir.Root()), timeout, application.StartSessionOptions{ApprovalRequired: cfg.Policy.ApprovalRequired, Artifacts: artifacts.New(c.DataDir.Root())}),
		ReadLogs:        application.NewReadLogs(logstore.New(c.DataDir.Root())),
		Reconcile:       application.NewReconcileSessions(store, ids, clock, resolver),
		DecideApproval:  application.NewDecideApproval(store, ids, clock, application.LocalApprovalAuthorizer{}),
		GetApproval:     application.NewGetApproval(store),
		ListApprovals:   application.NewListApprovals(store),
		ListArtifacts:   application.NewListArtifacts(store),
		AttachSession:   application.NewAttachSession(store, attacher),
		Secrets:         application.NewSecretManager(store, keyVault, ids, clock),
	}
	p.Run = application.NewFastRun(store, ids, clock, canon, workspace.New(),
		p.RegisterProject, p.CreateTask, p.TransitionTask, keyVault)
	p.Continuation = application.NewContinuation(store, ids, clock,
		p.ReadLogs, p.ListArtifacts)
	if cfg.Proxy.Enabled {
		oauthManager := application.NewOAuthManager(store, ids, clock, keyVault,
			buildOAuthProfiles(cfg.Proxy.OAuthProfiles), buildOAuthGrants(cfg.Proxy.OAuthProfiles))
		p.OAuthManager = oauthManager
		oauthMapping := map[string]string{}
		for _, pc := range cfg.Proxy.Providers {
			if strings.TrimSpace(pc.OAuthProfile) != "" {
				oauthMapping[pc.Name] = strings.TrimSpace(pc.OAuthProfile)
			}
		}
		var proxyCreds ports.ProviderCredentialResolver = application.NewVaultCredentialResolver(keyVault)
		if len(oauthMapping) > 0 {
			proxyCreds = application.NewOAuthAwareResolver(proxyCreds, oauthManager, oauthMapping)
		}
		mcpRegistry := application.NewMCPServerRegistry(store, ids, clock)
		for _, mc := range cfg.Proxy.MCPServers {
			var credential []byte
			if mc.CredentialRef != nil {
				ref := domain.SecretRef{Scope: mc.CredentialRef.Scope, ID: mc.CredentialRef.ID}
				credential, _ = keyVault.Resolve(context.Background(), ref)
			}
			if err := mcpRegistry.SeedFromConfig(ctx, []application.ConfiguredMCPServer{{
				Name: mc.Name, Transport: mc.Transport, Command: mc.Command,
				URL: mc.URL, Credential: credential, ProjectScope: mc.ProjectScope,
				AllowedTools: mc.AllowedTools, Enabled: mc.Enabled,
			}}); err != nil {
				return nil, fmt.Errorf("bootstrap: mcp registry: %w", err)
			}
		}
		p.MCPRegistry = mcpRegistry
		var proxyMetrics *application.ProxyMetrics
		if cfg.Proxy.MetricsEnabled {
			proxyMetrics = application.NewProxyMetrics()
		}
		registry, rerr := buildProxyRegistry(ctx, store, ids, clock, keyVault, cfg.Proxy, proxyCreds)
		if rerr != nil {
			return nil, rerr
		}
		p.ProxyRegistry = registry
		p.ProxyKeys = application.NewProxyKeyService(store, ids, clock)
		p.ProxyMetrics = proxyMetrics
		p.ProxyGateway = application.NewGateway(store, ids, clock, p.ProxyKeys, registry,
			application.NewAccounting(store, clock))
		if cfg.Proxy.Pricing.Enabled {
			catalog := pricing.New(cfg.Proxy.Pricing.URL)
			go catalog.Refresh(ctx)
			p.ProxyGateway.AttachPricing(catalog)
		}
		if cfg.Proxy.RetainContent {
			p.ProxyGateway.EnableContentRetention()
		}
		if p.ProxyMetrics != nil {
			p.ProxyGateway.AttachMetrics(p.ProxyMetrics)
		}
		p.ProxyGateway.AttachOAuth(oauthManager)
	}
	return p, nil
}

// buildProxyRegistry seeds the Stage-5.1 provider registry from validated
// config: one OpenAI-compatible invoker per connection, vault-backed
// credential resolution, audited registration.
func buildProxyRegistry(ctx context.Context, store *sqlite.Store, ids ports.IDGenerator, clock ports.Clock, vault *vault.Vault, proxy v1.ProxyConfig, creds ports.ProviderCredentialResolver) (*application.ProxyRegistry, error) {
	_ = vault
	registry := application.NewProxyRegistry(store, ids, clock, creds)
	configured := make([]application.ConfiguredProvider, 0, len(proxy.Providers))
	for _, pc := range proxy.Providers {
		baseURL, berr := v1.EffectiveBaseURL(pc.Kind, pc.BaseURL)
		if berr != nil {
			return nil, fmt.Errorf("bootstrap: provider %q: %w", pc.Name, berr)
		}
		invoker, err := openaicompat.New(baseURL)
		if err != nil {
			return nil, fmt.Errorf("bootstrap: provider %q: %w", pc.Name, err)
		}
		ref := domain.SecretRef{Scope: pc.CredentialRef.Scope, ID: pc.CredentialRef.ID}
		configured = append(configured, application.ConfiguredProvider{
			Name:            pc.Name,
			BaseURL:         pc.BaseURL,
			ModelAllowlist:  append([]string(nil), pc.Models...),
			Enabled:         pc.Enabled,
			CredentialRef:   ref,
			Invoker:         invoker,
			Streamer:        invoker,
			MaxTokensPerMin: pc.MaxTokensPerMin,
			MaxConcurrent:   pc.MaxConcurrent,
		})
	}
	if err := registry.SeedFromConfig(ctx, configured); err != nil {
		return nil, fmt.Errorf("bootstrap: provider registry: %w", err)
	}
	aliases := make(map[string][]ports.RoutingCandidate, len(proxy.Aliases))
	for name, aliasCfg := range proxy.Aliases {
		candidates := make([]ports.RoutingCandidate, 0, len(aliasCfg.Candidates))
		for _, cand := range aliasCfg.Candidates {
			candidates = append(candidates, ports.RoutingCandidate{Provider: cand.Provider, Model: cand.Model})
		}
		aliases[name] = candidates
	}
	registry.SeedAliases(aliases)
	return registry, nil
}

// resolveDataDir returns the absolute data directory. It checks, in order:
//  1. an explicit override passed via Options
//  2. the ORCHESTRATOR_DATA_DIR environment variable
//  3. <user-home>/.agents
//
// No implicit $HOME path is used outside this function (ADR-006).
func resolveDataDir(override string) (string, error) {
	dir := strings.TrimSpace(override)
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv(EnvDataDir))
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home dir for data dir: %w", err)
		}
		dir = filepath.Join(home, ".agents")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve absolute data dir: %w", err)
	}
	return abs, nil
}

func buildOAuthProfiles(cfg []v1.ProxyOAuthProfileConfig) map[string]oauth.Profile {
	out := make(map[string]oauth.Profile, len(cfg))
	for _, prof := range cfg {
		out[strings.TrimSpace(prof.Name)] = oauth.Profile{
			AuthURL: prof.AuthURL, TokenURL: prof.TokenURL,
			ClientID: prof.ClientID, Scopes: append([]string(nil), prof.Scopes...),
		}
	}
	return out
}

func buildOAuthGrants(cfg []v1.ProxyOAuthProfileConfig) map[string]string {
	out := make(map[string]string, len(cfg))
	for _, prof := range cfg {
		out[strings.TrimSpace(prof.Name)] = prof.Grant
	}
	return out
}

func containerRunnerKey(binary, image, mountTarget string) string {
	return strings.Join([]string{binary, image, mountTarget}, "\x00")
}

func configuredContainerProfile(base v1.ContainerConfig, profile v1.RunProfile) (string, string, error) {
	image := strings.TrimSpace(base.Image)
	mountTarget := strings.TrimSpace(base.MountTarget)
	if profile.ContainerProfile != "" {
		selected, ok := base.Profiles[profile.ContainerProfile]
		if !ok {
			return "", "", fmt.Errorf("unknown container profile %q", profile.ContainerProfile)
		}
		image = strings.TrimSpace(selected.Image)
		if strings.TrimSpace(selected.MountTarget) != "" {
			mountTarget = strings.TrimSpace(selected.MountTarget)
		}
	}
	if strings.TrimSpace(profile.ContainerImage) != "" {
		image = strings.TrimSpace(profile.ContainerImage)
	}
	if image == "" {
		return "", "", fmt.Errorf("container image is not configured")
	}
	return image, mountTarget, nil
}

func buildContainerRuntimeOptions(cfg v1.ContainerConfig, dataRoot string) (container.RuntimeOptions, error) {
	configDir := strings.TrimSpace(cfg.ConfigDir)
	if configDir == "" {
		configDir = filepath.Join(dataRoot, "sandbox-config")
		if err := ensureDefaultConfigDir(configDir); err != nil {
			return container.RuntimeOptions{}, err
		}
	}
	if err := validateConfigDir(configDir); err != nil {
		return container.RuntimeOptions{}, err
	}
	return container.RuntimeOptions{
		ConfigDir:        configDir,
		StorageVolume:    cfg.StorageVolume,
		NetworkMode:      cfg.NetworkMode,
		AllowHostNetwork: cfg.AllowHostNetwork,
		UserNSMode:       cfg.UserNSMode,
		AgentAPIPort:     cfg.AgentAPIPort,
		AgentAPIHostPort: cfg.AgentAPIHostPort,
	}, nil
}

// ensureDefaultConfigDir creates the bootstrap-owned config directory only
// when it is absent. A pre-existing directory may be a read-only Compose bind
// mount, so it must be validated but never chmod-ed or otherwise modified.
func ensureDefaultConfigDir(configDir string) error {
	_, err := os.Lstat(configDir)
	if err == nil {
		return nil
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("inspect dedicated config mount: %w", err)
	}

	// DataDir.Ensure normally creates the parent first. Keeping this parent
	// creation makes the helper safe for direct composition tests as well.
	if err := os.MkdirAll(filepath.Dir(configDir), 0o700); err != nil {
		return fmt.Errorf("create dedicated config mount parent: %w", err)
	}
	if err := os.Mkdir(configDir, 0o700); err != nil {
		if !os.IsExist(err) {
			return fmt.Errorf("create dedicated config mount: %w", err)
		}
		// Another initializer won the race. Treat it as pre-existing and let
		// validateConfigDir enforce the same safety checks without chmod-ing it.
		return nil
	}
	return nil
}

func validateConfigDir(configDir string) error {
	if !filepath.IsAbs(configDir) || filepath.Clean(configDir) != configDir || strings.Contains(configDir, "..") || strings.ContainsRune(configDir, '\x00') {
		return fmt.Errorf("configured config mount must be a clean absolute path")
	}
	info, err := os.Lstat(configDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("configured config mount must be an existing non-symlink directory")
	}
	mode := info.Mode().Perm()
	if mode&0o077 != 0 || mode&0o500 != 0o500 {
		return fmt.Errorf("configured config mount must be owner-readable and owner-only (mode %o)", mode)
	}
	physical, err := filepath.EvalSymlinks(configDir)
	if err != nil || filepath.Clean(physical) != configDir {
		return fmt.Errorf("configured config mount must not contain symlink components")
	}
	return nil
}
