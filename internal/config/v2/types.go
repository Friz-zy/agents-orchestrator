package v2

// ProjectConfig is the root per-project configuration.
type ProjectConfig struct {
	Project            ProjectMeta               `yaml:"project"`
	Resources          []ResourceConfig          `yaml:"resources,omitempty"`
	Worktree           *WorktreePolicy            `yaml:"worktree,omitempty"`
	Workflows          []WorkflowConfig           `yaml:"workflows,omitempty"`
	RunnerProfile      *RunnerProfile             `yaml:"runner_profile,omitempty"`
	CLIProfiles        []CLIProfile               `yaml:"cli_profiles,omitempty"`
	AgentProfile       *AgentProfileConfig        `yaml:"agent_profile,omitempty"`
	AgentRoleTemplates map[string]AgentRoleTemplateRef `yaml:"agent_role_templates,omitempty"`
	ResultCollectors   []ResultCollectorConfig    `yaml:"result_collectors,omitempty"`
	Policy             *PolicyConfig              `yaml:"policy,omitempty"`
}

type ProjectMeta struct {
	Name            string `yaml:"name"`
	Description     string `yaml:"description,omitempty"`
	ParentID        string `yaml:"parent_id,omitempty"`
	MaxParentDepth  int    `yaml:"max_parent_depth,omitempty"`
}

type ResourceConfig struct {
	Type   string                 `yaml:"type"`
	Name   string                 `yaml:"name"`
	URI    string                 `yaml:"uri,omitempty"`
	Config map[string]interface{} `yaml:"config,omitempty"`
}

type WorktreeStrategy string

const (
	WorktreeStrategyNone            WorktreeStrategy = "none"
	WorktreeStrategyProjectWorktree WorktreeStrategy = "project_worktree"
	WorktreeStrategyDirectMount     WorktreeStrategy = "direct_mount"
	WorktreeStrategyClone           WorktreeStrategy = "clone"
)

type CleanupPolicy string

const (
	CleanupKeep        CleanupPolicy = "keep"
	CleanupOnSuccess   CleanupPolicy = "cleanup_on_success"
	CleanupAfterReview CleanupPolicy = "cleanup_after_review"
	CleanupManual      CleanupPolicy = "manual"
)

type ReusePolicy string

const (
	ReusePolicyDenyDirty ReusePolicy = "deny_dirty"
	ReusePolicyWarnDirty ReusePolicy = "warn_dirty"
	ReusePolicyAllow     ReusePolicy = "allow"
)

type WorktreePolicy struct {
	Strategy       WorktreeStrategy `yaml:"strategy"`
	Resource       string           `yaml:"resource,omitempty"`
	BranchTemplate string           `yaml:"branch_template,omitempty"`
	ReusePolicy    ReusePolicy      `yaml:"reuse_policy,omitempty"`
	SetupCommands  []string         `yaml:"setup_commands,omitempty"`
	SetupTimeout   string           `yaml:"setup_timeout,omitempty"`
	Cleanup        CleanupPolicy    `yaml:"cleanup"`
	Paths          PathRules        `yaml:"paths,omitempty"`
}

type PathRules struct {
	Deny    []string `yaml:"deny,omitempty"`
	Copy    []string `yaml:"copy,omitempty"`
	Symlink []string `yaml:"symlink,omitempty"`
}

type WorkflowConfig struct {
	ID     string        `yaml:"id"`
	Name   string        `yaml:"name,omitempty"`
	Stages []StageConfig `yaml:"stages,omitempty"`
	Tags   []string      `yaml:"tags,omitempty"`
}

type StageConfig struct {
	ID    string   `yaml:"id"`
	Roles []string `yaml:"roles"`
}

type RunnerProfile struct {
	Type              string          `yaml:"type"`
	Capabilities      []string        `yaml:"capabilities,omitempty"`
	Timeout           string          `yaml:"timeout,omitempty"`
	HeartbeatInterval string          `yaml:"heartbeat_interval,omitempty"`
	Env               RunnerEnvConfig `yaml:"env,omitempty"`
	Mounts            []string        `yaml:"mounts,omitempty"`
}

type RunnerEnvConfig struct {
	Allowed  []string          `yaml:"allowed,omitempty"`
	Injected map[string]string `yaml:"injected,omitempty"`
}

type CLIProfileKind string

const (
	CLIKindKilo     CLIProfileKind = "kilo"
	CLIKindOpenCode CLIProfileKind = "opencode"
	CLIKindGeneric  CLIProfileKind = "generic"
)

type CLIProfile struct {
	Kind           CLIProfileKind        `yaml:"kind"`
	Binary         string                `yaml:"binary"`
	VersionProbe   string                `yaml:"version_probe,omitempty"`
	FlagProbe      string                `yaml:"flag_probe,omitempty"`
	Launch         CLIProfileLaunch      `yaml:"launch"`
	ResultCollector *ResultCollectorConfig `yaml:"result_collector,omitempty"`
}

type CLIProfileLaunch struct {
	Template       string   `yaml:"template"`
	SupportedFlags []string `yaml:"supported_flags,omitempty"`
}

type AgentProfileConfig struct {
	DefaultMode  string               `yaml:"default_mode,omitempty"`
	Permissions  []string             `yaml:"permissions,omitempty"`
	SecretRefs   []string             `yaml:"secret_refs,omitempty"`
	RoleTemplate *AgentRoleTemplateRef `yaml:"role_template,omitempty"`
}

type AgentRoleTemplateRef struct {
	Path    string `yaml:"path"`
	Content string `yaml:"content,omitempty"`
}

type ResultCollectorConfig struct {
	Type             string                  `yaml:"type" json:"type"`
	Path             string                  `yaml:"path,omitempty" json:"path,omitempty"`
	Format           string                  `yaml:"format,omitempty" json:"format,omitempty"`
	RequiredForModes []string                `yaml:"required_for_modes,omitempty" json:"required_for_modes,omitempty"`
	OptionalForModes []string                `yaml:"optional_for_modes,omitempty" json:"optional_for_modes,omitempty"`
	TimeoutSeconds   int                     `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
	Required         *bool                   `yaml:"required,omitempty" json:"required,omitempty"`
	Optional         *bool                   `yaml:"optional,omitempty" json:"optional,omitempty"`
	Collectors       []ResultCollectorConfig `yaml:"collectors,omitempty" json:"collectors,omitempty"`
}

var validCollectorTypes = []string{"result_file", "json_stdout", "exit_code", "protocol", "export", "chain"}

type PolicyConfig struct {
	ChildTaskCreate   string `yaml:"child_task_create,omitempty"`
	ChildSessionSpawn string `yaml:"child_session_spawn,omitempty"`
	TaskStatusUpdate  string `yaml:"task_status_update,omitempty"`
	ArtifactUpload    string `yaml:"artifact_upload,omitempty"`
	AutoDone          bool   `yaml:"auto_done,omitempty"`
}
