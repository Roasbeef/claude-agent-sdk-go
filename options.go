package claudeagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Options holds configuration for a Claude agent client.
//
// Options are provided via functional options passed to NewClient.
// All fields have sensible defaults and can be selectively overridden.
type Options struct {
	// SystemPrompt is the system prompt sent to Claude.
	// Can be a string or SystemPromptPreset for preset prompts.
	SystemPrompt string

	// SystemPromptPreset uses a preset system prompt configuration.
	// Use "claude_code" to get Claude Code's default system prompt.
	SystemPromptPreset *SystemPromptConfig

	// SystemPromptSnapshot records the conversation's system prompt once and
	// reuses it verbatim on every later request and resume. Recommended: true.
	//
	// It is worth setting because a system prompt that changes mid-conversation
	// invalidates the API prompt-cache prefix and, with extended thinking,
	// discards the model's earlier reasoning. A CLI upgrade between launches, a
	// flipped flag, or a different append is enough to cause that. A recorded
	// prompt cannot change until the conversation is compacted.
	//
	// As of v0.3.270 recording is the default, so the pointer distinguishes
	// two behaviors, not three:
	//   - nil or true: the default. The prompt is rendered on the first
	//     request with the append (or a custom prompt) included, sent, and
	//     recorded; every later request and resume sends the record as-is —
	//     even when a later launch passes different text — until compaction.
	//   - false: never record; render fresh every request. For iterating on
	//     prompt text, or a host that must change its append within a session.
	//
	// Before v0.3.270 an omitted field recorded only a bare preset and left a
	// custom prompt or append rendering fresh each launch; that is no longer
	// the default.
	//
	// Safe to set before the feature reaches an account: where recording is
	// not yet enabled, and on Bedrock, Vertex and Foundry today, the field is
	// accepted and does nothing (sdk.d.ts v0.3.270 L4178).
	SystemPromptSnapshot *bool

	// Model specifies which Claude model to use.
	// Default: "claude-sonnet-4-5-20250929"
	Model string

	// MainAgent names the agent to apply to the main thread.
	MainAgent string

	// FallbackModel is the fallback model list to use if the primary model is
	// overloaded or unavailable. Accepts a comma-separated list to try in order;
	// the primary model is re-tried at the start of each user turn.
	FallbackModel string

	// CLIPath is the path to the Claude Code CLI executable.
	// If empty, the CLI will be discovered from PATH.
	CLIPath string

	// ExtraArgs are arbitrary Claude CLI flags appended after SDK-managed flags.
	// A nil value emits a bare flag.
	ExtraArgs map[string]*string

	// Cwd is the current working directory for the agent.
	// Default: process.cwd() equivalent
	Cwd string

	// AdditionalDirectories are additional directories Claude can access.
	AdditionalDirectories []string

	// ProjectConfigRoot names the trusted checkout that Cwd is a worktree of,
	// and is emitted as --project-config-root. Must be an absolute path.
	//
	// It moves where the session reads its project configuration from:
	// project settings (hooks, permissions), .mcp.json, the .claude config
	// trees (commands, agents, skills, workflows, routines, output-styles)
	// and CLAUDE_PROJECT_DIR all come from here instead of Cwd. So whatever
	// the branch checked out in Cwd happens to carry is not what the session
	// runs.
	//
	// That inversion is the point: a worktree of an untrusted branch can be
	// given a session whose hooks and permission rules come from a checkout
	// you control. It also means pointing this at a directory you do not
	// control hands that directory's hooks a session, so treat it as the
	// security decision it is.
	//
	// A routine cannot be activated through it (sdk.d.ts v0.3.278 L1469).
	ProjectConfigRoot string

	// Env is a map of environment variables to overlay onto the CLI
	// subprocess environment. Entries are appended to os.Environ()
	// before spawn, so parent-process variables like PATH and HOME
	// remain visible to the subprocess by default.
	//
	// Note: this is the inverse of the TypeScript SDK's Options.env,
	// which REPLACES the subprocess environment entirely (sdk.d.ts
	// v0.3.150 L1326-L1332). Callers porting from TS that relied on
	// the replace-semantics must clear inherited variables themselves;
	// there is no opt-in flag for replace mode.
	//
	// ANTHROPIC_API_KEY should be set here or in the parent
	// environment.
	Env map[string]string

	// PermissionMode controls tool execution permissions.
	// Default: PermissionModeDefault, which keeps manual approvals through
	// CanUseTool. Set "" to omit --permission-mode and let the CLI pick its
	// starting mode as it does for claude -p: the settings'
	// permissions.defaultMode, else auto where auto mode is available.
	PermissionMode PermissionMode

	// AllowDangerouslySkipPermissions enables bypassing permissions.
	// Required when using PermissionModeBypassAll.
	AllowDangerouslySkipPermissions bool

	// CanUseTool is a callback invoked before tool execution.
	// Return PermissionAllow to proceed or PermissionDeny to block.
	CanUseTool CanUseToolFunc

	// PermissionPrompts says who answers permission prompts. Empty means
	// PermissionPromptsHost.
	//
	// PermissionPromptsNone does not loosen anything: the permission mode
	// (including auto mode's classifier), the rules and the hooks all still
	// decide as they would otherwise. It removes only the fallback — a call
	// that would have prompted is denied at once, and Claude is told the
	// session has no approval surface rather than being left to wait.
	//
	// It overrides CanUseTool rather than conflicting with it: the callback is
	// never invoked under PermissionPromptsNone. Setting both is legitimate
	// for a host that installs a callback globally and suppresses prompting
	// for one unattended session (sdk.d.ts v0.3.263 L1836).
	PermissionPrompts PermissionPrompts

	// OnElicitation handles MCP server requests for user input.
	OnElicitation OnElicitationFunc

	// OnUserDialog handles request_user_dialog control requests from the CLI.
	// Each dialogKind defines its own payload + result shape. When the
	// callback answers cancelled, the CLI applies the dialog's default
	// behavior. When unset, the SDK leaves the request unanswered, so a
	// capable client attached to the same session (or the CLI's dialog
	// deadline) settles it.
	//
	// The CLI only sends kinds that some attached client declared in
	// SupportedDialogKinds. On a multi-client session a kind this host did not
	// declare can still arrive. Upstream says to leave such a request
	// unanswered and never to answer it cancelled, which is a real settlement
	// (sdk.d.ts v0.3.310 L5261). The Go SDK has no way to stay silent from
	// inside the callback yet (#198): an error return answers cancelled.
	//
	// A dialog may have no deadline, staying up until answered or withdrawn
	// with control_cancel_request. The SDK doesn't yet cancel the callback's
	// context on withdrawal, and the callback runs on the message pump (#311).
	OnUserDialog OnUserDialogFunc

	// SupportedDialogKinds declares the request_user_dialog dialog_kind
	// values this consumer's OnUserDialog can actually render (e.g.
	// "refusal_fallback_prompt"). The CLI fails closed on absence: a dialog
	// kind not declared here is never emitted to this session, and the flow
	// behind it degrades to its no-dialog behavior. Requires OnUserDialog —
	// a non-empty list without the callback is rejected at initialize. On
	// multi-client sessions the first-attached client's declaration wins.
	SupportedDialogKinds []string

	// PerTaskStopAffordance declares that this consumer renders a per-task
	// stop control wired to the stop_task control request, so a user can stop
	// one background task without stopping the rest.
	//
	// It changes what an interrupt does. Declared, an interrupt on an
	// open-input (interactive stream-json) session aborts only the current
	// turn and spares running background agents and workflows; the user stops
	// those one at a time through the consumer's own affordance. The CLI
	// fails closed on absence — an interrupt kills background tasks, because
	// a spared runaway task would otherwise be unstoppable from a consumer
	// that cannot render a stop control.
	//
	// A closed-input run is the exception. The string-prompt form and -p both
	// close stdin, and with stdin closed a stop_task control could never be
	// delivered, so hold-back tasks are killed at the held-result release
	// regardless of this declaration.
	//
	// First-attached-client wins on multi-client sessions; later initializes
	// do not change it (sdk.d.ts v0.3.251 L1667).
	PerTaskStopAffordance *bool

	// AskWhenAutoModeCannotCheck routes a call to CanUseTool, marked
	// PermissionContext.AutoModeUnchecked, where auto mode's safety check
	// isn't available (behind a gateway that drops it, say), instead of
	// refusing it. Set it only if a person answers: a CanUseTool that allows
	// everything runs the call with no check at all. Calls stay refused when
	// the check fails or times out, and under auto mode deny rules. Needs
	// CanUseTool. First-attached-client wins on multi-client sessions; later
	// initializes, including Reinitialize, do not change it (sdk.d.ts
	// v0.3.346 L2015, L5277).
	AskWhenAutoModeCannotCheck *bool

	// GetHostAuthToken handles host-auth-token refresh requests from the CLI.
	// If unset, the SDK replies with an error response.
	GetHostAuthToken GetHostAuthTokenFunc

	// Hooks register lifecycle callbacks for events like tool use.
	Hooks map[HookType][]HookConfig

	// Agents defines specialized subagents for task delegation.
	Agents map[string]AgentDefinition

	// PlanModeInstructions customizes the plan-mode workflow body.
	PlanModeInstructions string

	// Title sets a custom session title.
	Title string

	// Skills limits main-session skills to the named allowlist.
	Skills []string

	// PromptSuggestions enables next-prompt suggestion events.
	PromptSuggestions *bool

	// AgentProgressSummaries enables agent progress summary events.
	AgentProgressSummaries *bool

	// ForwardSubagentText surfaces subagent text in the main stream.
	ForwardSubagentText *bool

	// VerbatimPrompts sends every user message with client_composed set, so
	// the CLI delivers prompt text as written: no @path expansion and no
	// slash-command dispatch. Use it when prompts are assembled from content
	// the end user did not type. There is no per-message opt-out while it is
	// on; for per-turn control leave it off and set
	// UserMessage.ClientComposed on individual messages. Requires Claude Code
	// 2.1.248 or later; older CLIs ignore the field (sdk.d.ts v0.3.290 L1893).
	VerbatimPrompts bool

	// ToolAliases maps a tool name to a redirect target. When the model
	// emits a `tool_use` whose name is a key in the map, the execution path
	// resolves the mapped value instead. Single-hop (cycles do not loop).
	// Complementary to DisallowedTools; alias only affects name-based
	// lookup of model-emitted tool_use blocks.
	ToolAliases map[string]string

	// SessionOptions configure session behavior (create/resume/fork).
	SessionOptions SessionOptions

	// MCPServers configure MCP servers for custom tool integration.
	MCPServers map[string]MCPServerConfig

	// MCPServersDelivery selects how MCPServers reach the Claude Code
	// process. Empty means MCPServersDeliveryArgv. In-process servers
	// (SDKMcpServers) are not affected (sdk.d.ts v0.3.330 L2103).
	MCPServersDelivery MCPServersDelivery

	// SkillsConfig controls Skills loading behavior.
	SkillsConfig SkillsConfig

	// SettingSources controls which filesystem settings to load.
	// Options: "user", "project", "local"
	// When omitted, no filesystem settings are loaded (SDK default).
	SettingSources []SettingSource

	// SettingsPath loads explicit settings from the given JSON file path.
	// Mutually exclusive with Settings.
	SettingsPath string

	// Settings supplies inline Claude Code settings as JSON.
	// Mutually exclusive with SettingsPath.
	Settings *Settings

	// SettingsDelivery selects how Settings reach the Claude Code process.
	// Empty means SettingsDeliveryArgv. SettingsPath always goes on the
	// command line.
	//
	// Either way, a limit the session needs before it does anything (a
	// permission mode, deny rules) belongs in the options, not in a request
	// made after Connect: a session can start work by itself (a resumed tool
	// call, a due scheduled task) before Claude Code handles that request.
	SettingsDelivery SettingsDelivery

	// ManagedSettings supplies inline managed settings as JSON.
	ManagedSettings *Settings

	// Sandbox configures sandbox behavior programmatically.
	//
	// Not yet sent to the CLI (#301): nothing reads this field. Use
	// Settings.Sandbox through WithSettings instead.
	Sandbox *SandboxSettings

	// Betas enables beta features.
	// Each beta header is passed to the CLI via --betas as a comma-separated
	// list. Example: []string{"context-1m-2025-08-07"}.
	Betas []string

	// Debug enables debug logging from the CLI.
	Debug bool

	// DebugFile writes debug logs to the specified file.
	// When set, the CLI implicitly enables debug logging.
	DebugFile string

	// ExcludeDynamicSystemPromptSections moves per-machine sections (cwd,
	// env info, memory paths, git status) from the system prompt into the
	// first user message. This improves cross-invocation prompt-cache reuse
	// by keeping the system prompt prefix stable across runs.
	//
	// The CLI only honors this flag with the default system prompt — it is
	// ignored when SystemPrompt is set to a custom string.
	ExcludeDynamicSystemPromptSections bool

	// Plugins loads custom plugins from local paths.
	Plugins []PluginConfig

	// PluginDelivery selects how Plugins reach the Claude Code process. Empty
	// means PluginDeliveryArgv.
	//
	// This exists because the command line is a bounded resource:
	// PluginDeliveryArgv spends one --plugin-dir flag per plugin, and Windows
	// refuses to start a process whose command line exceeds 32,767 characters.
	// PluginDeliveryInitialize moves the list to stdin instead, so the command
	// line stops growing with the plugin count. Loading is otherwise identical
	// (sdk.d.ts v0.3.263 L1889).
	PluginDelivery PluginDelivery

	// OutputFormat defines structured output format for agent results.
	OutputFormat *OutputFormat

	// AllowedTools is a list of allowed tool names.
	// If empty, all tools are allowed.
	//
	// Note: passing "Skill" here is deprecated as of TS SDK v0.3.150
	// (sdk.d.ts L1265-L1268). Per-agent skill preloading lives on
	// AgentDefinition.Skills; a top-level user-facing skills option
	// is tracked separately and is not yet exposed by the Go SDK
	// (the existing Options.Skills field mirrors the control-init
	// loading allowlist, which is a different surface).
	AllowedTools []string

	// DisallowedTools is a list of tool names to explicitly disallow for this
	// agent. MCP server-level specs (mcp__server, mcp__server__*, mcp__*)
	// remove every tool from the named server (or all MCP tools).
	DisallowedTools []string

	// Tools configures available built-in tools.
	// Can be a list of tool names or use preset "claude_code".
	//
	// Note: native builds may provide search via Bash `find`/`grep`
	// instead of the dedicated Grep/Glob tools. List Grep/Glob here
	// or in AllowedTools to get them.
	Tools *ToolsConfig

	// Thinking controls Claude's thinking/reasoning behavior.
	// When set, takes precedence over MaxThinkingTokens.
	Thinking *ThinkingConfig

	// Effort controls how much effort Claude puts into its response.
	Effort EffortLevel

	// MaxBudgetUsd is the maximum budget in USD for the query.
	MaxBudgetUsd *float64

	// TaskBudget is the maximum task budget for the query.
	TaskBudget *TaskBudget

	// MaxThinkingTokens is the maximum tokens for thinking process.
	//
	// Deprecated: Use Thinking instead.
	MaxThinkingTokens *int

	// MaxTurns is the maximum conversation turns.
	MaxTurns *int

	// EnableFileCheckpointing enables file change tracking for rewinding,
	// which Stream.RewindFiles needs. It sets
	// CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING for the CLI, as the TS SDK
	// does. An administrator's managed fileCheckpointingEnabled false, or
	// CLAUDE_CODE_DISABLE_FILE_CHECKPOINTING in the environment, keeps it
	// off. Left false, it does not unset a
	// CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING the process inherits.
	EnableFileCheckpointing bool

	// IncludePartialMessages includes partial message events in stream.
	IncludePartialMessages bool

	// Continue continues the most recent conversation.
	Continue bool

	// Stderr is a callback for stderr output from the CLI.
	Stderr func(data string)

	// Transport, when non-nil, is used in place of the default subprocess
	// transport. Primarily for testing with mock transports; real users should
	// leave this unset.
	Transport Transport `json:"-"`

	// Verbose enables debug logging from the CLI.
	Verbose bool

	// NoSessionPersistence disables session persistence - sessions will not
	// be saved to disk and cannot be resumed. Useful for testing.
	NoSessionPersistence bool

	// ConfigDir overrides the Claude config directory.
	// By default, Claude uses ~/.claude (or ~/.config/claude).
	// Set this to isolate from user settings, hooks, and sessions.
	// The CLAUDE_CONFIG_DIR environment variable is set when this is specified.
	ConfigDir string

	// StrictMCPConfig, when true, only uses MCP servers from MCPServers
	// and explicitly passed agent definitions, ignoring all other MCP
	// configurations from settings files, plugins, and on-disk agent
	// frontmatter. Maps to the CLI --strict-mcp-config flag.
	StrictMCPConfig bool

	// SDKMcpServers are in-process MCP servers that run within the SDK.
	// Tool calls to these servers are routed through the control channel
	// rather than spawning separate processes.
	// Use WithMcpServer() to add servers.
	SDKMcpServers map[string]*McpServer

	// AskUserQuestionHandler handles questions from Claude synchronously.
	// When Claude invokes the AskUserQuestion tool, this handler is called
	// with the question set. Return answers or an error.
	// If nil, questions are routed to the Questions() iterator.
	AskUserQuestionHandler AskUserQuestionHandler

	// TaskStore is a custom task storage backend for the task list system.
	// If nil, the default FileTaskStore is used when TaskManager is accessed.
	TaskStore TaskStore

	// TaskListID is the shared task list identifier.
	// When set, CLAUDE_CODE_TASK_LIST_ID is passed to the CLI subprocess,
	// enabling multiple instances to share the same task list.
	// Tasks persist at ~/.claude/tasks/{TaskListID}/.
	TaskListID string
}

// SystemPromptConfig represents system prompt configuration.
type SystemPromptConfig struct {
	Type string // "preset"

	// Preset names the base prompt. "claude_code" is the only one, and it is
	// not sent on the wire: an initialize request that carries an append but
	// no systemPrompt is already unambiguous about wanting the built-in
	// prompt. The field is kept because the upstream option has it.
	Preset string

	// Append holds instructions added to the preset prompt. This is the only
	// part of the preset form that reaches the CLI.
	Append string
}

// SettingSource represents a filesystem settings source.
type SettingSource string

const (
	// SettingSourceUser loads global user settings (~/.claude/settings.json).
	SettingSourceUser SettingSource = "user"
	// SettingSourceProject loads shared project settings (.claude/settings.json).
	SettingSourceProject SettingSource = "project"
	// SettingSourceLocal loads local project settings (.claude/settings.local.json).
	SettingSourceLocal SettingSource = "local"
)

// Settings configures Claude Code settings supplied via --settings or
// --managed-settings.
type Settings struct {
	Schema              string `json:"$schema,omitempty"`
	APIKeyHelper        string `json:"apiKeyHelper,omitempty"`
	ProxyAuthHelper     string `json:"proxyAuthHelper,omitempty"`
	AWSCredentialExport string `json:"awsCredentialExport,omitempty"`
	AWSAuthRefresh      string `json:"awsAuthRefresh,omitempty"`
	GCPAuthRefresh      string `json:"gcpAuthRefresh,omitempty"`
	// CustomHeadersHelper is a command that prints a JSON object of HTTP
	// headers to add to model requests; from MDM or the managed settings
	// file it also adds them to sign-in, token refresh and settings requests
	// to a Claude apps gateway. It reruns in the background every 5 minutes
	// (CLAUDE_CODE_CUSTOM_HEADERS_HELPER_TTL_MS), and requests wait for a
	// fresh run just before a JWT it printed expires and after a 401 or 403.
	// Its headers override ANTHROPIC_CUSTOM_HEADERS, and a run that prints
	// Authorization, Host, x-api-key, If-* or anthropic-* headers fails.
	// Honored from managed and user settings only. A pointer because an
	// empty string is meaningful: in --settings it turns off one from user
	// settings (sdk.d.ts v0.3.346 L7981).
	CustomHeadersHelper *string `json:"customHeadersHelper,omitempty"`
	// PolicyHelper configures the admin-controlled policy executable invoked at startup to compute managed settings. Honored only from policy sources. Mirrors sdk.d.ts v0.3.150 L3993.
	PolicyHelper      *SettingsPolicyHelper   `json:"policyHelper,omitempty"`
	FileSuggestion    *SettingsFileSuggestion `json:"fileSuggestion,omitempty"`
	RespectGitignore  *bool                   `json:"respectGitignore,omitempty"`
	CleanupPeriodDays *int                    `json:"cleanupPeriodDays,omitempty"`
	// DesktopSessionCleanupPeriodDays bounds retention for transcripts a
	// desktop-host surface (Claude Desktop, Cowork) created or last wrote,
	// which are otherwise exempt from the CleanupPeriodDays sweep. Zero — the
	// default — means no ceiling, and is allowed here where it is not on
	// CleanupPeriodDays because this setting never disables writes, only
	// bounds an exemption from deletion.
	//
	// It is a hard cap, so it also bounds an active archive grace: a release
	// marker's grace window never keeps files past the ceiling. Setting it at
	// or below CleanupPeriodDays effectively removes the exemption, and the
	// effective retention is whichever period is longer. Ignored when
	// CleanupPeriodDays is managed by org policy (sdk.d.ts v0.3.251 L5600).
	DesktopSessionCleanupPeriodDays *int `json:"desktopSessionCleanupPeriodDays,omitempty"`
	// SyncClaudeAiSkills turns off syncing of the skills enabled on
	// claude.ai. Only false is honored: the feature is enabled server-side per
	// account, so setting true does not turn it on early. Not read from
	// project settings (.claude/settings.json), and only applies when signed
	// in with a Claude account.
	//
	// The effect of a false depends on which file carries it. In user or
	// managed settings it is destructive-ish: nothing more is downloaded,
	// previously synced skills under ~/.claude/skills/synced stop running and
	// are hidden from sessions started afterwards, and at the next launch they
	// move to ~/.claude/skills/.trash — deleted after CleanupPeriodDays, and
	// re-downloaded rather than restored if the setting is reverted. In
	// .claude/settings.local.json or --settings it is scoped and reversible:
	// downloads stop and synced skills are blocked and hidden for that
	// workspace or invocation only, with nothing moved (sdk.d.ts v0.3.241
	// L5392).
	SyncClaudeAiSkills *bool `json:"syncClaudeAiSkills,omitempty"`
	// SyncClaudeAiPlugins is the plugin twin of SyncClaudeAiSkills, with the
	// same only-false-is-honored rule and the same split between destructive
	// user/managed scope and reversible workspace scope. While on, synced
	// plugins load like ones installed locally, except that a locally
	// installed plugin of the same name wins, and they re-sync at each launch
	// rather than on a timer (sdk.d.ts v0.3.251 L5607).
	SyncClaudeAiPlugins        *bool                `json:"syncClaudeAiPlugins,omitempty"`
	SkillListingMaxDescChars   *int                 `json:"skillListingMaxDescChars,omitempty"`
	SkillListingBudgetFraction *float64             `json:"skillListingBudgetFraction,omitempty"`
	WSLInheritsWindowsSettings *bool                `json:"wslInheritsWindowsSettings,omitempty"`
	Env                        map[string]string    `json:"env,omitempty"`
	Attribution                *SettingsAttribution `json:"attribution,omitempty"`
	// AttributionProject names the claude.ai Project this session counts
	// toward in the organization's usage reports: the Project's ID, starting
	// with "claude_proj_" or (as of v0.3.319) "chan_", or the UUID of a
	// "claude_proj_" Project. Pointer so an explicit empty string, which names
	// none and stops lower-precedence files from naming one, reaches the
	// wire; the organization default still applies then. A Project is sent
	// only with a claude.ai login talking to the Anthropic API directly,
	// outside cloud sessions; CLAUDE_CODE_ATTRIBUTION_PROJECT wins over it.
	// Behind a Claude apps gateway that reports usage by group, name one of
	// the organization's groups instead, such as "payments";
	// CLAUDE_CODE_ATTRIBUTION_HEADER does not affect that (sdk.d.ts v0.3.330
	// L7567).
	AttributionProject *string `json:"attributionProject,omitempty"`
	// AttributionProjectPolicy is the organization's default for
	// AttributionProject. Honored only from managed settings.
	AttributionProjectPolicy *SettingsAttributionProjectPolicy `json:"attributionProjectPolicy,omitempty"`
	IncludeCoAuthoredBy      *bool                             `json:"includeCoAuthoredBy,omitempty"`
	IncludeGitInstructions   *bool                             `json:"includeGitInstructions,omitempty"`
	Permissions              *SettingsPermissions              `json:"permissions,omitempty"`
	Model                    string                            `json:"model,omitempty"`
	FallbackModel            []string                          `json:"fallbackModel,omitempty"`
	AvailableModels          []string                          `json:"availableModels,omitempty"`
	ModelOverrides           map[string]string                 `json:"modelOverrides,omitempty"`
	// ModelPicker curates the /model picker with an ordered list of rows,
	// independent of the built-in lineup and of Claude Code releases.
	// AvailableModels still filters these rows. Honored from managed,
	// --settings/SDK and user settings only — never from a project checkout —
	// and the highest-precedence source that defines it wins outright, with no
	// merging across sources (sdk.d.ts v0.3.263 L5921).
	ModelPicker *SettingsModelPicker `json:"modelPicker,omitempty"`
	// ModelPricing prices usage at the organization's contracted rates rather
	// than list price, moving every spend figure Claude Code reports — /cost,
	// the status line, ResultMessage.TotalCostUSD, --max-budget-usd and the
	// OpenTelemetry cost metric. They stay USD estimates, not an invoice, and
	// the per-Mtok labels in /model stay at list price.
	//
	// This is what drives ModelUsage.CostBasis to ModelCostBasisManaged, and
	// the model-switch hooks' pricing field to "configured". Honored only from
	// managed settings, or — when no managed source sets it — from a host
	// application that manages the model provider; ignored in user, project,
	// local and --settings sources (sdk.d.ts v0.3.263 L5951).
	ModelPricing               *SettingsModelPricing            `json:"modelPricing,omitempty"`
	EnableAllProjectMCPServers *bool                            `json:"enableAllProjectMcpServers,omitempty"`
	EnabledMCPJSONServers      []string                         `json:"enabledMcpjsonServers,omitempty"`
	DisabledMCPJSONServers     []string                         `json:"disabledMcpjsonServers,omitempty"`
	SkillOverrides             map[string]SettingsSkillOverride `json:"skillOverrides,omitempty"`
	AllowedMCPServers          []SettingsMCPServerMatcher       `json:"allowedMcpServers,omitempty"`
	DeniedMCPServers           []SettingsMCPServerMatcher       `json:"deniedMcpServers,omitempty"`
	Hooks                      map[string][]SettingsHookMatcher `json:"hooks,omitempty"`
	Worktree                   *SettingsWorktree                `json:"worktree,omitempty"`
	DisableAllHooks            *bool                            `json:"disableAllHooks,omitempty"`
	DisableSkillShellExecution *bool                            `json:"disableSkillShellExecution,omitempty"`
	// DisableReplyCheck turns off the check that re-prompts Claude (at most
	// four times a turn) when a Claude Tag turn on a self-hosted runner ends
	// without calling a reply tool, along with the service-requested
	// progress nudge and prompt reminder for such sessions, and stops
	// holding back Claude Code's built-in progress-update reminder. It is
	// not a hook, so DisableAllHooks does not touch it. Honored only from
	// managed settings, where an explicit false keeps the check on; has no
	// effect on sessions Anthropic hosts (sdk.d.ts v0.3.319 L7715).
	DisableReplyCheck *bool `json:"disableReplyCheck,omitempty"`
	// DisableWindowsBashCommandSplit, on Windows, keeps every Bash command in
	// a single argument to bash so endpoint security tools matching process
	// command lines see it whole. A command of about 7,000 characters or
	// more (fewer if full of quotes) may then reach bash cut short. Honored
	// only from managed settings (sdk.d.ts v0.3.319 L7755).
	DisableWindowsBashCommandSplit *bool  `json:"disableWindowsBashCommandSplit,omitempty"`
	DefaultShell                   string `json:"defaultShell,omitempty"`
	// BashEditDiffEnabled controls whether the Bash tool shows a diff of the
	// files a Bash command changed; PostToolUse Bash hooks then get the
	// changed-file list in tool_response. Defaults to off, except in auto
	// and bypassPermissions modes when the Bash tool handles file edits or
	// the model's configuration turns it on. A pointer keeps an explicit
	// false distinct from unset.
	//
	// Outside auto and bypassPermissions modes only user, flag or policy
	// settings can turn it on (sdk.d.ts v0.3.316 L7629).
	BashEditDiffEnabled *bool `json:"bashEditDiffEnabled,omitempty"`
	// BashOutputMaxChars caps how many characters of a successful Bash or
	// PowerShell command's output Claude receives inline (default 30000,
	// clamped to 4000-128000). Output past the cap is written to a file and
	// Claude receives a short preview plus the path. Setting this also
	// replaces BASH_MAX_OUTPUT_LENGTH, which on its own only sizes the
	// read-back window (sdk.d.ts v0.3.263 L6298).
	BashOutputMaxChars *int `json:"bashOutputMaxChars,omitempty"`
	// TaskOutputMaxChars is deprecated and no longer has any effect: the
	// TaskOutput tool was removed, so a background task's output is read with
	// the Read tool instead. The field is kept so existing settings keep
	// parsing (sdk.d.ts v0.3.278 L6870).
	TaskOutputMaxChars *int `json:"taskOutputMaxChars,omitempty"`
	// RespondToBashCommands controls whether Claude responds after an
	// input-box ! bash command runs. Set to false to add the command output to
	// context without a response. Default true. Mirrors sdk.d.ts v0.3.195 L5032.
	RespondToBashCommands           *bool            `json:"respondToBashCommands,omitempty"`
	AllowManagedHooksOnly           *bool            `json:"allowManagedHooksOnly,omitempty"`
	AllowedHTTPHookURLs             []string         `json:"allowedHttpHookUrls,omitempty"`
	HTTPHookAllowedEnvVars          []string         `json:"httpHookAllowedEnvVars,omitempty"`
	AllowManagedPermissionRulesOnly *bool            `json:"allowManagedPermissionRulesOnly,omitempty"`
	AllowManagedMCPServersOnly      *bool            `json:"allowManagedMcpServersOnly,omitempty"`
	StrictPluginOnlyCustomization   interface{}      `json:"strictPluginOnlyCustomization,omitempty"`
	StatusLine                      *SettingsCommand `json:"statusLine,omitempty"`
	PRURLTemplate                   string           `json:"prUrlTemplate,omitempty"`
	// SubagentStatusLine is a custom per-subagent status line shown in the
	// agent panel; the command receives the row context as JSON on stdin.
	//
	// Deprecated: still honored, but slated to stop working in a future
	// release. v0.3.325 documented it as having no effect; v0.3.326 walked
	// that back (sdk.d.ts v0.3.330 L8176).
	SubagentStatusLine *SettingsCommand `json:"subagentStatusLine,omitempty"`
	// EnabledPlugins maps plugin@marketplace ids to whether they are on.
	// Only true turns on a marketplace plugin: a list of versions is
	// accepted but, as of v0.3.325, leaves the plugin off (sdk.d.ts v0.3.325
	// L8050).
	EnabledPlugins map[string]interface{} `json:"enabledPlugins,omitempty"`
	// PrependPlugins lists managed plugins — plugin@marketplace ids that
	// managed EnabledPlugins sets true — whose hooks run first and outermost,
	// in the order given: the first id sees every event before any other
	// plugin and every result after it. Managed plugins from a local folder
	// or a remote marketplace that managed settings name, and listed in
	// neither this nor AppendPlugins, follow the listed ones. Then come user,
	// project and marketplace plugins; then AppendPlugins; then the built-ins
	// (sdk.d.ts v0.3.330 L8191).
	//
	// The bundled cc-plugin-sec-default@builtin seats itself outermost on a
	// machine with managed settings and for Team and Enterprise
	// organizations, unless this list is set, in which case list it where
	// it should sit or leave it out deliberately. Name it here as
	// sec-default@builtin, the id every release reads, while any machine in
	// the organization may run a release from before its rename. Any other
	// id that is not an enabled managed plugin is skipped; an id in both keys
	// is prepended.
	//
	// Honored only from managed settings, or from user settings on a machine
	// with none; ignored in project, local and --settings sources (sdk.d.ts
	// v0.3.270 L6789).
	PrependPlugins []string `json:"prependPlugins,omitempty"`
	// AppendPlugins is the mirror of PrependPlugins: managed plugins whose
	// hooks run last among plugins, innermost, in the order given. The last
	// id listed sits just above the built-in plugins and sees each event as
	// every other plugin left it. Same source restrictions (sdk.d.ts v0.3.270
	// L6793).
	AppendPlugins          []string                       `json:"appendPlugins,omitempty"`
	ExtraKnownMarketplaces map[string]SettingsMarketplace `json:"extraKnownMarketplaces,omitempty"`
	// StrictKnownMarketplaces and BlockedMarketplaces are the managed-settings
	// policy lists, and are the only place a github entry may use the
	// owner-wildcard form {"source":"github","repo":"owner/*"} to match every
	// repository under that owner. Everywhere else — marketplace add,
	// ExtraKnownMarketplaces, known_marketplaces.json — "repo" must name a
	// single repository, and a wildcard is taken literally and fails to clone
	// (sdk.d.ts v0.3.226 L5909, L6112).
	StrictKnownMarketplaces []SettingsMarketplaceSource `json:"strictKnownMarketplaces,omitempty"`
	BlockedMarketplaces     []SettingsMarketplaceSource `json:"blockedMarketplaces,omitempty"`
	// AdditionalMarketplaces is read exactly as if it were spelled
	// ExtraKnownMarketplaces. Setting both in one file makes this one lose: it
	// is ignored with a warning. Claude Code may also rewrite the key back to
	// extraKnownMarketplaces when it updates the file.
	//
	// Prefer ExtraKnownMarketplaces while older clients still share the same
	// settings: a client predating the alias ignores it outright. Mirrors
	// sdk.d.ts v0.3.241 L6152, which dropped the earlier claim that such a
	// client's settings sync re-uploads the file as declaring no
	// marketplaces.
	AdditionalMarketplaces map[string]SettingsMarketplace `json:"additionalMarketplaces,omitempty"`
	// AllowedMarketplaces is read exactly as if it were spelled
	// StrictKnownMarketplaces, and like it is honored only from managed
	// settings. Setting both in one file makes this one lose: it is ignored
	// with a warning. Keep using StrictKnownMarketplaces when the allowlist
	// must also bind clients that predate the alias, since they ignore this
	// spelling and would run unrestricted. Mirrors sdk.d.ts v0.3.233 L6468.
	AllowedMarketplaces []SettingsMarketplaceSource `json:"allowedMarketplaces,omitempty"`
	// DisableSideloadFlags, when true and set in managed settings, rejects the
	// --plugin-dir, --plugin-dir-no-mcp, --plugin-url, --agents, and non-sdk
	// --mcp-config CLI flags, and plugins sent in the initialize request, at
	// startup, closing the CLI-flag bypass of strictKnownMarketplaces. Since
	// CLI 2.1.331 the refusal carries StartupFailureSideloadFlagsDisabled. Honored only from managed settings. Mirrors sdk.d.ts v0.3.195
	// L5712.
	DisableSideloadFlags *bool `json:"disableSideloadFlags,omitempty"`
	// DisableCommandPluginSources gates the "command" plugin source, whose
	// plugin directory is produced by running a marketplace-declared command on
	// this machine (see SettingsMarketplaceSourceCommand). True means
	// command-sourced plugins are never installed, updated, or re-resolved, so
	// the command never runs; false allows them explicitly. Left nil it follows
	// AllowManagedHooksOnly, on the reasoning that an org restricting hook
	// execution to managed settings wants arbitrary plugin-resolution commands
	// off too. Honored only from managed settings. Mirrors sdk.d.ts v0.3.233
	// L6898.
	DisableCommandPluginSources *bool `json:"disableCommandPluginSources,omitempty"`
	// PluginSuggestionMarketplaces names managed marketplaces whose plugins may surface as contextual install suggestions. Honored only from managed settings. Mirrors sdk.d.ts v0.3.168 L5242.
	PluginSuggestionMarketplaces []string `json:"pluginSuggestionMarketplaces,omitempty"`
	// PluginRedirects moves users from one plugin id to another:
	// {"<plugin>@<old-marketplace>": "<plugin>@<new-marketplace>"}. A user
	// who enabled (or turned off) the old id is treated as having done so to
	// the new one once the new marketplace is registered from the source
	// managed settings declare in extraKnownMarketplaces (or is an official
	// one), is allowed, and lists the plugin. Set the new id in managed
	// enabledPlugins too, redirect a plugin together with its dependencies
	// and the plugins that depend on it (a dependent left on the old id
	// fails to load), and write the final id: an entry whose target is itself redirected is
	// ignored. Ids in managed prependPlugins or appendPlugins are not
	// redirected. Honored only from managed settings; ignored in user,
	// project and local settings and in --managed-settings (sdk.d.ts
	// v0.3.353 L10223).
	PluginRedirects map[string]string `json:"pluginRedirects,omitempty"`
	// ForceLoginMethod pins the login flow: "claudeai" for a Claude subscription (individual, Team, or Enterprise plans), "console" for Console billing, "gateway" for the Cloud gateway OIDC device flow (the "gateway" variant was added in v0.3.168). Mirrors sdk.d.ts v0.3.325 L9335.
	ForceLoginMethod string `json:"forceLoginMethod,omitempty"`
	// ForceLoginGatewayURL is the Cloud gateway URL to pre-fill during
	// login, and only means anything alongside ForceLoginMethod "gateway".
	// Honored from admin-controlled managed settings (MDM,
	// managed-settings.json, policy helper) and, on a machine with none of
	// those, from the user's own user settings. Ignored in project, local,
	// flag (--settings) and remote-delivered settings. Since v0.3.296 it no
	// longer auto-connects, only pre-fills (sdk.d.ts v0.3.296 L8681).
	// GatewayInternalNetworks lists the IPv4 CIDR blocks your Cloud gateway
	// sits in — at most 4, each /8 to /32, non-overlapping: the public block
	// an organization numbers its internal network from, which is what lets
	// /login reach a gateway there. A block must lie entirely outside private
	// space, where /login accepts a gateway without this key at all.
	//
	// /login accepts a gateway inside a listed block only over a direct
	// connection, and only when this machine's own address on that connection
	// is inside the same block — so login must happen from a machine whose
	// address is in the block, not through a proxy, VPN pool, container or
	// NAT segment outside it. That is a bar against a copied settings file,
	// not proof of location.
	//
	// Honored only from admin-controlled managed settings (MDM,
	// managed-settings.json, policy helper); ignored in user, project and
	// remote-delivered settings (sdk.d.ts v0.3.270 L7992).
	GatewayInternalNetworks []string    `json:"gatewayInternalNetworks,omitempty"`
	ForceLoginGatewayURL    string      `json:"forceLoginGatewayUrl,omitempty"`
	ForceLoginOrgUUID       interface{} `json:"forceLoginOrgUUID,omitempty"`
	// InferenceIdpOidc is the identity provider people sign in to, with
	// /login or claude auth login, for the gateway ANTHROPIC_BASE_URL names
	// in the same managed settings' env. Its token is then the only
	// credential sent there. Takes the value of Claude Desktop's
	// inferenceIdpOidc: clientId, issuer (or authorizationUrl and tokenUrl),
	// and optional scopes, bearerTokenType ("id_token" by default, or
	// "access_token"), appendOfflineAccess, resource, redirectHost and
	// redirectPort. The provider must allow
	// http://127.0.0.1:<port>/gateway-sign-in/callback; the port changes at
	// each sign-in unless redirectPort pins it. Kept as a raw map since the
	// d.ts leaves it open. Honored only from MDM or managed-settings.json
	// (sdk.d.ts v0.3.353 L10241).
	InferenceIdpOidc map[string]interface{} `json:"inferenceIdpOidc,omitempty"`
	// AllowNestedModelAccessUnderForceLogin, on self-hosted runner hosts
	// only, lets a Claude Code started by a runner session's command use the
	// runner's model access (--nested-model-access) when ForceLoginOrgUUID or
	// forceLoginMethod is set: it asks the runner which organization the
	// session owner belongs to and stops if the pin does not permit it or
	// the runner does not answer. Without it such a process stays signed
	// out. Any program on the machine can pose as the runner, so with this
	// set the pin is no longer a security boundary: set it on runner hosts
	// only, never in a profile that reaches people's own computers. Honored
	// only from the machine's own administrator sources (MDM, the managed
	// settings file, a policy helper they name); ignored in server-managed,
	// user, project, local and --settings sources (sdk.d.ts v0.3.327, L9492
	// in v0.3.330).
	AllowNestedModelAccessUnderForceLogin *bool `json:"allowNestedModelAccessUnderForceLogin,omitempty"`
	// AllowedProviders lists the API providers Claude Code may use on this
	// machine; a session on any other is refused at startup, at login, and
	// on its next API contact. Nil allows every provider, while an empty
	// non-nil slice allows none, hence omitzero rather than omitempty. Only
	// a list in managed-settings.json or MDM is enforcement on the machine;
	// one set only server-side reaches only sessions that fetch it (sdk.d.ts
	// v0.3.290 L8610).
	AllowedProviders           []AllowedProvider            `json:"allowedProviders,omitzero"`
	ForceRemoteSettingsRefresh *bool                        `json:"forceRemoteSettingsRefresh,omitempty"`
	OtelHeadersHelper          string                       `json:"otelHeadersHelper,omitempty"`
	OutputStyle                string                       `json:"outputStyle,omitempty"`
	ViewMode                   string                       `json:"viewMode,omitempty"`
	Language                   string                       `json:"language,omitempty"`
	SkipWebFetchPreflight      *bool                        `json:"skipWebFetchPreflight,omitempty"`
	Sandbox                    *SettingsSandbox             `json:"sandbox,omitempty"`
	FeedbackSurveyRate         *float64                     `json:"feedbackSurveyRate,omitempty"`
	SpinnerTipsEnabled         *bool                        `json:"spinnerTipsEnabled,omitempty"`
	SpinnerVerbs               *SettingsSpinnerVerbs        `json:"spinnerVerbs,omitempty"`
	SpinnerTipsOverride        *SettingsSpinnerTipsOverride `json:"spinnerTipsOverride,omitempty"`
	SyntaxHighlightingDisabled *bool                        `json:"syntaxHighlightingDisabled,omitempty"`
	// MaxProseWidth caps, in terminal columns, the width of prose in
	// Claude's responses; tables and code blocks keep the full width, and
	// only the display wraps. Minimum 40; unset uses the full terminal
	// width (sdk.d.ts v0.3.290 L8917).
	MaxProseWidth           *int  `json:"maxProseWidth,omitempty"`
	TerminalTitleFromRename *bool `json:"terminalTitleFromRename,omitempty"`
	// PromptCacheTTL is the prompt-cache lifetime for the main conversation —
	// interactive, -p and SDK turns, plus the helpers running inline with
	// them. Empty means automatic: one hour on a Claude subscription within
	// its usage limits, five minutes on an API key, Bedrock, Vertex or
	// Foundry. A one-hour cache is billed at a higher write rate in exchange
	// for staying warm across longer breaks. CLAUDE_CODE_PROMPT_CACHE_TTL
	// takes precedence over this (sdk.d.ts v0.3.251 L7679).
	PromptCacheTTL CacheTTL `json:"promptCacheTtl,omitempty"`
	// SubagentPromptCacheTTL is the same for everything outside the main
	// conversation: subagents, workflows, background and helper requests.
	// Empty means automatic, which is five minutes unless
	// ENABLE_PROMPT_CACHING_1H=1. CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL takes
	// precedence (sdk.d.ts v0.3.251 L7683).
	SubagentPromptCacheTTL CacheTTL    `json:"subagentPromptCacheTtl,omitempty"`
	AlwaysThinkingEnabled  *bool       `json:"alwaysThinkingEnabled,omitempty"`
	EffortLevel            EffortLevel `json:"effortLevel,omitempty"`
	// MaxEffortLevel caps effort: anything above it — an /effort or /model
	// pick, --effort, CLAUDE_CODE_EFFORT_LEVEL, a model default — is clamped
	// down, on every provider including Bedrock, Vertex and Foundry. It
	// combines with an organization's per-model cap by taking the lower of
	// the two, and across settings files the lowest value wins.
	// SettingsModel.MaxEffortLevel replaces it per model.
	//
	// Unlike the sibling EffortLevel, "max" IS a member here: listing it is
	// how you decline to cap.
	//
	// Enforced client-side, so an effort supplied through
	// CLAUDE_CODE_EXTRA_BODY is not clamped (sdk.d.ts v0.3.270 L8329).
	MaxEffortLevel EffortLevel `json:"maxEffortLevel,omitempty"`
	// LockedEffortLevel is an effort level people cannot change: it applies
	// instead of /effort, --effort, CLAUDE_CODE_EFFORT_LEVEL, EffortLevel and
	// the effort of skills and agents. A lower MaxEffortLevel in managed
	// settings or --settings still applies, and a model without the level
	// runs at the nearest one it has. "max" is not a member. Read from
	// managed settings only, and CLAUDE_CODE_EXTRA_BODY is not covered
	// (sdk.d.ts v0.3.346 L10404).
	LockedEffortLevel EffortLevel `json:"lockedEffortLevel,omitempty"`
	// ModelSettings holds per-model settings keyed by canonical model name —
	// the per-model twin of EffortLevel above. Note the ceiling differs: a
	// persisted per-model effort tops out at "xhigh", where the init message's
	// applied effort also admits "max" (sdk.d.ts v0.3.241 L7415).
	ModelSettings map[string]SettingsModel `json:"modelSettings,omitempty"`
	// Spellcheck underlines misspelled words in the prompt input as you type,
	// using an installed aspell, hunspell or ispell. Read from user, flag and
	// managed settings only — the whole block from the highest-precedence of
	// those applies, and it is ignored in .claude/settings.json and
	// .claude/settings.local.json (sdk.d.ts v0.3.241 L7381).
	Spellcheck *SettingsSpellcheck `json:"spellcheck,omitempty"`
	// Ultracode enables standing dynamic-workflow orchestration for the
	// session at any effort level (it no longer implies xhigh), typically via
	// --settings or apply_flag_settings. Requires workflows to be enabled and
	// a model that supports ultracode (sdk.d.ts v0.3.290 L8987).
	Ultracode         *bool  `json:"ultracode,omitempty"`
	AutoCompactWindow *int   `json:"autoCompactWindow,omitempty"`
	AdvisorModel      string `json:"advisorModel,omitempty"`
	// FastMode enables fast mode when true. On Vertex a saved value is
	// ignored; use /fast each session (sdk.d.ts v0.3.325 L9756).
	FastMode                     *bool `json:"fastMode,omitempty"`
	FastModePerSessionOptIn      *bool `json:"fastModePerSessionOptIn,omitempty"`
	PromptSuggestionEnabled      *bool `json:"promptSuggestionEnabled,omitempty"`
	ShowClearContextOnPlanAccept *bool `json:"showClearContextOnPlanAccept,omitempty"`
	// AskUserQuestionTimeout is the idle time ("60s", "5m", "10m" or
	// "never") before Claude's questions in the terminal auto-continue with
	// any answers selected so far. Unset, the terminal does not
	// auto-continue, but unset is not "never": the Claude desktop and web
	// apps show the questions in their own interface and may move on from
	// unanswered ones after a wait of their own, telling Claude nobody
	// answered. Only "never" stops them, in sessions that read this setting.
	// Ignored in a project's settings files (sdk.d.ts v0.3.325 L9778).
	AskUserQuestionTimeout string `json:"askUserQuestionTimeout,omitempty"`
	// DialogExpiry caps how long a permission or user dialog forwarded to a
	// remote client stays parked awaiting an answer, and how long a HELD
	// cross-session message awaits approval, before either resolves to its safe
	// no-action default (cancelled / dropped-with-denial). "60s", "5m", "10m",
	// or "never" to disable the deadline; defaults to 5m, matching the
	// long-standing remote-dialog deadline. Local-only permission prompts are
	// unaffected. CLAUDE_CODE_USER_DIALOG_TIMEOUT_MS overrides it. Read from
	// trusted sources only, never a checked-in repo settings file (sdk.d.ts
	// v0.3.226 L6654).
	DialogExpiry string `json:"dialogExpiry,omitempty"`

	Agent                string                          `json:"agent,omitempty"`
	CompanyAnnouncements []string                        `json:"companyAnnouncements,omitempty"`
	PluginConfigs        map[string]SettingsPluginConfig `json:"pluginConfigs,omitempty"`
	Remote               *SettingsRemote                 `json:"remote,omitempty"`
	AutoUpdatesChannel   string                          `json:"autoUpdatesChannel,omitempty"`
	MinimumVersion       string                          `json:"minimumVersion,omitempty"`
	// RequiredMinimumVersion prevents startup below the managed minimum version. Honored only from managed (policy) settings. Mirrors sdk.d.ts v0.3.168 L5488.
	RequiredMinimumVersion string `json:"requiredMinimumVersion,omitempty"`
	// RequiredMaximumVersion prevents startup above the managed maximum version. Honored only from managed (policy) settings. Mirrors sdk.d.ts v0.3.168 L5492.
	RequiredMaximumVersion string `json:"requiredMaximumVersion,omitempty"`
	// DownloadsMirrorURL is the Anthropic-run mirror native installs download
	// Claude Code releases from (claude install, claude update and
	// auto-updates) instead of https://downloads.claude.ai. It must be exactly
	// https://claude.fedstart.com/claude-downloads (Claude for Government);
	// any other value stops installs and updates with an error. With it set,
	// CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC no longer turns auto-updates
	// off. Read only from managed (policy) settings (sdk.d.ts v0.3.332
	// L10110).
	DownloadsMirrorURL    string                  `json:"downloadsMirrorUrl,omitempty"`
	PlansDirectory        string                  `json:"plansDirectory,omitempty"`
	TUI                   string                  `json:"tui,omitempty"`
	Voice                 *SettingsVoice          `json:"voice,omitempty"`
	ChannelsEnabled       *bool                   `json:"channelsEnabled,omitempty"`
	AllowedChannelPlugins []SettingsChannelPlugin `json:"allowedChannelPlugins,omitempty"`
	PrefersReducedMotion  *bool                   `json:"prefersReducedMotion,omitempty"`
	// TimeFormat is the clock format for times shown in the UI. It is a
	// preset or a strftime pattern, not a closed enum: any value containing
	// "%" is taken as a pattern (other unrecognized values read as
	// TimeFormatAuto), so modeling it as an enum would make patterns
	// unrepresentable. A pattern replaces the time everywhere and message
	// timestamps then show only the pattern, so include %Y-%m-%d if the date
	// matters (sdk.d.ts v0.3.263 L8076).
	TimeFormat SettingsTimeFormat `json:"timeFormat,omitempty"`
	// TimeZone is the IANA time zone for times shown in the UI, e.g. "UTC"
	// or "Europe/Dublin". Defaults to the system time zone, which an
	// unknown name also falls back to (sdk.d.ts v0.3.263 L8080).
	TimeZone                          string              `json:"timeZone,omitempty"`
	AutoMemoryEnabled                 *bool               `json:"autoMemoryEnabled,omitempty"`
	AutoMemoryDirectory               string              `json:"autoMemoryDirectory,omitempty"`
	AutoDreamEnabled                  *bool               `json:"autoDreamEnabled,omitempty"`
	ShowThinkingSummaries             *bool               `json:"showThinkingSummaries,omitempty"`
	SkipDangerousModePermissionPrompt *bool               `json:"skipDangerousModePermissionPrompt,omitempty"`
	DisableAutoMode                   string              `json:"disableAutoMode,omitempty"`
	SSHConfigs                        []SettingsSSHConfig `json:"sshConfigs,omitempty"`
	// SSHHostCommands lists Claude Desktop SSH connections whose host comes
	// from running a command. Upstream types it as unknown[]: Desktop reads
	// it from user and machine-managed settings, and Claude Code itself
	// ignores it (sdk.d.ts v0.3.310 L9527).
	SSHHostCommands []interface{} `json:"sshHostCommands,omitempty"`
	// ClaudeMD is CLAUDE.md-style instructions injected as organization-managed memory. Honored only from managed / policy settings. Mirrors sdk.d.ts v0.3.150 L5343.
	ClaudeMD           string   `json:"claudeMd,omitempty"`
	ClaudeMDExcludes   []string `json:"claudeMdExcludes,omitempty"`
	PluginTrustMessage string   `json:"pluginTrustMessage,omitempty"`
	Theme              string   `json:"theme,omitempty"`
	EditorMode         string   `json:"editorMode,omitempty"`
	// KeybindingFlavor selects which conventions the prompt's word-editing
	// keys follow. Empty string leaves the CLI default (KeybindingFlavorClassic)
	// in place (sdk.d.ts v0.3.241 L7640).
	KeybindingFlavor KeybindingFlavor `json:"keybindingFlavor,omitempty"`
	// VimInsertModeRemaps holds vim INSERT-mode key-sequence remaps, e.g.
	// {"jj": "<Esc>"}. Each key is exactly two printable characters typed in
	// sequence; "<Esc>" (return to NORMAL mode) is the only supported target.
	// Applies when EditorMode is "vim" (sdk.d.ts v0.3.215).
	VimInsertModeRemaps   map[string]interface{} `json:"vimInsertModeRemaps,omitempty"`
	Verbose               *bool                  `json:"verbose,omitempty"`
	PreferredNotifChannel string                 `json:"preferredNotifChannel,omitempty"`
	AutoCompactEnabled    *bool                  `json:"autoCompactEnabled,omitempty"`
	// PrecomputeCompactionEnabled precomputes the compaction summary in the
	// background before it is needed. Only applies when auto-compact is on.
	// Mirrors sdk.d.ts v0.3.220 L6545.
	PrecomputeCompactionEnabled *bool `json:"precomputeCompactionEnabled,omitempty"`
	// IdleCompaction set to false stops Claude Code from compacting a long
	// conversation while the session is idle. Defaults to true (sdk.d.ts
	// v0.3.316 L9645).
	IdleCompaction *bool `json:"idleCompaction,omitempty"`
	// SwitchModelsOnFlag switches models automatically when safety measures flag a message. Mirrors sdk.d.ts v0.3.168 L5620.
	SwitchModelsOnFlag *bool `json:"switchModelsOnFlag,omitempty"`
	// AutoContinueAtUsageLimit waits for a claude.ai usage limit to reset and
	// continues the task automatically when one stops the session. When off,
	// the limit dialog offers the wait as a choice instead (sdk.d.ts v0.3.241
	// L7670).
	AutoContinueAtUsageLimit *bool `json:"autoContinueAtUsageLimit,omitempty"`
	AutoScrollEnabled        *bool `json:"autoScrollEnabled,omitempty"`
	// FileCheckpointingEnabled snapshots files before edits so /rewind can
	// restore them. In a session an SDK starts, only an administrator's
	// managed false applies: Options.EnableFileCheckpointing decides
	// otherwise (sdk.d.ts v0.3.332 L10291).
	FileCheckpointingEnabled   *bool `json:"fileCheckpointingEnabled,omitempty"`
	ShowTurnDuration           *bool `json:"showTurnDuration,omitempty"`
	ShowMessageTimestamps      *bool `json:"showMessageTimestamps,omitempty"`
	TerminalProgressBarEnabled *bool `json:"terminalProgressBarEnabled,omitempty"`
	TodoFeatureEnabled         *bool `json:"todoFeatureEnabled,omitempty"`
	// WorkflowSizeGuideline is the advisory size guideline for the dynamic
	// workflows Claude writes: "small" (<5 agents), "medium" (<10), "large"
	// (<50), or "unrestricted" (no guideline). Unset defaults to "medium", or
	// "small" on Pro plans. A value here takes precedence over the /config
	// choice (sdk.d.ts v0.3.278 L6849; "medium" was <15 before v0.3.278).
	WorkflowSizeGuideline string `json:"workflowSizeGuideline,omitempty"`
	// EmojiCompletionEnabled toggles the :emoji: shortcode typeahead (the
	// suggestion popup and :name: inline replacement). Enabled when absent or
	// true. Mirrors sdk.d.ts v0.3.220 L6342.
	EmojiCompletionEnabled *bool `json:"emojiCompletionEnabled,omitempty"`
	// VoiceEnabled enables voice mode (hold-to-talk dictation). Mirrors
	// sdk.d.ts v0.3.220 L6612.
	VoiceEnabled *bool `json:"voiceEnabled,omitempty"`
	// TeammateMode controls how spawned teammates execute: "auto", "tmux",
	// "iterm2", or "in-process" ("iterm2" added in sdk.d.ts v0.3.195 L6162).
	TeammateMode            string `json:"teammateMode,omitempty"`
	RemoteControlAtStartup  *bool  `json:"remoteControlAtStartup,omitempty"`
	AutoUploadSessions      *bool  `json:"autoUploadSessions,omitempty"`
	InputNeededNotifEnabled *bool  `json:"inputNeededNotifEnabled,omitempty"`
	AgentPushNotifEnabled   *bool  `json:"agentPushNotifEnabled,omitempty"`

	// SkipAutoPermissionPrompt records that the user accepted the auto mode
	// opt-in dialog (sdk.d.ts v0.3.316 L9718).
	SkipAutoPermissionPrompt *bool `json:"skipAutoPermissionPrompt,omitempty"`
	// UseAutoModeDuringPlan makes plan mode use auto mode semantics when
	// auto mode is available. Defaults to true, so a pointer is needed to
	// turn it off (sdk.d.ts v0.3.316 L9722).
	UseAutoModeDuringPlan *bool `json:"useAutoModeDuringPlan,omitempty"`
	// AutoMode customizes the auto mode classifier prompt (sdk.d.ts
	// v0.3.316 L9726).
	AutoMode *SettingsAutoMode `json:"autoMode,omitempty"`

	// Managed-org / policy tier additions (sdk.d.ts v0.3.150).
	// DisableAgentView disables the agent view. Typically set in managed settings. Mirrors sdk.d.ts v0.3.150 L4375.
	DisableAgentView *bool `json:"disableAgentView,omitempty"`
	// DisableRemoteControl disables Remote Control. Typically set in managed settings. Mirrors sdk.d.ts v0.3.150 L4379.
	DisableRemoteControl *bool `json:"disableRemoteControl,omitempty"`
	// DisableWorkflows disables the Workflows feature, also via CLAUDE_CODE_DISABLE_WORKFLOWS. Mirrors sdk.d.ts v0.3.168 L4573.
	DisableWorkflows *bool `json:"disableWorkflows,omitempty"`
	// EnableWorkflows enables or disables Workflows for this user. Unset leaves the plan default. Mirrors sdk.d.ts v0.3.168 L4577.
	EnableWorkflows *bool `json:"enableWorkflows,omitempty"`
	// WorkflowKeywordTriggerEnabled enables the "ultracode" keyword trigger for the Workflow tool. Mirrors sdk.d.ts v0.3.168 L4582.
	WorkflowKeywordTriggerEnabled *bool `json:"workflowKeywordTriggerEnabled,omitempty"`
	// DesktopMCPServersListScope, for the Claude desktop app only, says where
	// AllowedMCPServers and DeniedMCPServers govern servers added in the app:
	// "code" (default) applies the allow list in local Code tab sessions and
	// the Artifact pane; "all" does the same and also applies both lists to
	// servers in the app's config file, in every tab and when the app sends
	// them to an SSH host; "off" stops the allow list governing them.
	// DeniedMCPServers applies in local Code tab sessions and the Artifact
	// pane under every value. Servers the app sends to SSH hosts are governed
	// by these lists, and by StrictPluginOnlyCustomization for MCP, only
	// under "all", and not by older versions of the app. Any other value
	// counts as "all", and where sources merge "off" counts as "all". Read
	// only from managed settings. The CLI reads nothing from it, but set
	// alone in a higher managed source it makes that source lead and the
	// ones beneath it are skipped, so write it only beside the list it
	// scopes (sdk.d.ts v0.3.332 L8241).
	DesktopMCPServersListScope string `json:"desktopMcpServersListScope,omitempty"`
	// AllowAllClaudeAiMcps lets claude.ai cloud MCP connectors load alongside managed-mcp.json. Mirrors sdk.d.ts v0.3.150 L4411.
	AllowAllClaudeAiMcps *bool `json:"allowAllClaudeAiMcps,omitempty"`
	// AllowClaudeInChromeWithManagedMcp lets the built-in Claude in Chrome
	// MCP server run alongside managed-mcp.json instead of being blocked by
	// its exclusive-control lockdown. deniedMcpServers and the
	// organization's Claude in Chrome setting still block it. Honored only
	// from device managed settings (sdk.d.ts v0.3.290 L7280).
	AllowClaudeInChromeWithManagedMcp *bool `json:"allowClaudeInChromeWithManagedMcp,omitempty"`
	// ManagedMCPServers are MCP servers the organization provides to every
	// user, keyed by server name, each value carrying the .mcp.json entry
	// shape. Only "http" and "sse" servers are accepted: nothing that names a
	// program to run, and no ${VAR} references. Honored from managed settings
	// only — users cannot remove them, and unlike servers users add they need
	// no AllowedMCPServers entry, though DeniedMCPServers still applies,
	// except an entry found only in a project's .claude/settings.json or
	// settings.local.json (sdk.d.ts v0.3.330 L7775). Not read in Claude
	// Desktop's Code tab on a third-party deployment or in Cowork sessions,
	// where Claude Desktop supplies and locks the session's MCP servers
	// itself.
	//
	// The value stays an untyped object because upstream types it that way;
	// narrowing it here would reject entry shapes the CLI accepts
	// (sdk.d.ts v0.3.263 L5991).
	ManagedMCPServers map[string]map[string]interface{} `json:"managedMcpServers,omitempty"`
	// ParentSettingsBehavior controls whether the SDK parent tier layers under the admin tier. Mirrors sdk.d.ts v0.3.150 L5019.
	ParentSettingsBehavior string `json:"parentSettingsBehavior,omitempty"`
	// ManagedSourcesBehavior controls how the managed settings sources
	// compose. "first-wins" (the default) uses the highest-priority source
	// present — server-managed, then MDM, then managed-settings.json — as the
	// managed tier alone. "merge" deep-merges every present source at that
	// fixed precedence: scalars take the highest source's value and arrays
	// union.
	//
	// Several groups opt out of the union. The restriction allowlists
	// (fallbackModel, allowedMcpServers, availableModels,
	// strictKnownMarketplaces, allowedChannelPlugins) are owned whole by the
	// highest source that sets one, as are sandbox.credentials.awsPairs and
	// sandbox.ripgrep; the auth pins (forceLoginOrgUUID, forceLoginMethod,
	// forceLoginGatewayUrl) come from the highest source only — merging any
	// of these would let a lower source widen a restriction.
	// ManagedMCPServers unions by server name, but a name set by two sources
	// takes the higher source's entry whole rather than merging the two.
	//
	// Honored only from the highest-priority source present. Enable it only
	// when every lower source is admin-controlled, since under "merge" they
	// start contributing entries such as permissions.allow. HKCU and
	// --managed-settings never take part (sdk.d.ts v0.3.251 L7367).
	ManagedSourcesBehavior string `json:"managedSourcesBehavior,omitempty"`
	// IsolatePeerMachines requires approval before SendMessage can reach peer sessions on other machines. Mirrors sdk.d.ts v0.3.150 L5407.
	IsolatePeerMachines *bool `json:"isolatePeerMachines,omitempty"`
	// DaemonColdStart controls daemon behavior when no background service is running. Mirrors sdk.d.ts v0.3.150 L5411.
	DaemonColdStart string `json:"daemonColdStart,omitempty"`
	// CrossSessionInbound governs inbound cross-session peer messages
	// (SendMessage from the user's other sessions): "accept" delivers them,
	// "hold" parks them for review without letting Claude act, "refuse" opts
	// this session out. An explicit value always wins. Unset means mode parity:
	// a message auto-delivers only when the sending session's permission-mode
	// class matches this one (bypass<->bypass or prompting<->prompting), a
	// mismatched sender is held for approval, and a sender that asserts no
	// class is held only while this session bypasses permission prompts
	// (sdk.d.ts v0.3.226 L6899).
	CrossSessionInbound string `json:"crossSessionInbound,omitempty"`
	// DisableDeepLinkRegistration prevents claude-cli:// protocol handler registration when set to "disable". Mirrors sdk.d.ts v0.3.150 L5427.
	DisableDeepLinkRegistration string `json:"disableDeepLinkRegistration,omitempty"`
	// DefaultView controls the default transcript view. Mirrors sdk.d.ts v0.3.150 L5431.
	DefaultView string `json:"defaultView,omitempty"`
	// EnforceAvailableModels restricts model selection to AvailableModels,
	// the Default selection included: a default outside the list resolves
	// to the model it replaced as default if that is allowed, else to the
	// first allowed entry. No effect with AvailableModels unset or empty
	// (sdk.d.ts v0.3.358 L8674).
	EnforceAvailableModels *bool `json:"enforceAvailableModels,omitempty"`
	// AvailableModelsMatch picks how AvailableModels entries match model
	// IDs. Prefix (the default) lets an entry also allow any ID extending it,
	// so "claude-opus-5" allows "claude-opus-5-5"; exact stops a model ID
	// entry from allowing other versions, and with a non-empty list also
	// confines the Default option to listed models, refusing to start if
	// none is usable. Read from managed settings only (sdk.d.ts v0.3.290
	// L6849).
	AvailableModelsMatch AvailableModelsMatch `json:"availableModelsMatch,omitempty"`
	// DeniedModels are models users cannot select even when AvailableModels
	// allows them. A family alias blocks the family; a model ID blocks that
	// version in every spelling (dates, -fast and provider prefixes are
	// ignored), and an ID with no minor version also blocks later minors.
	// The Default option steps down past a blocked model, and Claude Code
	// refuses to start when nothing allowed is left. Read from managed
	// settings only (sdk.d.ts v0.3.290 L6853).
	DeniedModels []string `json:"deniedModels,omitempty"`
	// DisableBundledSkills removes the skills and workflows that ship with Claude Code: bundled skills/workflows are removed entirely and built-in slash commands stay typable but hidden from the model. Plugins, .claude/skills/, and .claude/commands/ are unaffected. Equivalent to CLAUDE_CODE_DISABLE_BUNDLED_SKILLS=1. Mirrors sdk.d.ts v0.3.177 L4636.
	DisableBundledSkills *bool `json:"disableBundledSkills,omitempty"`
	// DisableArtifact disables the artifact view. Mirrors sdk.d.ts v0.3.177 L4905.
	DisableArtifact *bool `json:"disableArtifact,omitempty"`
	// EnableArtifact enables or disables the Artifact tool for this user.
	// Unset defaults to enabled once the feature is available. Mirrors
	// sdk.d.ts v0.3.201.
	EnableArtifact *bool `json:"enableArtifact,omitempty"`
	// FooterLinksRegexes adds clickable footer badges when a regex matches turn output. Read from user, flag, and managed settings only. At most 5 badges render. Mirrors sdk.d.ts v0.3.177 L4973.
	FooterLinksRegexes []SettingsFooterLinkRegex `json:"footerLinksRegexes,omitempty"`
	// WheelScrollAccelerationEnabled enables mouse-wheel scroll acceleration. Mirrors sdk.d.ts v0.3.177 L5988.
	WheelScrollAccelerationEnabled *bool `json:"wheelScrollAccelerationEnabled,omitempty"`
	// DisableClaudeAiConnectors, when true in any settings source, keeps claude.ai MCP cloud connectors from being auto-fetched or connected, and a claudeai-proxy server passed explicitly (via --mcp-config or WithMcpServers) does not connect either. Where a managed or served source sets it, the connectors the desktop app's Code tab hands a session do not connect either, from the app version that shows them as off. Any-source-true wins: a project can opt out, but a project-level false cannot override a user-level true. Mirrors sdk.d.ts v0.3.325 L7610.
	DisableClaudeAiConnectors *bool `json:"disableClaudeAiConnectors,omitempty"`
	// ProcessWrapper is the corporate launcher argv prefix for the
	// background-agent supervisor, the sessions and workers it hosts, and the
	// other covered background processes. Equivalent to the
	// CLAUDE_CODE_PROCESS_WRAPPER environment variable, which takes precedence
	// when set. Honored from managed settings, a --settings/SDK-supplied
	// settings file, and user settings, in that precedence order; project and
	// local settings are ignored (sdk.d.ts v0.3.215).
	ProcessWrapper string `json:"processWrapper,omitempty"`
	// FeedbackDrafts once controlled the model-drafted feedback tool.
	//
	// Deprecated: Claude no longer drafts feedback; the CLI still loads
	// settings that hold it (sdk.d.ts v0.3.353 L10709).
	FeedbackDrafts string `json:"feedbackDrafts,omitempty"`
}

// SettingsFooterLinkRegex is a footer-badge rule: when Pattern matches turn
// output, a badge linking to URL (with {name} placeholders filled from named
// regex capture groups) is rendered. Type is the config variant — this client
// understands "regex"; entries with other variants are preserved but skipped
// at runtime.
type SettingsFooterLinkRegex struct {
	Type    string `json:"type"`
	Pattern string `json:"pattern,omitempty"`
	URL     string `json:"url,omitempty"`
	Label   string `json:"label,omitempty"`
}

type SettingsFileSuggestion struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

// SettingsPolicyHelper configures the executable that computes managed settings at startup.
type SettingsPolicyHelper struct {
	Path              string `json:"path"`
	TimeoutMs         *int   `json:"timeoutMs,omitempty"`
	RefreshIntervalMs *int   `json:"refreshIntervalMs,omitempty"`
}

// SettingsAttribution customizes the attribution Claude Code adds to commits
// and PRs.
//
// On the wire attribution is a boolean | object union (sdk.d.ts v0.3.290
// L6773): the object customizes each piece, while a bare false hides all
// attribution. HideAll selects the bare false; a bare true means the same as
// leaving attribution out and decodes as the zero value.
type SettingsAttribution struct {
	Commit *string `json:"commit,omitempty"`
	PR     *string `json:"pr,omitempty"`
	// SessionURL controls whether the claude.ai session link is appended to
	// commits and PRs created from web or Remote Control sessions (default:
	// true). Set false to omit the Claude-Session trailer and PR-body link.
	// Mirrors sdk.d.ts v0.3.185 L4551.
	SessionURL *bool `json:"sessionUrl,omitempty"`
	// HideAll encodes attribution as a bare false, hiding all attribution;
	// the other fields are then ignored. Claude Code versions before the
	// boolean form reject it, so for settings shared with older CLIs set
	// Commit and PR to "" and SessionURL to false instead.
	HideAll bool `json:"-"`
}

// MarshalJSON emits a bare false for HideAll, else the object form.
func (a SettingsAttribution) MarshalJSON() ([]byte, error) {
	if a.HideAll {
		return []byte("false"), nil
	}
	type plain SettingsAttribution
	return json.Marshal(plain(a))
}

// UnmarshalJSON accepts the boolean or the object form.
func (a *SettingsAttribution) UnmarshalJSON(data []byte) error {
	var b bool
	if err := json.Unmarshal(data, &b); err == nil {
		*a = SettingsAttribution{HideAll: !b}
		return nil
	}
	type plain SettingsAttribution
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*a = SettingsAttribution(p)
	return nil
}

type SettingsPermissions struct {
	Allow                        []string       `json:"allow,omitempty"`
	Deny                         []string       `json:"deny,omitempty"`
	Ask                          []string       `json:"ask,omitempty"`
	DefaultMode                  PermissionMode `json:"defaultMode,omitempty"`
	DisableBypassPermissionsMode string         `json:"disableBypassPermissionsMode,omitempty"`
	AdditionalDirectories        []string       `json:"additionalDirectories,omitempty"`
	// BlockReadsOutsideWorkingDirectories refuses file-tool reads (Read,
	// Grep, Glob, LSP) outside the working directories in every permission
	// mode. True in any settings source wins, so a lower source cannot
	// relax it, and no allow rule lifts it. As of v0.3.325 it binds shell
	// commands too: one that names a path outside them is asked about in
	// every mode, and the sandbox, where it is on, denies such reads. Also
	// set when the user answers "block" to the one-time auto-mode prompt for
	// such a read (sdk.d.ts v0.3.325 L7493).
	BlockReadsOutsideWorkingDirectories *bool `json:"blockReadsOutsideWorkingDirectories,omitempty"`
	// BlockWritesOutsideWorkingDirectories refuses file-tool writes (Write,
	// Edit, NotebookEdit) outside the working directories in every
	// permission mode; true in any settings source wins and no allow rule
	// lifts it. Files Claude Code keeps for the session (plan files,
	// scratchpad, background job folder, this project's auto-memory) stay
	// writable. It also refuses file-tool writes to Claude Code settings
	// files anywhere and removes EnterWorktree and ExitWorktree. Shell
	// commands, MCP tools, hook programs and the memory tools are not
	// limited, and cloud sessions may not apply it (sdk.d.ts v0.3.316
	// L7196).
	BlockWritesOutsideWorkingDirectories *bool `json:"blockWritesOutsideWorkingDirectories,omitempty"`
	// BlockReadsExemptPaths lists absolute paths, each a folder and all
	// below it or a single file, that BlockReadsOutsideWorkingDirectories
	// lets through. It grants nothing: allow rules, the permission mode or
	// the user still decide each read. Only read from --settings (see
	// WithSettings) and settings the host sends while the session runs;
	// ignored in user, project, local and managed settings. The paths do not
	// become working directories, so BlockWritesOutsideWorkingDirectories
	// still refuses writes to them, and sandboxed commands' reads are
	// unchanged. Paths are taken as written — links are not followed and
	// patterns not expanded — and an entry starting with ~, containing
	// "..", with white space at either end, relative, a network path or a
	// filesystem root is ignored (sdk.d.ts v0.3.316 L7200).
	BlockReadsExemptPaths []string `json:"blockReadsExemptPaths,omitempty"`
	// DisableAutoMode set to "disable" turns off auto mode, like
	// DisableBypassPermissionsMode does for bypass (sdk.d.ts v0.3.316
	// L7204).
	DisableAutoMode string `json:"disableAutoMode,omitempty"`
	// WorkingDirectoriesAsGiven lists absolute working-directory paths
	// (the session folder, --add-dir, AdditionalDirectories) spelled
	// exactly as passed, letter case included, that Claude Code takes as
	// written when deciding what lies inside them: it follows no link at
	// the listed path, so list real paths. It adds no working directory and
	// allows nothing, and a listed path stays listed until the process
	// ends. Entries that are not already normalized (relative, starting
	// with ~, with a ".." segment, a trailing separator other than a root,
	// forward slashes on Windows, surrounding white space) are ignored. Only
	// read from --settings (see WithSettings) and settings the host sends
	// while the session runs; ignored in user, project, local and managed
	// settings (sdk.d.ts v0.3.319 L7322).
	WorkingDirectoriesAsGiven []string `json:"workingDirectoriesAsGiven,omitempty"`
	// WorkingDirectoriesExclude lists absolute paths, each a folder and all
	// below it or a single file, that the block*OutsideWorkingDirectories
	// settings treat as outside every working directory holding them. A
	// path is refused if it or its link target lies in a listed path (any
	// letter case), or above one that no Read deny rule covers, since a Grep
	// or Glob rooted there would walk into it (a deny rule keeps those out
	// unless a "!" rule is also in force); for a search only its root is
	// judged, not each file below it. A working directory, or for
	// reads a BlockReadsExemptPaths entry, that is or lies inside the listed
	// path is still let through, as are Claude Code's own session files. It
	// allows nothing and does nothing with all three settings off; links in
	// a path are not followed, so list every spelling, and a listed path
	// stays listed for the life of the process. Relative paths and ones
	// starting with ~, with a ".." segment, or with surrounding white space
	// are ignored. Sandboxed commands are unaffected. Only read from --settings
	// (see WithSettings) and settings the host sends while the session runs
	// (sdk.d.ts v0.3.330 L7629).
	WorkingDirectoriesExclude []string `json:"workingDirectoriesExclude,omitempty"`
	// DenyInsteadOfPrompting denies at once any tool call that would
	// prompt a person, tells the model, and lets the turn carry on: what
	// --permission-prompts none does for -p, in every kind of session.
	// Allow rules, the permission mode, auto mode's classifier and
	// PermissionRequest hooks still decide first; it only ever denies.
	// Claude's questions and plan mode's tools are not offered, and an MCP
	// elicitation is cancelled unless an Elicitation hook answers it. A
	// CanUseTool callback or permission prompt tool is not asked either, so
	// answer from a PermissionRequest hook instead. Read from user settings,
	// --settings and managed settings; true in any of them wins (sdk.d.ts
	// v0.3.319 L7330).
	DenyInsteadOfPrompting *bool `json:"denyInsteadOfPrompting,omitempty"`
	// WebFetchAllowRulesSkipAsk, with "WebFetch" in the managed Ask rules,
	// fetches a site in the managed Allow rules (such as
	// "WebFetch(domain:example.com)") without asking; every other site still
	// asks. Managed settings only (sdk.d.ts v0.3.346 L8156).
	WebFetchAllowRulesSkipAsk *bool                  `json:"webFetchAllowRulesSkipAsk,omitempty"`
	Extra                     map[string]interface{} `json:"-"`
}

func (p SettingsPermissions) MarshalJSON() ([]byte, error) {
	type alias SettingsPermissions
	base, err := json.Marshal(alias(p))
	if err != nil {
		return nil, err
	}
	if len(p.Extra) == 0 {
		return base, nil
	}
	var obj map[string]interface{}
	if err := json.Unmarshal(base, &obj); err != nil {
		return nil, err
	}
	for k, v := range p.Extra {
		obj[k] = v
	}
	return json.Marshal(obj)
}

// SettingsTimeFormat is the clock format for UI times. Upstream types it as
// the four presets unioned with plain string, so it is deliberately an open
// string type: the constants below name the presets, but any strftime pattern
// containing "%" is equally valid and a closed enum could not express one.
type SettingsTimeFormat string

const (
	SettingsTimeFormatAuto      SettingsTimeFormat = "auto"
	SettingsTimeFormat12Hour    SettingsTimeFormat = "12-hour"
	SettingsTimeFormat24Hour    SettingsTimeFormat = "24-hour"
	SettingsTimeFormat24HourUTC SettingsTimeFormat = "24-hour-utc"
)

type SettingsSkillOverride string

const (
	SettingsSkillOverrideOn                SettingsSkillOverride = "on"
	SettingsSkillOverrideNameOnly          SettingsSkillOverride = "name-only"
	SettingsSkillOverrideUserInvocableOnly SettingsSkillOverride = "user-invocable-only"
	SettingsSkillOverrideOff               SettingsSkillOverride = "off"
)

type SettingsMCPServerMatcher struct {
	ServerName    string   `json:"serverName,omitempty"`
	ServerCommand []string `json:"serverCommand,omitempty"`
	ServerURL     string   `json:"serverUrl,omitempty"`
}

// SettingsHookOnFailure is the SettingsHook.OnFailure policy.
type SettingsHookOnFailure string

const (
	SettingsHookOnFailureContinue SettingsHookOnFailure = "continue"
	SettingsHookOnFailureBlock    SettingsHookOnFailure = "block"
)

type SettingsHookMatcher struct {
	Matcher string         `json:"matcher,omitempty"`
	Hooks   []SettingsHook `json:"hooks"`
}

type SettingsHook struct {
	Type    string `json:"type"`
	Command string `json:"command,omitempty"`
	// Args is an argument list for hook exec form. When present, Command is
	// resolved as an executable and spawned directly with these arguments --
	// no shell. Path placeholders like ${CLAUDE_PLUGIN_ROOT} are substituted
	// per-element as plain strings, so paths with quotes, $, or backticks
	// never reach a shell parser. When absent, Command runs through a shell
	// (bash on POSIX, PowerShell on Windows without Git Bash).
	Args    []string               `json:"args,omitempty"`
	Prompt  string                 `json:"prompt,omitempty"`
	URL     string                 `json:"url,omitempty"`
	Server  string                 `json:"server,omitempty"`
	Tool    string                 `json:"tool,omitempty"`
	Input   map[string]interface{} `json:"input,omitempty"`
	If      string                 `json:"if,omitempty"`
	Shell   string                 `json:"shell,omitempty"`
	Timeout *int                   `json:"timeout,omitempty"`
	Model   string                 `json:"model,omitempty"`
	// ContinueOnBlock sets the continue value for the decision:"block" produced
	// when the hook returns ok=false. Default false (turn ends). Whether
	// continue=true lets the turn proceed depends on the event's decision:"block"
	// semantics: on PostToolUse, the reason is fed back to Claude and the turn
	// continues.
	ContinueOnBlock *bool `json:"continueOnBlock,omitempty"`
	// OnFailure decides what a failure of a command or http hook does: it
	// could not start, timed out, exited with a code other than 0 or 2, or
	// printed JSON that is invalid or fails validation. An mcp_tool hook
	// takes it too (sdk.d.ts v0.3.328, L7984 in v0.3.330): there a failure is
	// a server not connected or signed in, a call that times out or errors,
	// or JSON that fails validation, and under block the guarded action is
	// blocked each time, for as long as the call fails. Under block the tool
	// must answer with hook JSON, {} or nothing: plain text, an image, or
	// JSON holding no hook output field or only "reason" also fails, except
	// on PreCompact and WorktreeCreate (where plain text is the answer) and
	// on events whose block stops nothing. Any other value reads as block.
	// For mcp_tool it is also ignored on Setup and SessionStart. The default,
	// SettingsHookOnFailureContinue, reports the failure and lets the action
	// go ahead; SettingsHookOnFailureBlock treats it as exit code 2 and
	// blocks the tool call, permission request or prompt the event guards.
	// Ignored for async hooks and on Stop, SubagentStop, TaskCompleted and
	// TeammateIdle (sdk.d.ts v0.3.296 L7101).
	OnFailure      SettingsHookOnFailure `json:"onFailure,omitempty"`
	StatusMessage  string                `json:"statusMessage,omitempty"`
	Once           *bool                 `json:"once,omitempty"`
	Async          *bool                 `json:"async,omitempty"`
	AsyncRewake    *bool                 `json:"asyncRewake,omitempty"`
	Headers        map[string]string     `json:"headers,omitempty"`
	AllowedEnvVars []string              `json:"allowedEnvVars,omitempty"`
}

func (h SettingsHook) MarshalJSON() ([]byte, error) {
	type alias SettingsHook

	data, err := json.Marshal(alias(h))
	if err != nil {
		return nil, err
	}
	if h.Args == nil {
		return data, nil
	}

	var fields map[string]interface{}
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	fields["args"] = h.Args

	return json.Marshal(fields)
}

type SettingsWorktree struct {
	SymlinkDirectories []string `json:"symlinkDirectories,omitempty"`
	SparsePaths        []string `json:"sparsePaths,omitempty"`
	// BaseRef selects which ref new worktrees branch from. Mirrors sdk.d.ts v0.3.150 L4364.
	BaseRef string `json:"baseRef,omitempty"`
	// BgIsolation selects the isolation mode for background sessions. Mirrors sdk.d.ts v0.3.150 L4368.
	BgIsolation string `json:"bgIsolation,omitempty"`
	// Location is the directory under which Claude Code Desktop creates the
	// worktrees of SSH sessions running on this machine, instead of
	// <project>/.claude/worktrees. An absolute path, or one starting with ~/.
	// Read by the desktop app from the SSH host user settings; a location
	// chosen in the desktop app's SSH connection settings takes precedence.
	//
	// The CLI does not read it — not for --worktree, not for EnterWorktree,
	// not for agent isolation — so setting it has no effect on an SDK-driven
	// session (sdk.d.ts v0.3.241 L5766).
	Location string `json:"location,omitempty"`
}

// KeybindingFlavor selects which conventions the prompt's word-editing keys
// follow.
type KeybindingFlavor string

const (
	// KeybindingFlavorClassic is the CLI default: Ctrl+W deletes the previous
	// word, and the word keys use Unicode word segmentation, so "foo_bar" and
	// "3.14" each count as one word.
	KeybindingFlavorClassic KeybindingFlavor = "classic"
	// KeybindingFlavorReadline matches Bash and other readline programs:
	// Ctrl+W deletes back to the previous whitespace; Alt+F and Alt+D stop at
	// the end of the current word and Ctrl+Y pastes back what Alt+D deleted.
	// For Alt+B, Alt+F, Alt+D, Ctrl/Option+Arrow and Option/Ctrl+Backspace a
	// word is a run of letters and digits, so punctuation separates words.
	KeybindingFlavorReadline KeybindingFlavor = "readline"
)

// SettingsModel holds the persisted settings for one model, keyed in
// Settings.ModelSettings by canonical model name.
//
// TS declares an open index signature on this entry, so the CLI may add keys
// here that this struct drops on a round trip.
type SettingsModel struct {
	// EffortLevel is the persisted effort level for this model. Unlike the
	// init message's applied effort, "max" is not a member here.
	EffortLevel EffortLevel `json:"effortLevel,omitempty"`
	// MaxEffortLevel caps effort for this model. Within one settings file it
	// replaces the top-level Settings.MaxEffortLevel for the model, and "max"
	// is how you exempt a model from that cap; across settings files the
	// lowest applicable value wins.
	//
	// Keyed like EffortLevel: the canonical model name also matches its
	// dated, [1m], Bedrock and Vertex spellings (sdk.d.ts v0.3.270 L8342).
	MaxEffortLevel EffortLevel `json:"maxEffortLevel,omitempty"`
	// AutoCompactWindow is this model's auto-compact window. Within one
	// settings file it replaces the top-level Settings.AutoCompactWindow for
	// the model; /autocompact saves here (sdk.d.ts v0.3.290 L8980).
	AutoCompactWindow *AutoCompactWindow `json:"autoCompactWindow,omitempty"`
}

// AutoCompactWindow is the per-model auto-compact window union: a token count
// (at least 100000; v0.3.327 dropped the 1000000 cap), or "auto" for the
// window tuned for the model. Auto takes precedence when both are set.
type AutoCompactWindow struct {
	Auto   bool
	Tokens int
}

// MarshalJSON emits "auto" or the token count.
func (w AutoCompactWindow) MarshalJSON() ([]byte, error) {
	if w.Auto {
		return json.Marshal("auto")
	}
	return json.Marshal(w.Tokens)
}

// UnmarshalJSON accepts either wire form of the union.
func (w *AutoCompactWindow) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		// A string other than "auto" from a newer CLI decodes as unset
		// rather than failing the whole settings document around it.
		*w = AutoCompactWindow{Auto: s == "auto"}
		return nil
	}
	var tokens int
	if err := json.Unmarshal(data, &tokens); err != nil {
		return err
	}
	*w = AutoCompactWindow{Tokens: tokens}
	return nil
}

// AvailableModelsMatch is how Settings.AvailableModels entries match model
// IDs.
type AvailableModelsMatch string

const (
	// AvailableModelsMatchPrefix lets an entry allow any model ID extending
	// it. The default.
	AvailableModelsMatchPrefix AvailableModelsMatch = "prefix"
	// AvailableModelsMatchExact stops a model ID entry from allowing other
	// versions; family aliases still allow the whole family.
	AvailableModelsMatchExact AvailableModelsMatch = "exact"
)

// AllowedProvider is one entry of Settings.AllowedProviders.
type AllowedProvider string

const (
	// AllowedProviderAnthropic is the Anthropic API on Anthropic's own host,
	// via a claude.ai or Console sign-in or an API key.
	AllowedProviderAnthropic AllowedProvider = "anthropic"
	// AllowedProviderCustomEndpoint is the Anthropic API or a cloud
	// provider's API sent to some other host, such as an LLM gateway;
	// admitted only for the base URL pinned in the same managed source's env
	// block.
	AllowedProviderCustomEndpoint AllowedProvider = "customEndpoint"
	// AllowedProviderBedrock is Amazon Bedrock.
	AllowedProviderBedrock AllowedProvider = "bedrock"
	// AllowedProviderVertex is Google Vertex AI.
	AllowedProviderVertex AllowedProvider = "vertex"
	// AllowedProviderFoundry is Microsoft Foundry.
	AllowedProviderFoundry AllowedProvider = "foundry"
	// AllowedProviderAnthropicAws is the anthropicAws provider.
	AllowedProviderAnthropicAws AllowedProvider = "anthropicAws"
	// AllowedProviderMantle is the mantle provider.
	AllowedProviderMantle AllowedProvider = "mantle"
	// AllowedProviderGateway is the Cloud gateway sign-in.
	AllowedProviderGateway AllowedProvider = "gateway"
)

// SettingsModelPicker curates the rows shown in the /model picker.
type SettingsModelPicker struct {
	// Options are the picker rows, in the order they are shown.
	Options []SettingsModelPickerOption `json:"options"`

	// ReplaceBuiltInOptions shows only the Default row and Options, hiding the
	// built-in lineup, gateway-discovered models and
	// ANTHROPIC_CUSTOM_MODEL_OPTION. When false or unset, Options are appended
	// after the built-in lineup.
	ReplaceBuiltInOptions *bool `json:"replaceBuiltInOptions,omitempty"`
}

// SettingsModelPickerOption is one row of a curated /model picker.
type SettingsModelPickerOption struct {
	// Model is the model to select, taken verbatim — an alias ("opus"), an
	// Anthropic model ID, or a provider-format ID for Vertex, Bedrock or a
	// gateway. Accepts the same values as --model.
	Model string `json:"model"`

	// Label is the row title. Defaults to the model name.
	Label string `json:"label,omitempty"`

	// Description is the row subtitle. Defaults to a generic description.
	Description string `json:"description,omitempty"`

	// BehavesAs names a model this Claude Code version does know (e.g.
	// "claude-opus-4-8") whose client-side handling — prompt profile,
	// capability and effort defaults — should apply to a model it does not.
	// It changes neither the row's label nor the model ID sent. Without it a
	// row for an unknown model is not offered at all until Claude Code is
	// updated, which is what makes this the difference between a new model
	// being selectable today and only after a release (sdk.d.ts v0.3.263
	// L5941).
	BehavesAs string `json:"behavesAs,omitempty"`
}

// SettingsModelPricing prices usage at an organization's contracted rates.
type SettingsModelPricing struct {
	// Multiplier scales every computed cost, overridden or not — 0.85 charges
	// 85% of the price, 1.2 charges 120%. Must fall in (0, 10] (widened from
	// (0, 1] in sdk.d.ts v0.3.278 L6518).
	Multiplier *float64 `json:"multiplier,omitempty"`

	// Overrides maps a model ID to its rates. A key Claude Code itself uses
	// for a built-in model — the plain ID such as "claude-sonnet-4-6", or its
	// first-party, Bedrock, Vertex or Foundry ID — covers every dated and
	// provider form of that model. Any other key matches that one model ID
	// case-insensitively, and such an exact match beats a built-in row. An
	// invalid row is reported and skipped without disturbing the rest.
	Overrides map[string]SettingsModelPricingRates `json:"overrides,omitempty"`
}

// SettingsModelPricingRates is one model's USD-per-million-token rates. Each
// rate must fall in [0, 10000].
//
// Input, Output and CacheRead are required, so they are plain values: a
// partially filled row is invalid upstream and would be skipped whole. A row
// also needs a 5-minute and a 1-hour cache-write price. CacheWrite5m and
// CacheWrite1h set them apart; CacheWrite is the price for whichever of the
// two is unset (sdk.d.ts v0.3.337 L8029).
type SettingsModelPricingRates struct {
	Input     float64 `json:"input"`
	Output    float64 `json:"output"`
	CacheRead float64 `json:"cacheRead"`

	// CacheWrite is the legacy single cache-write price, used for whichever
	// of CacheWrite5m and CacheWrite1h is nil. A CLI older than 2.1.337
	// knows only this key and skips a row without it. Zero is sent on a
	// legacy row, where it means free cache writes, but left off a row that
	// sets either split price: there it would price the other tier at zero
	// rather than leave the row incomplete, which the CLI skips. Set the
	// split pointer to zero for a free tier.
	CacheWrite float64 `json:"cacheWrite"`

	// CacheWrite5m prices 5-minute cache writes. Nil falls back to
	// CacheWrite. Honored from CLI 2.1.337.
	CacheWrite5m *float64 `json:"cacheWrite5m,omitempty"`

	// CacheWrite1h prices 1-hour cache writes. Nil falls back to CacheWrite.
	// Honored from CLI 2.1.337.
	CacheWrite1h *float64 `json:"cacheWrite1h,omitempty"`

	// LongPrompt is a second price table for a model priced differently for
	// long prompts, such as Haiku 5.5. Nil when the model has one price.
	LongPrompt *SettingsModelPricingLongPrompt `json:"longPrompt,omitempty"`
}

// MarshalJSON leaves cacheWrite off a row that sets a split price and no
// legacy one, as a TS caller who omits the key would.
func (r SettingsModelPricingRates) MarshalJSON() ([]byte, error) {
	type rates SettingsModelPricingRates
	if r.CacheWrite != 0 ||
		(r.CacheWrite5m == nil && r.CacheWrite1h == nil) {

		return json.Marshal(rates(r))
	}
	return json.Marshal(struct {
		rates
		CacheWrite *float64 `json:"cacheWrite,omitempty"`
	}{rates: rates(r)})
}

// SettingsModelPricingLongPrompt is the price table a model's long prompts
// are charged at. Every field is required.
type SettingsModelPricingLongPrompt struct {
	// AbovePromptTokens is the prompt size, in tokens, above which these
	// rates apply.
	AbovePromptTokens int64 `json:"abovePromptTokens"`

	Input        float64 `json:"input"`
	Output       float64 `json:"output"`
	CacheRead    float64 `json:"cacheRead"`
	CacheWrite5m float64 `json:"cacheWrite5m"`
	CacheWrite1h float64 `json:"cacheWrite1h"`
}

// SettingsSpellcheck configures prompt-input spell checking. It does nothing
// unless Enabled is true and one of aspell, hunspell or ispell is installed.
//
// TS declares an open index signature on this block, so the CLI may add keys
// here that this struct drops on a round trip.
type SettingsSpellcheck struct {
	// Enabled turns on spell checking of the prompt input. Default false.
	Enabled *bool `json:"enabled,omitempty"`
	// Checker selects which spell checker to run: "aspell", "hunspell",
	// "ispell", or "auto" (the default) for the first of those found on PATH.
	Checker string `json:"checker,omitempty"`
	// Language is the dictionary, passed to the checker as-is (aspell --lang,
	// hunspell -d, ispell -d), e.g. "en_GB". Names are checker-specific and
	// accept only letters, digits and _ - . , characters. Empty string leaves
	// the checker's own default.
	Language string `json:"language,omitempty"`
	// Color is the color of misspelled words, which are also underlined: a
	// terminal color name such as "red" or "magenta", "#rrggbb",
	// "rgb(r,g,b)", "ansi256(n)" or "ansi:<name>". Empty string leaves the
	// theme's error color.
	Color string `json:"color,omitempty"`
}

type SettingsCommand struct {
	Type            string `json:"type"`
	Command         string `json:"command"`
	Padding         *int   `json:"padding,omitempty"`
	RefreshInterval *int   `json:"refreshInterval,omitempty"`
	// HideVimModeIndicator hides the built-in -- INSERT -- / -- VISUAL -- indicator below the prompt. Mirrors sdk.d.ts v0.3.150 L4432.
	HideVimModeIndicator *bool `json:"hideVimModeIndicator,omitempty"`
}

type SettingsMarketplace struct {
	Source          SettingsMarketplaceSource `json:"source"`
	InstallLocation string                    `json:"installLocation,omitempty"`
	AutoUpdate      *bool                     `json:"autoUpdate,omitempty"`

	// PluginDigests mapped plugin names in this marketplace to sha256 digests
	// of their releases, for the organization tier.
	//
	// Deprecated: PluginDigests is ignored as of v0.3.325; settings that
	// hold it still load. A plugin now takes the organization tier when
	// managed settings enable it and declare its marketplace with a remote
	// source (sdk.d.ts v0.3.330 L8455).
	PluginDigests map[string][]string `json:"pluginDigests,omitempty"`
}

// SettingsAutoMode customizes the auto mode classifier prompt. In each list
// the literal entry "$defaults" inherits the built-in entries at that
// position.
type SettingsAutoMode struct {
	// Allow holds rules for the classifier's allow section.
	Allow []string `json:"allow,omitempty"`
	// SoftDeny holds rules for the soft block section: destructive or
	// irreversible actions that user intent can clear.
	SoftDeny []string `json:"soft_deny,omitempty"`
	// HardDeny holds rules for the hard block section: security boundaries
	// that user intent does not clear.
	HardDeny []string `json:"hard_deny,omitempty"`
	// Environment holds entries for the classifier's environment section.
	Environment []string `json:"environment,omitempty"`
	// ClassifyAllShell suspends every Bash/PowerShell allow rule while auto
	// mode is active, so all shell commands go through the classifier.
	// Defaults to false.
	ClassifyAllShell *bool `json:"classifyAllShell,omitempty"`
}

// SettingsMarketplaceSource is the opaque marketplace source descriptor. Required key "source"
// selects the variant; remaining keys depend on the variant (e.g. "repo", "url", "package",
// "path", "ref", "sparsePaths", "skipLfs").
//
// The npm source ("source": "npm") takes an optional "version" (a dist-tag or
// range, defaulting to the latest dist-tag) and "registry". On an add,
// "registry" is a one-off registry override (otherwise the npm configuration
// decides); under allowManagedPermissionRulesOnly an npm marketplace keeps
// plugin allowed-tools only when the entry and the registration pin the same
// registry. A scope wildcard "package" such as "@acme/*" still parses in a
// managed list, so a list holding one stays valid, but as of v0.3.325 it
// matches no marketplace package (sdk.d.ts v0.3.325 L8136).
//
// On the git and github sources, "ref" takes a branch, a tag, or a full
// commit id (40 or 64 lowercase hex digits). A commit id holds the
// marketplace at that commit, so refreshes and auto-updates do not move it;
// a branch or tag of the repository must hold the commit, and reserved
// Anthropic marketplace names refuse one. A blockedMarketplaces entry that
// names a branch or tag in "ref" also blocks every full commit id in that
// repository (sdk.d.ts v0.3.325 L8096, L9080).
//
// The optional "skipLfs": boolean key on the git and github sources is now a
// documented no-op, accepted only so existing settings keep parsing: Claude
// Code's own git never smudges Git LFS content, so LFS-tracked files check out
// as pointers regardless. To fetch their content, run git lfs pull in the
// marketplace's checkout under ~/.claude/plugins/marketplaces/ (sdk.d.ts
// v0.3.278 L7522).
//
// Sources that carry an inline "catalog" array accept two per-entry keys
// scoped to downloading that entry's "archive" source: "headers"
// (map[string]string) and "headersHelper" (string, a command printing a JSON
// object of headers). The helper here runs only when a user explicitly
// installs or updates that plugin — unlike the url source's helper, which is
// re-run on every marketplace refresh. Use an absolute path.
//
// A plugin entry in a settings source's "plugins" list may carry "engines"
// (map[string]interface{}): its "claude-code" key is a semver range such as
// ">=2.1.320", outside of which the plugin is not installed, updated or
// loaded; other keys are ignored (sdk.d.ts v0.3.325 L8282).
//
// Two asymmetries worth knowing before writing one. An entry declared in a
// settings file does not need "strict": false the way a manifest catalog entry
// does, because a settings file has no manifest fields to inline. And a
// declaration in *project* settings is not operator-authored, so
// request-routing and client-identity header names stay filtered there even
// though the same declaration in user or managed settings would pass.
// Mirrors sdk.d.ts v0.3.241 L6112.
type SettingsMarketplaceSource map[string]interface{}

// SettingsMarketplaceSourceKind is the discriminator value stored in a SettingsMarketplaceSource "source" entry.
type SettingsMarketplaceSourceKind string

const (
	// SettingsMarketplaceSourceGithub identifies a GitHub marketplace source. Mirrors sdk.d.ts v0.3.150 L4459.
	// Accepts optional "skipLfs": boolean, a documented no-op as of v0.3.278 (see SettingsMarketplaceSource).
	SettingsMarketplaceSourceGithub SettingsMarketplaceSourceKind = "github"
	// SettingsMarketplaceSourceGit identifies a Git marketplace source. Mirrors sdk.d.ts v0.3.150 L4466.
	// Accepts optional "skipLfs": boolean, a documented no-op as of v0.3.278 (see SettingsMarketplaceSource).
	SettingsMarketplaceSourceGit SettingsMarketplaceSourceKind = "git"
	// SettingsMarketplaceSourceNPM identifies an npm marketplace source. Mirrors sdk.d.ts v0.3.150 L4484.
	// Accepts optional "version" and "registry" keys as of v0.3.278 (see SettingsMarketplaceSource).
	SettingsMarketplaceSourceNPM SettingsMarketplaceSourceKind = "npm"
	// SettingsMarketplaceSourceFile identifies a file marketplace source. Mirrors sdk.d.ts v0.3.150 L4500.
	SettingsMarketplaceSourceFile SettingsMarketplaceSourceKind = "file"
	// SettingsMarketplaceSourceDirectory identifies a directory marketplace source. Mirrors sdk.d.ts v0.3.150 L4515.
	SettingsMarketplaceSourceDirectory SettingsMarketplaceSourceKind = "directory"
	// SettingsMarketplaceSourceSkillsDir identifies a bare-tag skills-dir marketplace source. Mirrors sdk.d.ts v0.3.150 L4528.
	SettingsMarketplaceSourceSkillsDir SettingsMarketplaceSourceKind = "skills-dir"
	// SettingsMarketplaceSourceHostPattern identifies a hostPattern marketplace source. Mirrors sdk.d.ts v0.3.150 L4537.
	SettingsMarketplaceSourceHostPattern SettingsMarketplaceSourceKind = "hostPattern"
	// SettingsMarketplaceSourcePathPattern identifies a pathPattern marketplace source. Mirrors sdk.d.ts v0.3.150 L4555.
	SettingsMarketplaceSourcePathPattern SettingsMarketplaceSourceKind = "pathPattern"
	// SettingsMarketplaceSourceURL identifies a marketplace fetched from a
	// direct URL to a marketplace.json file. Honors "url": string, optional
	// "headers": map[string]string (custom HTTP headers, e.g. for auth), and
	// optional "headersHelper": string.
	//
	// The helper is a command that prints a JSON object of HTTP headers — a
	// short-lived auth token, typically. Its output overrides "headers" and,
	// like "headers", is inherited by same-origin archive downloads from this
	// marketplace. It runs from a fixed directory (the Claude config home,
	// never the session's), so a relative path will not resolve the way a
	// caller expects: give a bare command found via PATH, or an absolute
	// path. Re-run on later refreshes of this marketplace, so it must stay
	// callable for the life of the config, not just at install time.
	// Mirrors sdk.d.ts v0.3.241 L5930.
	SettingsMarketplaceSourceURL SettingsMarketplaceSourceKind = "url"
	// SettingsMarketplaceSourceArchive identifies a zip-archive plugin source.
	// Honors "url": string (HTTPS URL of the archive; the plugin root may sit at
	// the top or one directory deep, as a single wrapping directory is stripped)
	// and optional "sha256": string. When the digest is set every download is
	// verified against it and a mismatch refuses the install; it also serves as
	// the version identity when neither plugin.json nor the marketplace entry
	// declares a version. Note the update signal is the version string, so
	// changing only the digest while a version is declared does not trigger an
	// update. Mirrors sdk.d.ts v0.3.226 L5869.
	SettingsMarketplaceSourceArchive SettingsMarketplaceSourceKind = "archive"
	// SettingsMarketplaceSourceCommand identifies a plugin source whose
	// directory is produced by running a command on this machine. Honors
	// "command": string (a shell command that prints the absolute path of the
	// plugin directory on stdout, exactly one line, and exits 0, having left a
	// complete plugin there), optional "timeout": number (seconds to wait,
	// default 60) and optional "mode": "copy" | "link".
	//
	// The command runs through the platform shell from the user's home
	// directory, and is re-resolved on every install and update plus once per
	// session in the background, so the printed path may differ between runs.
	// Under the default "copy" mode the directory is copied into the plugin
	// cache and content-hashed, so it may be deleted afterwards. Under "link"
	// the cache entry points at the printed directory in place (no copy, no
	// size limit, macOS/Linux only), which means the directory has to stay
	// valid for as long as Claude Code runs, and a changed printed path is the
	// only signal of new content. See Settings.DisableCommandPluginSources for
	// the managed-settings gate. Mirrors sdk.d.ts v0.3.233 L5974.
	SettingsMarketplaceSourceCommand SettingsMarketplaceSourceKind = "command"
	// SettingsMarketplaceSourceUnsupported identifies a bare-tag unsupported marketplace source. Mirrors sdk.d.ts v0.3.150 L4619.
	// Honors optional "error": string carrying why the source was rejected, per sdk.d.ts v0.3.226 L5871.
	SettingsMarketplaceSourceUnsupported SettingsMarketplaceSourceKind = "unsupported"
)

type SettingsPluginConfig struct {
	MCPServers map[string]map[string]interface{} `json:"mcpServers,omitempty"`
	Options    map[string]interface{}            `json:"options,omitempty"`
}

type SettingsRemote struct {
	DefaultEnvironmentID string `json:"defaultEnvironmentId,omitempty"`
}

type SettingsVoice struct {
	Enabled    *bool  `json:"enabled,omitempty"`
	Mode       string `json:"mode,omitempty"`
	AutoSubmit *bool  `json:"autoSubmit,omitempty"`
}

type SettingsChannelPlugin struct {
	Marketplace string `json:"marketplace"`
	Plugin      string `json:"plugin"`
}

// SettingsAttributionProjectPolicy is the organization default behind
// Settings.AttributionProject.
type SettingsAttributionProjectPolicy struct {
	// Default is the Project used when neither
	// CLAUDE_CODE_ATTRIBUTION_PROJECT nor attributionProject names one: its
	// "claude_proj_" or "chan_" ID, or the UUID of a "claude_proj_" Project.
	// Behind a Claude apps gateway that reports usage by group, a group name
	// instead (sdk.d.ts v0.3.330 L7575).
	Default string `json:"default,omitempty"`
}

type SettingsSSHConfig struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	SSHHost         string `json:"sshHost"`
	SSHPort         *int   `json:"sshPort,omitempty"`
	SSHIdentityFile string `json:"sshIdentityFile,omitempty"`
	StartDirectory  string `json:"startDirectory,omitempty"`
}

type SettingsSpinnerVerbs struct {
	Mode  string   `json:"mode"`
	Verbs []string `json:"verbs"`
}

// SettingsSpinnerTipsOverride adds an organization's own tips to the spinner
// tip rotation.
type SettingsSpinnerTipsOverride struct {
	// ExcludeDefault shows only these tips instead of mixing them into the
	// built-in rotation. Defaults to false.
	ExcludeDefault *bool `json:"excludeDefault,omitempty"`

	// Tips are the tip strings. Upstream widened the element to also accept
	// an object ({id, text, cooldownSessions?, priority?}); that form is not
	// modeled here yet, since widening this field's type is a breaking
	// change and Settings only flows outward from this SDK.
	Tips []string `json:"tips,omitempty"`

	// TipsFile is an absolute or ~/-relative path to a JSON file holding an
	// array of tips in the same shapes as Tips. Honored from user, --settings
	// and on-disk managed settings only, and read once per CLI process —
	// edits need a restart (sdk.d.ts v0.3.251 L7640).
	TipsFile string `json:"tipsFile,omitempty"`

	// Label is the prefix shown before these tips in the spinner. Defaults to
	// "Tip".
	Label string `json:"label,omitempty"`
}

type SettingsSandbox struct {
	Enabled *bool `json:"enabled,omitempty"`
	// FailIfUnavailable exits at startup when Enabled is true but the
	// sandbox cannot start, instead of warning and running unsandboxed. A
	// Claude Code on the web, scheduled-task or Cowork cloud session, whose
	// container has no command sandbox, starts anyway with a warning; the
	// sandbox filesystem and network rules are not enforced there (sdk.d.ts
	// v0.3.325 L9392).
	FailIfUnavailable *bool `json:"failIfUnavailable,omitempty"`
	// AutoAllowBashIfSandboxed approves, without a permission prompt, a Bash
	// command that will run inside the sandbox, unless a deny rule, a
	// command-specific ask rule or a safety check stops it. macOS and
	// Linux/WSL only. Defaults to false, so sandboxed commands go through
	// the normal permission flow (sdk.d.ts v0.3.325 L9396; earlier docs
	// said it defaulted to true).
	AutoAllowBashIfSandboxed  *bool                      `json:"autoAllowBashIfSandboxed,omitempty"`
	AllowUnsandboxedCommands  *bool                      `json:"allowUnsandboxedCommands,omitempty"`
	Network                   *SettingsSandboxNetwork    `json:"network,omitempty"`
	Filesystem                *SettingsSandboxFilesystem `json:"filesystem,omitempty"`
	IgnoreViolations          map[string][]string        `json:"ignoreViolations,omitempty"`
	EnableWeakerNestedSandbox *bool                      `json:"enableWeakerNestedSandbox,omitempty"`
	// AllowNestedUserNamespaces (Linux/WSL only) lets sandboxed commands
	// create their own user namespaces, as Chromium's sandbox, a nested
	// bubblewrap, or unshare need. It REMOVES code-execution isolation: a
	// hostile command can then bypass denyWrite, denyRead and the paths the
	// sandbox always protects, and plant code that later runs outside it.
	// Default false. True is ignored from project settings (sdk.d.ts
	// v0.3.310 L9181).
	AllowNestedUserNamespaces    *bool    `json:"allowNestedUserNamespaces,omitempty"`
	EnableWeakerNetworkIsolation *bool    `json:"enableWeakerNetworkIsolation,omitempty"`
	ExcludedCommands             []string `json:"excludedCommands,omitempty"`
	// AllowManagedExcludedCommandsOnly, set in managed settings, makes only
	// the managed ExcludedCommands count: entries from user, project, local
	// and --settings sources are ignored and /sandbox exclude is refused. It
	// neither turns the sandbox on nor closes dangerouslyDisableSandbox; to
	// require the sandbox, also set Enabled and FailIfUnavailable to true
	// and AllowUnsandboxedCommands to false (sdk.d.ts v0.3.346 L10292).
	AllowManagedExcludedCommandsOnly *bool `json:"allowManagedExcludedCommandsOnly,omitempty"`
	// AllowNewRepositories (macOS only) lets sandboxed commands clone or
	// create a git repository in a new folder, in the working directory or
	// one folder down, excluding dot folders. The sandbox otherwise stops
	// them, since it keeps git hooks and config there read-only. It REDUCES
	// security: hooks and config in deeper folders, and files such as
	// .mcp.json in folders with no repository, are protected less well.
	// Default false. Ignored from project settings (sdk.d.ts v0.3.346
	// L10278).
	AllowNewRepositories *bool                   `json:"allowNewRepositories,omitempty"`
	Ripgrep              *SettingsSandboxRipgrep `json:"ripgrep,omitempty"`
	// BwrapPath is the absolute path to the bwrap (bubblewrap) binary on
	// Linux/WSL. Overrides auto-detection via PATH. Honored only from
	// admin-controlled managed settings. Mirrors sdk.d.ts v0.3.150 L5133.
	BwrapPath string `json:"bwrapPath,omitempty"`
	// SocatPath is the absolute path to the socat binary used by the sandbox
	// network proxy on Linux/WSL. Overrides auto-detection via PATH. Honored
	// only from admin-controlled managed settings. Mirrors sdk.d.ts v0.3.150 L5137.
	SocatPath string `json:"socatPath,omitempty"`
	// AllowAppleEvents (macOS only) lets sandboxed commands send Apple Events
	// (and look up the appleeventsd Mach service), needed for `open`,
	// `osascript`, and browser-based auth flows that open URLs. It REMOVES
	// code-execution isolation: sandboxed commands can launch other
	// applications unsandboxed with no user prompt and script running apps
	// (e.g. Terminal) subject to per-app TCC automation consent. Honored only
	// from user, managed/policy, or CLI (--settings) settings — project
	// settings are ignored. Default false. Mirrors sdk.d.ts v0.3.185 L5718.
	AllowAppleEvents *bool `json:"allowAppleEvents,omitempty"`
	// Limits says what the sandbox holds commands in: "all" (the default)
	// is the full sandbox; "network" (macOS only) holds them only in what
	// could reach the network and leaves files open, except for
	// filesystem.denyRead, denyWrite and Read and Edit deny rules. Where
	// there are managed settings, --settings and user settings cannot set
	// "network". Files stay closed where any settings say "all", list
	// credentials.files, set credentials.preset or
	// blockReadsOutsideWorkingDirectories, or where --settings sets Enabled
	// without it (sdk.d.ts v0.3.353 L10676).
	Limits SettingsSandboxLimits `json:"limits,omitempty"`
	// Credentials protects credential files/directories and environment
	// variables from sandboxed commands. Mirrors sdk.d.ts v0.3.195 L5822.
	Credentials *SettingsSandboxCredentials `json:"credentials,omitempty"`
	Extra       map[string]interface{}      `json:"-"`
}

// SettingsSandboxCredentialsPreset selects the built-in list of credential
// stores the sandbox keeps unreadable.
type SettingsSandboxCredentialsPreset string

const (
	// SettingsSandboxCredentialsPresetStandard denies the known stores as
	// filesystem.denyRead would, so filesystem.allowRead can open one again;
	// ~/.ssh's known_hosts, allowed_signers and *.pub files stay readable. In
	// managed settings it also keeps users from setting
	// filesystem.disabled. Environment variables, the macOS Keychain and
	// Windows Credential Manager are not covered.
	SettingsSandboxCredentialsPresetStandard SettingsSandboxCredentialsPreset = "standard"
	// SettingsSandboxCredentialsPresetNone turns the list off.
	SettingsSandboxCredentialsPresetNone SettingsSandboxCredentialsPreset = "none"
)

// SettingsSandboxCredentials configures credential protection inside the
// sandbox.
type SettingsSandboxCredentials struct {
	// Files are credential files or directories to protect. "deny" blocks
	// reads inside the sandbox; "mask" substitutes a sentinel inside the
	// sandbox (whole-file, or per-Extract capture) and injects the real value
	// at the proxy. On macOS and Windows "mask" degrades to "deny".
	Files []SettingsSandboxCredentialFile `json:"files,omitempty"`
	// Preset says whether sandboxed commands are kept from reading the
	// known credential stores (SSH, AWS, Google Cloud, Azure, Okta, Vault,
	// Terraform, GnuPG and Claude Code's sign-in tokens) in their default
	// places. Empty leaves it unset, and the CLI then applies standard, but
	// only an explicit standard in managed settings keeps users from setting
	// filesystem.disabled. An unknown value makes the CLI reject the whole
	// settings source. Ignored from project settings (sdk.d.ts v0.3.346
	// L10150).
	Preset SettingsSandboxCredentialsPreset `json:"preset,omitempty"`
	// EnvVars are environment variables to protect. "deny" unsets the
	// variable for sandboxed commands; "mask" substitutes a sentinel inside
	// the sandbox and injects the real value at the proxy.
	EnvVars []SettingsSandboxCredentialEnvVar `json:"envVars,omitempty"`
	// AllowPlaintextInject allows sentinel->real substitution on the
	// plain-HTTP proxy path. Defaults to false: without TLS termination the
	// upstream identity is unverified and the credential travels in
	// cleartext. Set only for trusted-network test fixtures. Only honored
	// from user, managed/policy, or CLI (--settings) settings — project
	// settings are ignored (sdk.d.ts v0.3.201).
	AllowPlaintextInject *bool `json:"allowPlaintextInject,omitempty"`
	// AWSPairs groups masked env vars into AWS credential pairs for SigV4
	// re-signing when the variable names are non-standard; the conventional
	// AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY / AWS_SESSION_TOKEN trio pairs
	// automatically when masked. Only honored from user, managed/policy, or
	// CLI (--settings) settings — project settings are ignored (sdk.d.ts
	// v0.3.226 L6510).
	AWSPairs []SettingsSandboxCredentialAWSPair `json:"awsPairs,omitempty"`
	// SigV4 sets the policy for AWS SigV4 request shapes the proxy cannot
	// re-sign when they reference a masked credential pair. Only honored from
	// user, managed/policy, or CLI (--settings) settings — project settings are
	// ignored (sdk.d.ts v0.3.226 L6527).
	SigV4 *SettingsSandboxCredentialSigV4 `json:"sigv4,omitempty"`
}

// SettingsSandboxCredentialAWSPair names the masked env vars that make up one
// AWS credential pair, so the proxy can re-sign SigV4 requests that were signed
// inside the sandbox with sentinel values.
//
// A member is only usable when its variable is forwarded as a whole-value
// "mask" entry: an entry carrying Extract or Decode does not qualify, since
// re-signing needs the whole real value. A pair whose key id or secret member
// is unusable never re-signs — it is dropped, unless it names a conventional
// AWS variable, in which case it is forwarded as an inert suppressor so
// implicit auto-pairing stays overridden. A pair whose only unusable member is
// the session token still re-signs, without an x-amz-security-token.
type SettingsSandboxCredentialAWSPair struct {
	// AccessKeyIDVar is the masked env var holding the AWS access key id.
	AccessKeyIDVar string `json:"accessKeyIdVar"`
	// SecretAccessKeyVar is the masked env var holding the AWS secret access
	// key.
	SecretAccessKeyVar string `json:"secretAccessKeyVar"`
	// SessionTokenVar is the masked env var holding the AWS session token, for
	// temporary credentials. When set, the proxy sends the real token as
	// x-amz-security-token on re-signed requests and adds it to the signed
	// header set if the client did not.
	SessionTokenVar string `json:"sessionTokenVar,omitempty"`
}

// SettingsSandboxCredentialSigV4 holds the per-shape policies for SigV4
// requests the proxy cannot re-sign. Each is "deny" (the default, fail closed)
// or "passthrough" (forward unre-signed, which the upstream will reject).
type SettingsSandboxCredentialSigV4 struct {
	// Streaming covers aws-chunked uploads (x-amz-content-sha256:
	// STREAMING-*): per-chunk signatures chain off the seed signature, so
	// re-signing would mean rewriting the body. "deny" fails closed with a 403.
	Streaming string `json:"streaming,omitempty"`
	// Presigned covers presigned URLs (X-Amz-Algorithm/X-Amz-Signature in the
	// query, no Authorization header) — the signature lives in the URL itself.
	Presigned string `json:"presigned,omitempty"`
	// SigV4A covers SigV4A (AWS4-ECDSA-P256-SHA256) asymmetric signatures:
	// there is no shared-key HMAC to recompute.
	SigV4A string `json:"sigv4a,omitempty"`
}

// SettingsSandboxCredentialFile protects a single credential file or directory.
type SettingsSandboxCredentialFile struct {
	// Path is the credential file or directory. Same resolution as
	// sandbox.filesystem.* paths: absolute, ~ expanded, or relative to the
	// settings file root.
	Path string `json:"path"`
	// Mode is the access mode for this path. "deny" blocks reads inside the
	// sandbox; "mask" shows sandboxed commands a sentinel-substituted copy
	// (whole-file, or only the spans captured by Extract) and the host proxy
	// swaps sentinel->real on egress to InjectHosts. On macOS and Windows
	// "mask" currently degrades to "deny" (sdk.d.ts v0.3.226 L6444).
	Mode string `json:"mode"`
	// Extract is an optional regex for structured masking. Applied globally to
	// the file; capture group 1 of each match is a credential value and only
	// those spans become sentinels, so a tool that parses the file (.netrc,
	// JSON, YAML) still succeeds. Without it the whole file content becomes one
	// sentinel. Accepted but ignored for "deny".
	Extract string `json:"extract,omitempty"`
	// OnExtractNoMatch governs the case where Extract matches nothing — or,
	// with Decode, where no candidate verifies. "warn" (default) leaves the
	// file readable as-is (fail-open, for credentials that may legitimately be
	// absent); "deny" degrades the entry to mode "deny" (fail-closed), and is
	// treated as "error" under sandbox.filesystem.disabled since read-denies
	// are dropped there; "error" aborts at sandbox setup.
	OnExtractNoMatch string `json:"onExtractNoMatch,omitempty"`
	// Decode names an encoded-credential format for "mask" mode. "jwt" locates
	// candidates with a built-in JWT regex (or Extract, if set), verifies they
	// really are JWTs, and swaps in a structurally valid fake so client-side
	// token parsing inside the sandbox keeps working.
	Decode string `json:"decode,omitempty"`
	// MaskClaims names top-level payload claims to mask inside each decoded
	// value instead of replacing the whole token; the token is rebuilt around
	// the modified payload so non-secret claims keep reading. Requires Decode.
	MaskClaims []string `json:"maskClaims,omitempty"`
	// MaskDuplicates also replaces verbatim occurrences of each captured value
	// outside the matched spans — for a secret repeated where the regex does
	// not reach. Matches raw substrings, so short or common values can corrupt
	// unrelated content; meant for long, high-entropy secrets. Defaults false.
	MaskDuplicates *bool `json:"maskDuplicates,omitempty"`
	// InjectHosts optionally narrows where the proxy substitutes this
	// credential. Only meaningful for "mask". If unset, defaults to
	// network.allowedDomains — injected at every reachable host. Each entry
	// must be reachable via network.allowedDomains.
	InjectHosts []string `json:"injectHosts,omitempty"`
}

// SettingsSandboxCredentialEnvVar protects a single environment variable.
type SettingsSandboxCredentialEnvVar struct {
	// Name is the environment variable name.
	Name string `json:"name"`
	// Mode is the access mode for this variable. "deny" unsets the variable
	// for sandboxed commands; "mask" shows sandboxed commands a sentinel
	// value and the host proxy swaps sentinel->real on egress to
	// InjectHosts (sdk.d.ts v0.3.201).
	Mode string `json:"mode"`
	// Extract is an optional regex for structured masking. Applied globally to
	// the value; capture group 1 of each match is a credential value and only
	// those spans become sentinels, so a composite value (a DATABASE_URL
	// connection string, a KEY:SECRET pair) still parses inside the sandbox.
	// Without it the whole value becomes one sentinel. Cannot be combined with
	// Decode — the decode path never consults it.
	Extract string `json:"extract,omitempty"`
	// OnExtractNoMatch governs the case where Extract matches nothing. "warn"
	// (default) lets the variable through unmasked (fail-open); "deny" unsets
	// it inside the sandbox (fail-closed); "error" aborts at sandbox setup.
	// Only meaningful when Mode is "mask" and Extract is set without Decode: a
	// mask entry carrying Decode takes the decode path and never consults this
	// field, so "deny" and "error" are rejected there and only "warn" is
	// accepted.
	OnExtractNoMatch string `json:"onExtractNoMatch,omitempty"`
	// Decode names an encoded-credential format for "mask" mode. "jwt"
	// verifies the whole value really is a JWT and swaps in a structurally
	// valid fake so client-side token parsing inside the sandbox keeps
	// working; a value that does not verify is left unmasked with a stderr
	// warning. Cannot be combined with Extract.
	Decode string `json:"decode,omitempty"`
	// MaskClaims names top-level payload claims to mask inside the decoded
	// value instead of replacing the whole token; the token is rebuilt around
	// the modified payload so claim-reading clients keep working. Requires
	// Decode.
	MaskClaims []string `json:"maskClaims,omitempty"`
	// InjectHosts optionally narrows where the proxy substitutes this
	// credential. Only meaningful when Mode is "mask"; accepted but ignored
	// for "deny". If unset, defaults to network.allowedDomains — the
	// credential is injected at every reachable host, except a masked AWS
	// secret key that signs requests, which with no list is never injected.
	// Each entry must be reachable via network.allowedDomains (sdk.d.ts
	// v0.3.330 L9682).
	InjectHosts []string `json:"injectHosts,omitempty"`
}

func (s SettingsSandbox) MarshalJSON() ([]byte, error) {
	type alias SettingsSandbox
	base, err := json.Marshal(alias(s))
	if err != nil {
		return nil, err
	}
	if len(s.Extra) == 0 {
		return base, nil
	}
	var obj map[string]interface{}
	if err := json.Unmarshal(base, &obj); err != nil {
		return nil, err
	}
	for k, v := range s.Extra {
		obj[k] = v
	}
	return json.Marshal(obj)
}

type SettingsSandboxNetwork struct {
	// Covers (macOS only) says what the network rules hold: "commands" (the
	// default) holds sandboxed commands; "everything" also turns the sandbox
	// on unless Enabled is false and holds WebFetch, Claude in Chrome,
	// language servers and plugin programs to AllowedDomains. Hook commands,
	// MCP servers and sign-in helpers are never held. A program has to honor
	// HTTPS_PROXY. Takes effect at the next start. A project-settings value
	// counts only where those files also set Enabled and Covers "everything",
	// in a trusted folder, and nothing above sets up or locks the sandbox
	// (sdk.d.ts v0.3.353 L10309).
	Covers         SettingsSandboxNetworkCovers `json:"covers,omitempty"`
	AllowedDomains []string                     `json:"allowedDomains,omitempty"`
	DeniedDomains  []string                     `json:"deniedDomains,omitempty"`
	// Allow lists what sandboxed commands may reach without a prompt: whole
	// domains, or parts of one. A request to a domain that only narrower
	// entries name is asked about, even if AllowedDomains has it. macOS
	// only: on Linux and Windows the CLI drops allow and ask rules and keeps
	// only whole-domain deny rules, so use AllowedDomains there. A deny
	// beats an ask and an ask beats an allow, in any order and from any
	// settings. A rule narrower than a domain needs TLSTerminate from the
	// start of the session, else the whole domain is refused (sdk.d.ts
	// v0.3.353 L10321).
	Allow []SettingsSandboxNetworkRule `json:"allow,omitempty"`
	// Ask lists what is refused until allowed on a prompt. With
	// StrictAllowlist or AllowManagedDomainsOnly, or where nobody can be
	// asked, it stays refused. macOS only, as with Allow. Merged from all
	// settings sources (sdk.d.ts v0.3.353 L10342).
	Ask []SettingsSandboxNetworkRule `json:"ask,omitempty"`
	// Deny lists what is always refused. A rule naming only a domain is the
	// same as a DeniedDomains entry. Merged from all settings sources
	// (sdk.d.ts v0.3.353 L10389).
	Deny []SettingsSandboxNetworkRule `json:"deny,omitempty"`
	// TrustGitOverSSH (macOS only) lists git hosts, each an exact host and
	// port such as "github.com:22", where the network rules judge git over
	// SSH by repository: a fetch counts as a POST to git-upload-pack under
	// the repository's path, a push as one to git-receive-pack. It allows no
	// host by itself. List only hosts whose SSH and HTTPS repository paths
	// agree (GitHub and GitLab.com do). An entry counts only if every
	// settings source with rules on that host lists it too (sdk.d.ts
	// v0.3.353 L10436).
	TrustGitOverSSH         []string `json:"trustGitOverSsh,omitempty"`
	AllowManagedDomainsOnly *bool    `json:"allowManagedDomainsOnly,omitempty"`
	AllowUnixSockets        []string `json:"allowUnixSockets,omitempty"`
	AllowAllUnixSockets     *bool    `json:"allowAllUnixSockets,omitempty"`
	AllowLocalBinding       *bool    `json:"allowLocalBinding,omitempty"`
	// AllowLocalPorts (macOS only) lists localhost TCP ports sandboxed
	// commands can connect to directly. The sandbox does not filter what the
	// program on that port does for them. A local address in DeniedDomains
	// closes the port. Read from managed settings alone under
	// StrictAllowlist, AllowManagedDomainsOnly or a managed AllowLocalBinding
	// of false (sdk.d.ts v0.3.353 L10460).
	AllowLocalPorts []int    `json:"allowLocalPorts,omitempty"`
	AllowMachLookup []string `json:"allowMachLookup,omitempty"`
	HTTPProxyPort   *int     `json:"httpProxyPort,omitempty"`
	SocksProxyPort  *int     `json:"socksProxyPort,omitempty"`
	// StrictAllowlist, when true, makes the sandbox runtime deterministically
	// deny hosts not in AllowedDomains instead of prompting. Enforced for
	// sandboxed commands only — in-process tools such as WebFetch are not gated.
	// Honored only from user, managed/policy, or CLI (--settings) settings;
	// project settings are ignored. Mirrors sdk.d.ts v0.3.220 L6154.
	StrictAllowlist *bool `json:"strictAllowlist,omitempty"`
	// TLSTerminate enables in-process TLS termination so the per-request
	// filter can inspect HTTPS request bodies. Provide a CA cert+key, or
	// leave both empty so sandbox-runtime generates an ephemeral pair for
	// the session. Experimental. Mirrors sdk.d.ts v0.3.150 L5086.
	TLSTerminate *SettingsSandboxTLSTerminate `json:"tlsTerminate,omitempty"`
}

type SettingsSandboxFilesystem struct {
	AllowWrite                []string `json:"allowWrite,omitempty"`
	DenyWrite                 []string `json:"denyWrite,omitempty"`
	DenyRead                  []string `json:"denyRead,omitempty"`
	AllowRead                 []string `json:"allowRead,omitempty"`
	AllowManagedReadPathsOnly *bool    `json:"allowManagedReadPathsOnly,omitempty"`
	// Allow lists paths sandboxed commands may write, the same as
	// AllowWrite. It opens nothing a deny covers (sdk.d.ts v0.3.353
	// L10517).
	Allow []SettingsSandboxFilesystemRule `json:"allow,omitempty"`
	// Deny lists paths sandboxed commands may not read or write; a rule
	// with Access "write" leaves reads alone. Like DenyRead and DenyWrite,
	// except that on Linux nothing writable inside such a path can be read
	// either (sdk.d.ts v0.3.353 L10523).
	Deny []SettingsSandboxFilesystemRule `json:"deny,omitempty"`
	// Ask lists paths that stay closed to sandboxed commands until allowed
	// on a prompt, which comes after a command failed on the path and its
	// words or its error name it. On Windows, or where nobody can be asked,
	// the path stays closed. A yes opens the path for reading and writing,
	// but one to a project's entry lasts the session and opens no more than
	// would be open without the entry. A deny beats an ask, and an ask beats
	// an allow (sdk.d.ts v0.3.358 L10811).
	Ask []SettingsSandboxFilesystemRule `json:"ask,omitempty"`
	// Disabled (macOS and Linux/WSL only), when true, skips filesystem
	// isolation entirely while keeping network and seccomp isolation — sandboxed
	// commands get unrestricted host filesystem access; egress stays confined to
	// network.allowedDomains. Ignored on native Windows. Intended for egress-
	// control deployments. Honored only from user, managed/policy, or CLI
	// (--settings) settings; project settings are ignored. A managed
	// credentials preset of standard makes it managed-only. Mirrors sdk.d.ts
	// v0.3.220 L6205 and v0.3.346 L10144.
	Disabled *bool `json:"disabled,omitempty"`
}

type SettingsSandboxRipgrep struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

// SettingsSandboxTLSTerminate enables in-process TLS termination so the
// per-request filter can see HTTPS request bodies. Provide a CA cert+key, or
// omit both to have sandbox-runtime generate an ephemeral one for the session.
// Experimental. Mirrors sdk.d.ts v0.3.150 L5086-L5092.
type SettingsSandboxTLSTerminate struct {
	CACertPath string `json:"caCertPath,omitempty"`
	CAKeyPath  string `json:"caKeyPath,omitempty"`
	// ExcludeDomains are hosts whose HTTPS is left alone, for programs that
	// pin certificates or present their own. A request rule narrower than a
	// whole domain on one of them refuses the whole domain. Ignored on native
	// Windows (sdk.d.ts v0.3.353 L10482).
	ExcludeDomains []string `json:"excludeDomains,omitempty"`
	// OnlyWhereNeeded inspects HTTPS only where a network rule has to read or
	// ask about requests, or a masked credential can be sent; other allowed
	// hosts pass through untouched, so WebSockets and programs with their own
	// certificate authorities work there. Their Host header is not checked,
	// so a command can reach another host on the same servers. Where managed
	// settings set sandbox.network, only they can turn this on. Default
	// false. Ignored on native Windows (sdk.d.ts v0.3.353 L10486).
	OnlyWhereNeeded *bool `json:"onlyWhereNeeded,omitempty"`
	// ExtraCACertPaths are PEM files of certificate authorities sandboxed
	// commands trust too. Ignored on native Windows (sdk.d.ts v0.3.353
	// L10490).
	ExtraCACertPaths []string `json:"extraCaCertPaths,omitempty"`
}

// SettingsSandboxNetworkCovers says what sandbox.network's rules hold.
type SettingsSandboxNetworkCovers string

const (
	// SettingsSandboxNetworkCoversCommands holds sandboxed commands only. The
	// CLI's default.
	SettingsSandboxNetworkCoversCommands SettingsSandboxNetworkCovers = "commands"
	// SettingsSandboxNetworkCoversEverything (macOS only) also holds
	// WebFetch, Claude in Chrome, language servers and plugin programs.
	SettingsSandboxNetworkCoversEverything SettingsSandboxNetworkCovers = "everything"
)

// SettingsSandboxNetworkYesLasts says how long a yes on an ask rule's prompt
// lasts. A yes is never saved.
type SettingsSandboxNetworkYesLasts string

const (
	// SettingsSandboxNetworkYesLastsRequest covers the one request.
	SettingsSandboxNetworkYesLastsRequest SettingsSandboxNetworkYesLasts = "request"
	// SettingsSandboxNetworkYesLastsSession covers the rest of the session.
	// A yes to a whole domain always lasts the session.
	SettingsSandboxNetworkYesLastsSession SettingsSandboxNetworkYesLasts = "session"
)

// SettingsSandboxLimits says what the sandbox holds commands in.
type SettingsSandboxLimits string

const (
	// SettingsSandboxLimitsAll is the full sandbox. The CLI's default.
	SettingsSandboxLimitsAll SettingsSandboxLimits = "all"
	// SettingsSandboxLimitsNetwork (macOS only) holds commands only in what
	// could reach the network.
	SettingsSandboxLimitsNetwork SettingsSandboxLimits = "network"
)

// SettingsSandboxFilesystemAccess narrows a filesystem deny or ask rule.
type SettingsSandboxFilesystemAccess string

// SettingsSandboxFilesystemAccessWrite makes a deny or ask rule leave reads
// alone.
const SettingsSandboxFilesystemAccessWrite SettingsSandboxFilesystemAccess = "write"

// SettingsSandboxFilesystemYesLasts says how long a yes on a filesystem ask
// rule's prompt lasts.
type SettingsSandboxFilesystemYesLasts string

// SettingsSandboxFilesystemYesLastsSession makes a yes cover the session. A
// yes is never saved.
const SettingsSandboxFilesystemYesLastsSession SettingsSandboxFilesystemYesLasts = "session"

// SettingsSandboxFilesystemRule is one sandbox.filesystem allow, ask or deny
// entry: a bare path or {"path": …, "access": …, "reason": …, "yesLasts": …}
// on the wire. This type always encodes the object form and decodes either,
// a bare string becoming Path alone.
//
// The CLI checks rule objects strictly: it silently drops an allow rule
// carrying Access, Reason or YesLasts, and widens a deny or ask rule it can't
// read to a full deny, so Reason or YesLasts on a write-only deny also closes
// reads.
type SettingsSandboxFilesystemRule struct {
	// Path is one path or several. Required: the CLI throws away the whole
	// sandbox block over a rule with no path, every other deny with it, so
	// MarshalJSON refuses one.
	Path []string `json:"-"`
	// Access "write" on a deny or ask rule leaves reads alone. Not valid on
	// allow rules, which have no access.
	Access SettingsSandboxFilesystemAccess `json:"access,omitempty"`
	// Reason says why, for the prompt. Not shown from a project's settings.
	// Ask rules only.
	Reason string `json:"reason,omitempty"`
	// YesLasts is how long a yes on the prompt lasts. Ask rules only.
	YesLasts SettingsSandboxFilesystemYesLasts `json:"yesLasts,omitempty"`
}

// MarshalJSON emits the object form of a filesystem rule.
func (r SettingsSandboxFilesystemRule) MarshalJSON() ([]byte, error) {
	if len(r.Path) == 0 {
		return nil, errors.New("sandbox filesystem rule needs a path")
	}
	type alias SettingsSandboxFilesystemRule
	return json.Marshal(struct {
		Path sandboxStringOrList `json:"path"`
		alias
	}{r.Path, alias(r)})
}

// UnmarshalJSON decodes a filesystem rule given as a bare path or an object.
func (r *SettingsSandboxFilesystemRule) UnmarshalJSON(data []byte) error {
	switch {
	case len(data) > 0 && data[0] == '"':
		var path string
		if err := json.Unmarshal(data, &path); err != nil {
			return err
		}
		*r = SettingsSandboxFilesystemRule{Path: []string{path}}
		return nil

	case len(data) > 0 && data[0] == '{':
		type alias SettingsSandboxFilesystemRule
		var obj struct {
			Path sandboxStringOrList `json:"path"`
			alias
		}
		if err := json.Unmarshal(data, &obj); err != nil {
			return fmt.Errorf("decode sandbox filesystem rule: %w", err)
		}
		*r = SettingsSandboxFilesystemRule(obj.alias)
		r.Path = obj.Path
		return nil
	}

	return fmt.Errorf("sandbox filesystem rule must be a string or an "+
		"object, got %s", data)
}

// SettingsSandboxNetworkAccess narrows a network rule to reads or writes. A
// read is a GET or HEAD request with no body; anything else is a write.
type SettingsSandboxNetworkAccess string

const (
	// SettingsSandboxNetworkAccessRead makes an allow rule allow reads
	// alone. Valid on allow rules only.
	SettingsSandboxNetworkAccessRead SettingsSandboxNetworkAccess = "read"
	// SettingsSandboxNetworkAccessWrite makes an ask or deny rule leave
	// reads alone. Valid on ask and deny rules only.
	SettingsSandboxNetworkAccessWrite SettingsSandboxNetworkAccess = "write"
)

// SettingsSandboxNetworkRule is one sandbox.network allow, ask or deny entry.
//
// On the wire an entry is either a bare domain string or an object. This
// type always encodes the object form, which the CLI reads the same way, and
// decodes either: a bare string becomes a rule whose Domain holds it alone.
//
// The CLI checks rule objects strictly and does not reject a session over
// one it can't read: it disables such an allow rule and widens such an ask
// or deny rule to the whole domain. So a field set on the wrong kind of rule
// (Unless, Reason, YesLasts or YesCovers on an allow rule, AccessRead on a
// deny rule) changes what the rule does rather than failing. So does a key
// the CLI is too old to know.
type SettingsSandboxNetworkRule struct {
	// Domain is one domain or several, each written as in AllowedDomains. In
	// ask and deny rules a * can stand anywhere. Required: MarshalJSON
	// refuses a rule without one, since the CLI reads a missing domain as
	// every host.
	Domain []string `json:"-"`
	// Access narrows what the rule covers. Empty covers reads and writes.
	Access SettingsSandboxNetworkAccess `json:"access,omitempty"`
	// Path names which requests, such as "/api/**". It covers what is under
	// it, but a glob in an allow rule or in Unless matches exactly. It is
	// compared decoded, case-insensitively and without the query. Empty
	// means every path.
	Path []string `json:"-"`
	// When is a condition in a subset of CEL over request_method,
	// request_host, request_port, request_path, request_query and
	// request_headers. One that fails to run refuses the request.
	When string `json:"when,omitempty"`
	// Unless lists what an ask or deny rule leaves alone.
	Unless []SettingsSandboxNetworkException `json:"unless,omitempty"`
	// Reason says why, for Claude and for the prompt, which shows its first
	// sentence. Ask and deny rules only.
	Reason string `json:"reason,omitempty"`
	// YesLasts is how long a yes on the prompt lasts. Ask rules only.
	YesLasts SettingsSandboxNetworkYesLasts `json:"yesLasts,omitempty"`
	// YesCovers widens a yes on an ask rule with Access or Path: it covers
	// every HTTPS request with the same host and method under one of these
	// paths, with any query. A * alone stands for the one segment asked
	// about, so "/buckets/*" asks once per bucket, and the longest match
	// counts. Each path starts with /. Ignored where another rule also asks,
	// with YesLasts "request", or with Mutations. Empty covers the one URL,
	// query included. A CLI older than 2.1.358 widens a rule carrying it to
	// the whole domain (sdk.d.ts v0.3.358 L10663).
	YesCovers []string `json:"-"`
}

// MarshalJSON emits the object form of a network rule.
func (r SettingsSandboxNetworkRule) MarshalJSON() ([]byte, error) {
	if len(r.Domain) == 0 {
		return nil, errors.New("sandbox network rule needs a domain")
	}
	type alias SettingsSandboxNetworkRule
	return json.Marshal(struct {
		Domain    sandboxStringOrList `json:"domain"`
		Path      sandboxStringOrList `json:"path,omitempty"`
		YesCovers sandboxStringOrList `json:"yesCovers,omitempty"`
		alias
	}{r.Domain, r.Path, r.YesCovers, alias(r)})
}

// UnmarshalJSON decodes a network rule given as a bare domain or an object.
func (r *SettingsSandboxNetworkRule) UnmarshalJSON(data []byte) error {
	switch {
	case len(data) > 0 && data[0] == '"':
		var domain string
		if err := json.Unmarshal(data, &domain); err != nil {
			return err
		}
		*r = SettingsSandboxNetworkRule{Domain: []string{domain}}
		return nil

	case len(data) > 0 && data[0] == '{':
		type alias SettingsSandboxNetworkRule
		var obj struct {
			Domain    sandboxStringOrList `json:"domain"`
			Path      sandboxStringOrList `json:"path"`
			YesCovers sandboxStringOrList `json:"yesCovers"`
			alias
		}
		if err := json.Unmarshal(data, &obj); err != nil {
			return fmt.Errorf("decode sandbox network rule: %w", err)
		}
		*r = SettingsSandboxNetworkRule(obj.alias)
		r.Domain, r.Path, r.YesCovers = obj.Domain, obj.Path, obj.YesCovers
		return nil
	}

	// null included: zeroing it would re-encode as a rule on every host.
	return fmt.Errorf("sandbox network rule must be a string or an "+
		"object, got %s", data)
}

// SettingsSandboxNetworkException is one entry of a network rule's Unless
// list. On the wire it is a bare path string or an object; this type encodes
// the object form and decodes either, a bare string becoming Path alone.
type SettingsSandboxNetworkException struct {
	// Domain narrows the exception to some of the rule's domains. Empty
	// means all of them.
	Domain []string `json:"-"`
	// Path names which requests, as on SettingsSandboxNetworkRule.
	Path []string `json:"-"`
	// When is a CEL condition, as on SettingsSandboxNetworkRule.
	When string `json:"when,omitempty"`
	// Mutations matches a plain GraphQL POST whose mutations are all on this
	// list, so an empty non-nil slice matches queries. A request that could
	// hide a mutation is refused.
	Mutations []string `json:"mutations,omitempty"`
}

// MarshalJSON emits the object form of a network rule exception.
func (e SettingsSandboxNetworkException) MarshalJSON() ([]byte, error) {
	// The CLI reads {} as exempting every request from the rule.
	if len(e.Domain) == 0 && len(e.Path) == 0 && e.When == "" &&
		e.Mutations == nil {

		return nil, errors.New("sandbox network rule exception " +
			"names nothing to exempt")
	}
	type alias SettingsSandboxNetworkException
	out := struct {
		Domain    sandboxStringOrList `json:"domain,omitempty"`
		Path      sandboxStringOrList `json:"path,omitempty"`
		Mutations *[]string           `json:"mutations,omitempty"`
		alias
	}{Domain: e.Domain, Path: e.Path, alias: alias(e)}
	// An empty list is meaningful (match queries only), so keep it on the
	// wire rather than let omitempty drop it.
	if e.Mutations != nil {
		out.Mutations = &e.Mutations
	}
	return json.Marshal(out)
}

// UnmarshalJSON decodes an exception given as a bare path or an object.
func (e *SettingsSandboxNetworkException) UnmarshalJSON(data []byte) error {
	switch {
	case len(data) > 0 && data[0] == '"':
		var path string
		if err := json.Unmarshal(data, &path); err != nil {
			return err
		}
		*e = SettingsSandboxNetworkException{Path: []string{path}}
		return nil

	case len(data) > 0 && data[0] == '{':
		type alias SettingsSandboxNetworkException
		var obj struct {
			Domain sandboxStringOrList `json:"domain"`
			Path   sandboxStringOrList `json:"path"`
			alias
		}
		if err := json.Unmarshal(data, &obj); err != nil {
			return fmt.Errorf("decode sandbox network rule exception: %w",
				err)
		}
		*e = SettingsSandboxNetworkException(obj.alias)
		e.Domain, e.Path = obj.Domain, obj.Path
		return nil
	}

	// null included: zeroing it would re-encode as {}, which exempts every
	// request from the rule.
	return fmt.Errorf("sandbox network rule exception must be a string or "+
		"an object, got %s", data)
}

// sandboxStringOrList is the `string | [string, ...string[]]` the sandbox
// rules use for domains and paths. One entry encodes as a plain string, more
// as a list; either decodes, and null decodes to nil.
type sandboxStringOrList []string

func (l sandboxStringOrList) MarshalJSON() ([]byte, error) {
	if len(l) == 1 {
		return json.Marshal(l[0])
	}
	return json.Marshal([]string(l))
}

func (l *sandboxStringOrList) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*l = nil
		return nil
	}
	if len(data) > 0 && data[0] == '"' {
		var one string
		if err := json.Unmarshal(data, &one); err != nil {
			return err
		}
		*l = sandboxStringOrList{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return fmt.Errorf("want a string or a list of strings: %w", err)
	}
	*l = many
	return nil
}

// SandboxSettings configures sandbox behavior.
type SandboxSettings struct {
	// Enabled enables sandbox mode for command execution.
	Enabled bool
	// AutoAllowBashIfSandboxed auto-approves bash commands when sandbox is enabled.
	AutoAllowBashIfSandboxed bool
	// ExcludedCommands are commands that always bypass sandbox restrictions.
	ExcludedCommands []string
	// AllowUnsandboxedCommands allows the model to request running commands outside sandbox.
	AllowUnsandboxedCommands bool
	// Network configures network-specific sandbox settings.
	Network *NetworkSandboxSettings
	// IgnoreViolations configures which sandbox violations to ignore.
	IgnoreViolations *SandboxIgnoreViolations
	// EnableWeakerNestedSandbox enables a weaker nested sandbox for compatibility.
	EnableWeakerNestedSandbox bool
}

// NetworkSandboxSettings configures network-specific sandbox behavior.
type NetworkSandboxSettings struct {
	// AllowLocalBinding allows processes to bind to local ports.
	AllowLocalBinding bool
	// AllowUnixSockets lists Unix socket paths that processes can access.
	AllowUnixSockets []string
	// AllowAllUnixSockets allows access to all Unix sockets.
	AllowAllUnixSockets bool
	// HttpProxyPort is the HTTP proxy port for network requests.
	HttpProxyPort *int
	// SocksProxyPort is the SOCKS proxy port for network requests.
	SocksProxyPort *int
}

// SandboxIgnoreViolations configures which sandbox violations to ignore.
type SandboxIgnoreViolations struct {
	// File lists file path patterns to ignore violations for.
	File []string
	// Network lists network patterns to ignore violations for.
	Network []string
}

// PluginTypeLocal is the only supported PluginConfig.Type: a plugin loaded
// from a directory on this machine.
const PluginTypeLocal = "local"

// PluginDelivery selects how Options.Plugins reach the Claude Code process.
type PluginDelivery string

const (
	// PluginDeliveryArgv passes one --plugin-dir flag per plugin. It is the
	// default and works with any Claude Code version, at the cost of a command
	// line that grows with the plugin count.
	PluginDeliveryArgv PluginDelivery = "argv"

	// PluginDeliveryInitialize sends the list over stdin in the initialize
	// request and launches Claude Code with --await-initialize.
	//
	// Requires Claude Code 2.1.261 or newer; an older binary does not
	// recognize --await-initialize and exits at startup with an unknown-option
	// error. That failure is why PluginDeliveryArgv remains the default.
	// SDKControlInitializeResponse.PluginsApplied reports whether the listed
	// plugins are in fact loaded.
	PluginDeliveryInitialize PluginDelivery = "initialize"
)

// MCPServersDelivery selects how Options.MCPServers reach the Claude Code
// process.
type MCPServersDelivery string

const (
	// MCPServersDeliveryArgv passes the servers as --mcp-config flags. It is
	// the default and works with any Claude Code version, but it puts each
	// server's env and headers on the command line, where other users of the
	// machine can read them. The TS SDK switched its default to initialize
	// in v0.3.337 (sdk.d.ts L2146); this SDK has not yet, since it never
	// bundles a Claude Code new enough for that path (#360).
	MCPServersDeliveryArgv MCPServersDelivery = "argv"

	// MCPServersDeliveryInitialize sends the servers over stdin in the
	// initialize request and launches Claude Code with --await-initialize,
	// so env and headers stay off the command line.
	//
	// Requires Claude Code 2.1.326 or newer. One older than 2.1.261 exits
	// at startup on the unknown flag; one in between starts without the
	// servers, and Connect fails with *ErrMCPServersNotDelivered rather than
	// run a session missing them. A false MCPServersApplied on
	// Stream.InitializationResult is not an error (the TS SDK only warns on
	// it), so check it yourself; true means the process took the servers at
	// launch, not that each one connected.
	//
	// A launch given --sdk-url through ExtraArgs still uses --mcp-config,
	// because that session cannot read the request at launch. A custom
	// Transport only gets MCPServers in the initialize request under this
	// delivery, and must then launch the CLI with --await-initialize itself.
	MCPServersDeliveryInitialize MCPServersDelivery = "initialize"
)

// SettingsDelivery selects how Options.Settings reach the Claude Code process.
type SettingsDelivery string

const (
	// SettingsDeliveryArgv passes the settings as one --settings flag. It is
	// the default and works with any Claude Code version, but other users of
	// the machine can read the command line, and settings can hold
	// credentials (Env). The TS SDK deprecates leaving its option unset and
	// will default to initialize (sdk.d.ts v0.3.346 L2532); this SDK keeps
	// argv for the same reason as MCPServersDeliveryArgv.
	SettingsDeliveryArgv SettingsDelivery = "argv"

	// SettingsDeliveryInitialize sends the settings over stdin in the
	// initialize request and launches Claude Code with
	// --initialize-fields=settings and --await-initialize, keeping them off
	// its command line. Claude Code still hands them to a Claude Code process
	// it starts itself, on that process's command line.
	//
	// Requires Claude Code 2.1.327 or newer; an older one exits at startup on
	// the unknown flag. Connect fails with *ErrSettingsNotDelivered unless the
	// process confirms it took the settings, so no prompt or control request
	// runs under settings it didn't apply.
	//
	// A launch given --sdk-url through ExtraArgs keeps --settings. Use
	// SettingsDeliveryArgv for launches that end under this delivery: --bg
	// or --worktree --tmux in ExtraArgs (the settings go unread), and a
	// --settings of your own in ExtraArgs, which Claude Code refuses beside
	// settings on stdin. A custom Transport only gets Settings in the
	// initialize request under this delivery, and must then launch the CLI
	// with --initialize-fields=settings and --await-initialize itself.
	SettingsDeliveryInitialize SettingsDelivery = "initialize"
)

// usesInitializeSettingsDelivery reports whether Settings travel in the
// initialize request. A settings file path always stays on argv. The TS SDK
// merges its sandbox option into these same settings; whatever makes
// Options.Sandbox reach the CLI (#301) has to do the same on both paths,
// since the CLI refuses a --settings flag beside settings on stdin.
func (o *Options) usesInitializeSettingsDelivery() bool {
	return o.SettingsDelivery == SettingsDeliveryInitialize &&
		o.Settings != nil && o.SettingsPath == "" && !o.hasSDKURLArg()
}

// usesInitializeMCPServersDelivery reports whether MCPServers travel in the
// initialize request. As with plugins, the launch flags and the request field
// both derive from this so they cannot disagree.
func (o *Options) usesInitializeMCPServersDelivery() bool {
	return o.MCPServersDelivery == MCPServersDeliveryInitialize &&
		len(o.MCPServers) > 0 && !o.hasSDKURLArg()
}

// hasSDKURLArg reports whether ExtraArgs passes --sdk-url, in either the
// bare-key or the key=value spelling the TS SDK also checks.
func (o *Options) hasSDKURLArg() bool {
	for key := range o.ExtraArgs {
		if key == "sdk-url" || strings.HasPrefix(key, "sdk-url=") {
			return true
		}
	}
	return false
}

// usesInitializePluginDelivery reports whether the plugin list travels in the
// initialize request rather than on the command line. Both the launch flag and
// the request field derive from this, so they cannot disagree: a CLI told to
// wait for a plugin list must receive one, and a list sent to a CLI that was
// not told to wait would load nothing.
func (o *Options) usesInitializePluginDelivery() bool {
	return o.PluginDelivery == PluginDeliveryInitialize && len(o.Plugins) > 0
}

// PluginConfig configures a plugin to load.
type PluginConfig struct {
	// Type must be PluginTypeLocal (only local plugins currently supported).
	Type string `json:"type"`
	// Path is the absolute or relative path to the plugin directory.
	Path string `json:"path"`
	// SkipMcpDiscovery, when true, loads skills/hooks/agents/commands from
	// this plugin but does NOT read its .mcp.json or manifest mcpServers.
	// Use when the SDK host owns this plugin's MCP connections.
	SkipMcpDiscovery bool `json:"skipMcpDiscovery,omitempty"`
}

// OutputFormat defines structured output format for agent results.
type OutputFormat struct {
	// Type must be "json_schema".
	Type string
	// Schema is the JSON schema for output validation.
	Schema interface{}
}

// TaskBudget configures the maximum task budget.
type TaskBudget struct {
	Total int `json:"total"`
}

// ToolsConfig configures available tools.
type ToolsConfig struct {
	// Type is "preset" for preset configuration.
	Type string
	// Preset is the preset name (e.g., "claude_code").
	Preset string
	// Tools is a list of specific tool names.
	Tools []string
}

// ThinkingConfig controls Claude's thinking/reasoning behavior.
//
// Type is one of "adaptive", "enabled", or "disabled". BudgetTokens applies only
// when Type is "enabled"; if nil, the CLI is told to use adaptive thinking. Display
// applies when Type is "adaptive" or "enabled" and is one of "summarized" or
// "omitted". ThinkingDisplayHighlights is NOT accepted here: the spawn-time
// --thinking-display flag takes only the first two (sdk.d.ts v0.3.278 L9204).
// See ThinkingDisplayHighlights.
type ThinkingConfig struct {
	Type         string          `json:"type"`
	BudgetTokens *int            `json:"budgetTokens,omitempty"`
	Display      ThinkingDisplay `json:"display,omitempty"`
}

// ThinkingDisplay controls how thinking blocks are surfaced to the client.
type ThinkingDisplay string

const (
	// ThinkingDisplaySummarized emits a short summary in place of raw thinking.
	ThinkingDisplaySummarized ThinkingDisplay = "summarized"
	// ThinkingDisplayOmitted suppresses thinking blocks entirely.
	ThinkingDisplayOmitted ThinkingDisplay = "omitted"
	// ThinkingDisplayHighlights returns one short title per stretch of
	// thinking, the API's thinking highlights, instead of a prose summary.
	//
	// It is accepted only mid-session, via Stream.SetMaxThinkingTokens with
	// WithThinkingDisplay. The spawn-time --thinking-display flag does not
	// take it, so setting it in ThinkingConfig hands the CLI a value it will
	// reject (sdk.d.ts v0.3.278 L2746 and L4779 for the accepted union,
	// L9204 for the spawn-time one that still excludes it).
	//
	// Even mid-session it is conditional: the API honors highlights only for
	// Claude Code sessions Anthropic hosts. Once the API rejects it, the
	// session sends ThinkingDisplayOmitted in its place. Current CLIs refuse
	// the request up front where they know it can't be sent; see
	// WithThinkingDisplay for the cases. Older CLIs accepted it anyway, so a
	// host that asked for highlights and saw no thinking text was looking at
	// the omitted fallback, not a bug.
	ThinkingDisplayHighlights ThinkingDisplay = "highlights"
)

// ThinkingAdaptive lets Claude decide when and how much to think.
func ThinkingAdaptive() *ThinkingConfig {
	return &ThinkingConfig{Type: "adaptive"}
}

// ThinkingEnabled enables thinking with a fixed token budget.
func ThinkingEnabled(budget int) *ThinkingConfig {
	return &ThinkingConfig{
		Type:         "enabled",
		BudgetTokens: &budget,
	}
}

// ThinkingDisabled disables extended thinking.
func ThinkingDisabled() *ThinkingConfig {
	return &ThinkingConfig{Type: "disabled"}
}

// EffortLevel controls how much thinking/reasoning Claude applies.
type EffortLevel string

const (
	// EffortLow applies minimal thinking for fastest responses.
	EffortLow EffortLevel = "low"
	// EffortMedium applies moderate thinking.
	EffortMedium EffortLevel = "medium"
	// EffortHigh applies deep reasoning.
	EffortHigh EffortLevel = "high"
	// EffortXHigh applies deeper reasoning than high. Supported on
	// Opus 4.7+.
	EffortXHigh EffortLevel = "xhigh"
	// EffortMax applies maximum effort. Supported on Opus 4.6+ and
	// Sonnet 4.6.
	EffortMax EffortLevel = "max"
)

// NewOptions creates a new Options with sensible defaults.
//
// Default model is "claude-sonnet-4-5-20250929".
// Default permission mode is PermissionModeDefault.
// Maps are initialized but empty.
func NewOptions() *Options {
	return &Options{
		Model:          "claude-sonnet-4-5-20250929",
		PermissionMode: PermissionModeDefault,
		Env:            make(map[string]string),
		Hooks:          make(map[HookType][]HookConfig),
		Agents:         make(map[string]AgentDefinition),
		MCPServers:     make(map[string]MCPServerConfig),
	}
}

// Option is a functional option for configuring a Client.
type Option func(*Options)

// WithSystemPrompt sets the system prompt sent to Claude.
func WithSystemPrompt(prompt string) Option {
	return func(o *Options) {
		o.SystemPrompt = prompt
	}
}

// WithModel specifies which Claude model to use.
//
// Common models:
// - claude-sonnet-4-5-20250929 (default, best balance)
// - claude-opus-4-5-20250929 (most capable)
// - claude-haiku-4-5-20250929 (fastest, cheapest)
func WithModel(model string) Option {
	return func(o *Options) {
		o.Model = model
	}
}

// WithMainAgent sets the agent to apply to the main thread.
func WithMainAgent(name string) Option {
	return func(o *Options) {
		o.MainAgent = name
	}
}

// WithPlanModeInstructions customizes the plan-mode workflow body.
func WithPlanModeInstructions(instructions string) Option {
	return func(o *Options) {
		o.PlanModeInstructions = instructions
	}
}

// WithTitle sets a custom session title.
func WithTitle(title string) Option {
	return func(o *Options) {
		o.Title = title
	}
}

// WithSkillsAllowlist limits main-session skills to the named allowlist.
func WithSkillsAllowlist(skills []string) Option {
	return func(o *Options) {
		o.Skills = skills
	}
}

// WithPromptSuggestions enables or disables next-prompt suggestion events.
func WithPromptSuggestions(enable bool) Option {
	return func(o *Options) {
		o.PromptSuggestions = &enable
	}
}

// WithAgentProgressSummaries enables or disables agent progress summary events.
// CLAUDE_CODE_DISABLE_AGENT_PROGRESS_SUMMARIES=1 in the CLI's environment
// turns summaries off even when this is true (sdk.d.ts v0.3.325 L2218).
func WithAgentProgressSummaries(enable bool) Option {
	return func(o *Options) {
		o.AgentProgressSummaries = &enable
	}
}

// WithForwardSubagentText enables or disables forwarding subagent text.
func WithForwardSubagentText(enable bool) Option {
	return func(o *Options) {
		o.ForwardSubagentText = &enable
	}
}

// WithVerbatimPrompts enables or disables Options.VerbatimPrompts.
func WithVerbatimPrompts(enable bool) Option {
	return func(o *Options) {
		o.VerbatimPrompts = enable
	}
}

// WithToolAliases sets the tool-name alias map (see Options.ToolAliases).
func WithToolAliases(aliases map[string]string) Option {
	return func(o *Options) {
		o.ToolAliases = aliases
	}
}

// WithCLIPath sets the path to the Claude Code CLI executable.
//
// If not specified, the CLI will be discovered from the system PATH.
func WithCLIPath(path string) Option {
	return func(o *Options) {
		o.CLIPath = path
	}
}

// WithTransport supplies a custom Transport implementation, bypassing the
// default subprocess. The transport's Connect method will be called by the
// client; do not call it yourself.
func WithTransport(t Transport) Option {
	return func(o *Options) {
		o.Transport = t
	}
}

// WithExtraArgs sets arbitrary Claude CLI flags appended after SDK-managed flags.
func WithExtraArgs(args map[string]*string) Option {
	return func(o *Options) {
		o.ExtraArgs = args
	}
}

// WithEnv adds environment variables for the CLI subprocess.
//
// Use this to set ANTHROPIC_API_KEY if not already in the environment.
func WithEnv(env map[string]string) Option {
	return func(o *Options) {
		if o.Env == nil {
			o.Env = make(map[string]string)
		}
		for k, v := range env {
			o.Env[k] = v
		}
	}
}

// WithPermissionMode sets the permission mode for tool execution.
func WithPermissionMode(mode PermissionMode) Option {
	return func(o *Options) {
		o.PermissionMode = mode
	}
}

// WithCanUseTool sets a callback for runtime permission decisions.
//
// This callback is invoked before each tool execution and can inspect
// the tool name and arguments to make allow/deny decisions.
func WithCanUseTool(fn CanUseToolFunc) Option {
	return func(o *Options) {
		o.CanUseTool = fn
	}
}

// WithPermissionPrompts sets who answers permission prompts.
// PermissionPromptsNone denies anything that would prompt and never invokes
// Options.CanUseTool. See Options.PermissionPrompts.
func WithPermissionPrompts(prompts PermissionPrompts) Option {
	return func(o *Options) {
		o.PermissionPrompts = prompts
	}
}

// WithOnElicitation registers a callback that handles MCP elicitation requests.
//
// If unset, the SDK auto-declines all elicitation requests.
func WithOnElicitation(fn OnElicitationFunc) Option {
	return func(o *Options) {
		o.OnElicitation = fn
	}
}

// WithOnUserDialog registers a callback that handles request_user_dialog
// control requests.
//
// If unset, the SDK answers every dialog as cancelled and the CLI applies
// each dialog's default behavior.
func WithOnUserDialog(fn OnUserDialogFunc) Option {
	return func(o *Options) {
		o.OnUserDialog = fn
	}
}

// WithSupportedDialogKinds declares the request_user_dialog dialog_kind values
// this consumer can render. Requires WithOnUserDialog; a non-empty list
// without the callback is rejected when the session initializes.
func WithSupportedDialogKinds(kinds ...string) Option {
	return func(o *Options) {
		o.SupportedDialogKinds = kinds
	}
}

// WithPerTaskStopAffordance declares whether this consumer renders a per-task
// stop control, which decides whether an interrupt spares background tasks or
// kills them. See Options.PerTaskStopAffordance.
func WithPerTaskStopAffordance(enabled bool) Option {
	return func(o *Options) {
		o.PerTaskStopAffordance = &enabled
	}
}

// WithAskWhenAutoModeCannotCheck sends calls auto mode could not check to
// CanUseTool instead of refusing them. See
// Options.AskWhenAutoModeCannotCheck.
func WithAskWhenAutoModeCannotCheck(enabled bool) Option {
	return func(o *Options) {
		o.AskWhenAutoModeCannotCheck = &enabled
	}
}

// WithGetHostAuthToken registers a callback that refreshes host auth tokens on
// CLI request.
//
// If unset, the SDK responds with an error to any host_auth_token_refresh
// control request.
func WithGetHostAuthToken(fn GetHostAuthTokenFunc) Option {
	return func(o *Options) {
		o.GetHostAuthToken = fn
	}
}

// WithHooks registers lifecycle callbacks.
//
// Example:
//
//	WithHooks(map[HookType][]HookConfig{
//	    HookTypePreToolUse: {
//	        {Matcher: "*", Callback: logToolUse},
//	    },
//	})
func WithHooks(hooks map[HookType][]HookConfig) Option {
	return func(o *Options) {
		o.Hooks = hooks
	}
}

// WithAgents defines specialized subagents for task delegation.
//
// Claude will automatically invoke the appropriate subagent based on
// task context and agent descriptions.
//
// Example:
//
//	WithAgents(map[string]AgentDefinition{
//	    "research": {
//	        Name: "research",
//	        Description: "Research specialist for deep equity analysis",
//	        Prompt: "You are a financial research expert...",
//	        Tools: []string{"fetch_research", "fetch_quote"},
//	    },
//	})
func WithAgents(agents map[string]AgentDefinition) Option {
	return func(o *Options) {
		o.Agents = agents
	}
}

// WithSessionOptions configures session behavior.
//
// Use this to resume existing sessions or fork from a checkpoint.
func WithSessionOptions(opts SessionOptions) Option {
	return func(o *Options) {
		o.SessionOptions = opts
	}
}

// WithResume resumes an existing session by ID.
//
// This is a convenience wrapper around WithSessionOptions.
func WithResume(sessionID string) Option {
	return func(o *Options) {
		o.SessionOptions.Resume = sessionID
	}
}

// WithForkSession creates a branch from an existing session.
//
// This is a convenience wrapper around WithSessionOptions.
func WithForkSession(sessionID string) Option {
	return func(o *Options) {
		o.SessionOptions.ForkFrom = sessionID
	}
}

// WithForkOnResume forks to a new session ID when resuming.
func WithForkOnResume(fork bool) Option {
	return func(o *Options) {
		o.SessionOptions.ForkSession = fork
	}
}

// WithResumeSessionAt resumes a session at a specific message UUID.
func WithResumeSessionAt(messageUUID string) Option {
	return func(o *Options) {
		o.SessionOptions.ResumeSessionAt = messageUUID
	}
}

// WithResumeDropsTurn arms the fork-point guard for a truncating
// WithResumeSessionAt resume: messageUUID is the prompt UUID of the turn being
// discarded, and the CLI refuses the resume if anything else falls in the
// discarded range. See SessionOptions.ResumeDropsTurn for the refusal contract.
func WithResumeDropsTurn(messageUUID string) Option {
	return func(o *Options) {
		o.SessionOptions.ResumeDropsTurn = messageUUID
	}
}

// WithMCPServers configures MCP servers for custom tool integration.
func WithMCPServers(servers map[string]MCPServerConfig) Option {
	return func(o *Options) {
		o.MCPServers = servers
	}
}

// WithMcpServer adds an in-process MCP server.
//
// In-process MCP servers run within the SDK process. Tool calls are routed
// through the control channel rather than spawning separate processes.
// This is useful for defining custom tools without building separate binaries.
//
// Example:
//
//	server := claudeagent.CreateMcpServer(claudeagent.McpServerOptions{
//	    Name: "calculator",
//	})
//	claudeagent.AddTool(server, claudeagent.ToolDef{
//	    Name:        "add",
//	    Description: "Add two numbers",
//	}, addHandler)
//
//	client, _ := claudeagent.NewClient(
//	    claudeagent.WithMcpServer("calculator", server),
//	)
func WithMcpServer(name string, server *McpServer) Option {
	return func(o *Options) {
		if o.SDKMcpServers == nil {
			o.SDKMcpServers = make(map[string]*McpServer)
		}
		o.SDKMcpServers[name] = server
	}
}

// WithVerbose enables debug logging from the CLI.
func WithVerbose(verbose bool) Option {
	return func(o *Options) {
		o.Verbose = verbose
	}
}

// WithAskUserQuestionHandler sets a callback to handle user questions.
//
// When Claude invokes the AskUserQuestion tool, this handler is called
// with the question set. The handler should return answers using the
// QuestionSet helper methods.
//
// If no handler is set, questions are routed to the Questions() iterator
// on the client.
//
// Example:
//
//	WithAskUserQuestionHandler(func(ctx context.Context, qs QuestionSet) (Answers, error) {
//	    // Auto-select first option for first question
//	    return qs.Answer(0, qs.Questions[0].Options[0].Label), nil
//	})
func WithAskUserQuestionHandler(handler AskUserQuestionHandler) Option {
	return func(o *Options) {
		o.AskUserQuestionHandler = handler
	}
}

// PermissionMode controls how tool execution permissions are handled.
type PermissionMode string

const (
	// PermissionModeDefault uses standard permission checks.
	PermissionModeDefault PermissionMode = "default"

	// PermissionModePlan is planning mode (no tool execution).
	PermissionModePlan PermissionMode = "plan"

	// PermissionModeAcceptEdits auto-approves file operations.
	PermissionModeAcceptEdits PermissionMode = "acceptEdits"

	// PermissionModeBypassAll skips all permission checks.
	PermissionModeBypassAll PermissionMode = "bypassPermissions"

	// PermissionModeAuto lets Claude automatically decide permission handling.
	PermissionModeAuto PermissionMode = "auto"

	// PermissionModeDontAsk runs without asking for permission prompts.
	PermissionModeDontAsk PermissionMode = "dontAsk"
)

// known reports whether m is one of the PermissionMode values above.
func (m PermissionMode) known() bool {
	switch m {
	case PermissionModeDefault, PermissionModePlan, PermissionModeAcceptEdits,
		PermissionModeBypassAll, PermissionModeAuto, PermissionModeDontAsk:
		return true
	default:
		return false
	}
}

// PermissionPrompts says who answers permission prompts for a session.
//
// This is orthogonal to PermissionMode, which is easy to miss because
// PermissionModeDontAsk sounds like the same thing. The mode participates in
// the decision — dontAsk denies whatever is not pre-approved. PermissionPrompts
// instead describes whether an approval surface exists at all, and applies
// whichever mode is in force.
type PermissionPrompts string

const (
	// PermissionPromptsHost answers prompts in this process, through
	// Options.CanUseTool or a named permission prompt tool. It is the default.
	PermissionPromptsHost PermissionPrompts = "host"

	// PermissionPromptsNone leaves nobody to ask. Modes, rules and hooks still
	// decide; only the prompt fallback is gone, so a call that would have
	// prompted is denied immediately and Claude is told the session has no
	// approval surface rather than being left waiting on an answer that cannot
	// come.
	PermissionPromptsNone PermissionPrompts = "none"
)

// CanUseToolFunc is a callback invoked before tool execution.
//
// Return PermissionAllow{} to proceed or PermissionDeny{Reason: "..."} to block.
type CanUseToolFunc func(ctx context.Context, req ToolPermissionRequest) PermissionResult

// OnElicitationFunc is invoked when an MCP server requests user input.
//
// Returning a non-nil error converts the response to action="cancel".
type OnElicitationFunc func(ctx context.Context, req ElicitationRequest) (ElicitationResult, error)

// OnUserDialogFunc handles a request_user_dialog control request.
//
// Returning a non-nil error or a UserDialogResult with
// Behavior == UserDialogBehaviorCancelled signals the CLI to apply the
// dialog's default behavior. See Options.OnUserDialog for kinds the host did
// not declare.
type OnUserDialogFunc func(ctx context.Context, req UserDialogRequest) (UserDialogResult, error)

// GetHostAuthTokenFunc returns a fresh host auth token.
//
// The context is canceled when the CLI cancels the refresh request.
type GetHostAuthTokenFunc func(ctx context.Context) (string, error)

// ElicitationRequest is the input to the OnElicitation callback.
type ElicitationRequest struct {
	ServerName      string                 `json:"serverName"`
	Message         string                 `json:"message"`
	Mode            string                 `json:"mode,omitempty"`
	URL             string                 `json:"url,omitempty"`
	ElicitationID   string                 `json:"elicitationId,omitempty"`
	RequestedSchema map[string]interface{} `json:"requestedSchema,omitempty"`
	Title           string                 `json:"title,omitempty"`
	DisplayName     string                 `json:"displayName,omitempty"`
	Description     string                 `json:"description,omitempty"`

	// PropertyOrder lists the top-level keys of RequestedSchema's
	// properties in the order the MCP server declared them. RequestedSchema
	// is a Go map, so iterating it loses that order; render form fields
	// from this list instead. Names that look like array indices ("0",
	// "1", ...) come first. Nil for URL mode, when the schema has no
	// properties object, and from a CLI that predates the field (sdk.d.ts
	// v0.3.310 L4006). The TS SDK reads the field but doesn't pass it to
	// onElicitation, since a JS object keeps key order; it's here on
	// purpose because a Go map doesn't.
	PropertyOrder []string `json:"propertyOrder,omitempty"`
}

// ElicitationResult is what OnElicitation returns.
type ElicitationResult struct {
	Action  string                 `json:"action"`
	Content map[string]interface{} `json:"content,omitempty"`
}

const (
	// ElicitationActionAccept accepts the elicitation response.
	ElicitationActionAccept = "accept"
	// ElicitationActionDecline declines the elicitation response.
	ElicitationActionDecline = "decline"
	// ElicitationActionCancel cancels the elicitation response.
	ElicitationActionCancel = "cancel"
)

// UserDialogRequest is the input to the OnUserDialog callback.
//
// DialogKind is an open string union — new kinds may appear without a
// protocol bump. Hosts MUST answer unrecognized kinds with
// UserDialogBehaviorCancelled so the CLI applies the dialog default.
type UserDialogRequest struct {
	DialogKind string                 `json:"dialogKind"`
	Payload    map[string]interface{} `json:"payload"`
	ToolUseID  string                 `json:"toolUseID,omitempty"`
}

// UserDialogResult is what OnUserDialog returns. The TS wire spec is a
// discriminated union with only two valid Behavior values:
//
//   - UserDialogBehaviorCompleted — Result carries the host's answer
//     (dialog-kind-specific shape, transported opaquely).
//   - UserDialogBehaviorCancelled — the host declined to answer; the CLI
//     applies the dialog's default behavior. Result MUST be nil.
type UserDialogResult struct {
	Behavior string      `json:"behavior"`
	Result   interface{} `json:"result,omitempty"`
}

const (
	// UserDialogBehaviorCompleted signals the host produced an answer.
	UserDialogBehaviorCompleted = "completed"
	// UserDialogBehaviorCancelled signals the CLI to apply the dialog's
	// default behavior.
	UserDialogBehaviorCancelled = "cancelled"
)

// ToolPermissionRequest contains details about a tool execution request.
type ToolPermissionRequest struct {
	ToolName  string          // Tool identifier (e.g., "mcp__tickertape__fetch_quote")
	Arguments json.RawMessage // Tool arguments as JSON
	Context   PermissionContext
}

// MatchedAskRule describes the user-configured ask rule (permissions.ask) that
// forced a permission prompt whose ask nonetheless carries the tool's own
// decision reason. When set, the ask-rule substitution kept the richer
// tool-minted ask, so the rule rides here instead of a "rule"
// decision_reason_type. Hosts making policy on the decision reason (e.g.
// auto-deny a safetyCheck) or running host-side auto-approval should treat asks
// carrying this as rule-forced: the user's stated intent is a human prompt.
// Since v0.3.319 it may also be set, whatever the decision reason, when an ask
// rule reaches an MCP tool only under another name (a connector's id, its
// claude.ai name, or Artifact for the Artifacts server's tools): a host
// looking the rule up by the request's tool name will not find it. The values
// are producer-authored and render-unsafe like a decision reason — sanitize
// before display (sdk.d.ts v0.3.330 L5323).
type MatchedAskRule struct {
	Source      string `json:"source"`
	ToolName    string `json:"tool_name"`
	RuleContent string `json:"rule_content,omitempty"`
}

// MCPServerProvenance identifies the MCP server serving an mcp__* tool and
// where that server's definition came from (sdk.d.ts v0.3.278 L1154).
//
// Key trust decisions on Source, never on Name and never on the tool-name
// prefix. MCPServerSourceSDK is the only value meaning an in-process server
// this SDK host registered, and the CLI will not report it for a server that
// merely shares the name of one — so a configured server cannot impersonate a
// host-registered one by naming itself after it.
//
// Name is the server's configuration key: for MCPServerSourceSDK, exactly the
// name registered via Options.MCPServers; for every other source, the key as
// authored in that configuration. That makes it untrusted, producer-authored
// text — escape it before display.
//
// Absent for non-MCP tools and on CLIs that predate the field.
type MCPServerProvenance struct {
	Name   string          `json:"name"`
	Source MCPServerSource `json:"source"`

	// BuiltIn is true when Claude Desktop or the VS Code extension started
	// this session and says the server is its own. Some such servers run
	// commands or control the computer, so check Name and the tool name too
	// before allowing a call. False means unknown, not "not built in": cloud
	// sessions, most nested ones, older CLIs and some of the app's own
	// servers leave it out. Set only on tool hook inputs (sdk.d.ts v0.3.337
	// L1389).
	BuiltIn bool `json:"built_in,omitempty"`
}

// MCPServerSource names where an MCP server's definition came from.
//
// This is an open set: the CLI may report a source this SDK does not know.
// Compare against the constants below and treat an unrecognized value as some
// other configured source — never as MCPServerSourceSDK.
type MCPServerSource string

const (
	// MCPServerSourceSDK is an in-process server the SDK host registered.
	// Only the host can register one.
	MCPServerSourceSDK MCPServerSource = "sdk"
	// MCPServerSourcePlugin is a server a plugin ships or registers at runtime.
	MCPServerSourcePlugin MCPServerSource = "plugin"
	// MCPServerSourceUser is a server from user-scope configuration.
	MCPServerSourceUser MCPServerSource = "user"
	// MCPServerSourceProject is a server from project-scope configuration.
	MCPServerSourceProject MCPServerSource = "project"
	// MCPServerSourceLocal is a server from local-scope configuration.
	MCPServerSourceLocal MCPServerSource = "local"
	// MCPServerSourceDynamic is a process server supplied via --mcp-config or
	// the mcp_set_servers control request.
	MCPServerSourceDynamic MCPServerSource = "dynamic"
	// MCPServerSourceManaged is a server from managed settings.
	MCPServerSourceManaged MCPServerSource = "managed"
	// MCPServerSourceEnterprise is a server from enterprise configuration.
	MCPServerSourceEnterprise MCPServerSource = "enterprise"
	// MCPServerSourceClaudeAI is a server configured on claude.ai.
	MCPServerSourceClaudeAI MCPServerSource = "claudeai"
	// MCPServerSourceAgent is a server declared by an agent definition.
	MCPServerSourceAgent MCPServerSource = "agent"
)

// IsSDK reports whether the server is an in-process one this SDK host
// registered. Prefer it over comparing Source by hand: it is the single
// trust-relevant question this type answers, and it keeps an unknown source
// from being mistaken for a host-registered server.
func (p *MCPServerProvenance) IsSDK() bool {
	return p != nil && p.Source == MCPServerSourceSDK
}

// PermissionContext provides additional context for permission decisions.
type PermissionContext struct {
	SessionID string
	ToolUseID string
	AgentID   string
	// RequiresUserInteraction is true when the tool's approval card is
	// itself the user-interaction surface (Tool.requiresUserInteraction()).
	// SDK hosts must not offer a one-tap allow/deny for these — the user has
	// to open the session and respond on the card itself (sdk.d.ts
	// v0.3.201). As of v0.3.215 it is also set when the pending ask is
	// localDisplayOnly: its consent disclosure cannot ride this wire and only
	// the local dialog renders it. As of v0.3.310 it also covers three more
	// cases (sdk.d.ts L5062). One is an auto-mode classifier block handed to
	// a person, which no stored grant may answer. Another is an MCP server
	// whose name spells a claude.ai connector's key but came from neither
	// claude.ai nor whoever launched the session. The last is an ask whose
	// title and description the SDK host worded itself. As of v0.3.319 the
	// connector-key case also covers two tools of one server getting the
	// same name while Claude Code enforces grants, and the v0.3.316
	// file-reference-upload case is gone, replaced by an ask standing in for
	// the classifier's verdict on a call to Claude Desktop's Cowork shell,
	// which no stored grant may answer either (sdk.d.ts L5126). In every
	// case the user must open the session to answer. As of v0.3.330 it is
	// also set on the prompt raised at auto mode's limit of blocks in a row
	// when the launch environment sets
	// CLAUDE_CODE_HOST_ALLOW_RESETS_DENIAL_STREAK: its Allow starts that count
	// over, so no stored grant may answer it (sdk.d.ts v0.3.330 L5337).
	RequiresUserInteraction bool
	// SuppressAlwaysAllowRule is true when the dialog must not offer the
	// persistent "don't ask again" affordance for this ask: accepting it would
	// write a whole-tool allow rule broader than the ask's own verb, or (as
	// of v0.3.319) the ask comes from a run a plugin started, where Claude
	// Code saves no rule from the answer, not even for the session. Hosts
	// rendering approve options should omit any persistent-rule row when set
	// (sdk.d.ts v0.3.319 L5104).
	SuppressAlwaysAllowRule bool
	// DefaultToNo is true when the ask must not be approvable by a single
	// stray keystroke: a terminal-style prompt opens on its decline option
	// and takes no digit shortcut. Hosts rendering approve options must not
	// pre-select approve (sdk.d.ts v0.3.251 L4079).
	DefaultToNo bool
	// NonBlocking is true when Claude doesn't wait for the answer, as for a
	// call auto mode blocked in a turn that has since ended. A host can leave
	// its message box (the input) in place.
	NonBlocking bool
	// AutoModeUnchecked is true when auto mode's safety check did not run for
	// this call; see Options.AskWhenAutoModeCannotCheck. Show it to a person.
	// An allow covers this call only; Claude Code saves no permission rule
	// from it.
	AutoModeUnchecked bool
	// MatchedAskRule is set when a user-configured ask rule forced this prompt
	// while the ask still carries the tool's own decision reason. Nil when no
	// such rule applied. See MatchedAskRule (sdk.d.ts v0.3.215).
	MatchedAskRule *MatchedAskRule
	// MCPServer identifies the MCP server behind an mcp__* tool and where its
	// definition came from. Nil for non-MCP tools and on CLIs that predate the
	// field, so a host that auto-approves on provenance must treat nil as
	// "unknown" rather than as a host-registered server (sdk.d.ts v0.3.278
	// L241).
	MCPServer *MCPServerProvenance
	Metadata  map[string]interface{}
}

// PermissionDecisionClassification says who decided a permission answer, for
// SDK-host telemetry and for the call's stored record. If unset, the CLI
// infers conservatively: temporary for allow, reject for deny.
type PermissionDecisionClassification string

const (
	// PermissionClassificationUserTemporary is "allow-once".
	PermissionClassificationUserTemporary PermissionDecisionClassification = "user_temporary"
	// PermissionClassificationUserPermanent is "always-allow" and later cache hits.
	PermissionClassificationUserPermanent PermissionDecisionClassification = "user_permanent"
	// PermissionClassificationUserReject is "deny".
	PermissionClassificationUserReject PermissionDecisionClassification = "user_reject"
	// PermissionClassificationConfig is an allow or deny the host decided by
	// itself (a mode, a policy, a rule no person's answer made) with nobody
	// asked. The call's stored record then says no person answered it, so an
	// allow no longer counts as a sign that a person is present; a deny
	// still does. The CLI honors it only from the process that launched it,
	// over its own pipe or the permission prompt tool it named, and ignores
	// it on an answer relayed over the session service (sdk.d.ts v0.3.337
	// L2711).
	PermissionClassificationConfig PermissionDecisionClassification = "config"
)

// PermissionResult is the outcome of a permission check.
type PermissionResult interface {
	IsAllow() bool
}

// PermissionAllow indicates permission granted.
type PermissionAllow struct {
	// Classification optionally labels the decision for telemetry. Empty = unset.
	Classification PermissionDecisionClassification
}

// IsAllow implements PermissionResult.
func (PermissionAllow) IsAllow() bool { return true }

// PermissionDeny indicates permission denied.
type PermissionDeny struct {
	Reason string
	// Classification optionally labels the decision for telemetry. Empty = unset.
	Classification PermissionDecisionClassification
}

// IsAllow implements PermissionResult.
func (PermissionDeny) IsAllow() bool { return false }

// HookType identifies a lifecycle event.
type HookType string

const (
	// HookTypeConfigChange fires when configuration changes.
	HookTypeConfigChange HookType = "ConfigChange"

	// HookTypeInstructionsLoaded fires when instruction files are loaded.
	HookTypeInstructionsLoaded HookType = "InstructionsLoaded"

	// HookTypeMessageDisplay fires as assistant message display lines stream.
	HookTypeMessageDisplay HookType = "MessageDisplay"

	// HookTypePreToolUse fires before tool execution.
	HookTypePreToolUse HookType = "PreToolUse"

	// HookTypePostToolUse fires after tool execution.
	HookTypePostToolUse HookType = "PostToolUse"

	// HookTypePostToolUseFailure fires when tool execution fails.
	HookTypePostToolUseFailure HookType = "PostToolUseFailure"

	// HookTypeNotification fires when Claude sends notifications.
	HookTypeNotification HookType = "Notification"

	// HookTypeUserPromptSubmit fires when a user message is submitted.
	HookTypeUserPromptSubmit HookType = "UserPromptSubmit"

	// HookTypeSessionStart fires when a session starts.
	HookTypeSessionStart HookType = "SessionStart"

	// HookTypeSessionEnd fires when a session ends.
	HookTypeSessionEnd HookType = "SessionEnd"

	// HookTypeStop fires when a session is stopping.
	HookTypeStop HookType = "Stop"

	// HookTypeSubagentStart fires when a subagent starts.
	HookTypeSubagentStart HookType = "SubagentStart"

	// HookTypeSubagentStop fires when a subagent finishes.
	HookTypeSubagentStop HookType = "SubagentStop"

	// HookTypePreCompact fires before context compaction.
	HookTypePreCompact HookType = "PreCompact"

	// HookTypePostCompact fires after context compaction.
	HookTypePostCompact HookType = "PostCompact"

	// HookTypePreModelSwitch fires before the active model changes, and can
	// veto the switch via HookResult.PermissionDecision.
	HookTypePreModelSwitch HookType = "PreModelSwitch"

	// HookTypePostModelSwitch fires after the active model has changed.
	HookTypePostModelSwitch HookType = "PostModelSwitch"

	// HookTypePostToolBatch fires after a batch of tool calls completes.
	HookTypePostToolBatch HookType = "PostToolBatch"

	// HookTypePermissionRequest fires when permission check requested.
	HookTypePermissionRequest HookType = "PermissionRequest"

	// HookTypePermissionDenied fires when permission is denied.
	HookTypePermissionDenied HookType = "PermissionDenied"

	// HookTypeCwdChanged fires when the current working directory changes.
	HookTypeCwdChanged HookType = "CwdChanged"

	// HookTypeDirectoryAdded fires when a directory is added as a
	// working-directory root (via /add-dir or the register_repo_root control
	// request).
	HookTypeDirectoryAdded HookType = "DirectoryAdded"

	// HookTypeFileChanged fires when a watched file changes.
	HookTypeFileChanged HookType = "FileChanged"

	// HookTypePreSkillShellCommand fires before a shell command embedded in
	// a skill or slash command's text (the !`cmd` form) runs as that text
	// loads. A permissionDecision other than allow keeps it from running.
	HookTypePreSkillShellCommand HookType = "PreSkillShellCommand"

	// HookTypeElicitation fires when an MCP server requests elicitation.
	HookTypeElicitation HookType = "Elicitation"

	// HookTypeElicitationResult fires when an elicitation response is available.
	HookTypeElicitationResult HookType = "ElicitationResult"

	// HookTypeSetup fires during setup.
	HookTypeSetup HookType = "Setup"

	// HookTypeStopFailure fires when a stop attempt fails.
	HookTypeStopFailure HookType = "StopFailure"

	// HookTypeInterrupt fires once when an interrupt ends the main
	// conversation's turn, except where the work goes on by itself or the
	// CLI is exiting. Its output is ignored.
	HookTypeInterrupt HookType = "Interrupt"

	// HookTypeTaskCompleted fires when a task completes.
	HookTypeTaskCompleted HookType = "TaskCompleted"

	// HookTypeTaskCreated fires when a task is created.
	HookTypeTaskCreated HookType = "TaskCreated"

	// HookTypeTeammateIdle fires when a teammate becomes idle.
	HookTypeTeammateIdle HookType = "TeammateIdle"

	// HookTypeUserPromptExpansion fires when a prompt expansion occurs.
	HookTypeUserPromptExpansion HookType = "UserPromptExpansion"

	// HookTypeWorktreeCreate fires when a worktree is created.
	HookTypeWorktreeCreate HookType = "WorktreeCreate"

	// HookTypeWorktreeRemove fires when a worktree is removed.
	HookTypeWorktreeRemove HookType = "WorktreeRemove"
)

// HookOnFailure is the HookConfig.OnFailure policy.
type HookOnFailure string

const (
	// HookOnFailureContinue reports a failed callback in a warning and lets
	// the action go ahead. It is the CLI's default.
	HookOnFailureContinue HookOnFailure = "continue"

	// HookOnFailureBlock treats a failed callback as a block, as a command
	// hook's exit code 2 is.
	HookOnFailureBlock HookOnFailure = "block"
)

// HookConfig defines a lifecycle callback.
type HookConfig struct {
	Type     HookType     // Hook event type
	Matcher  string       // Glob pattern for tool names (e.g., "*", "fetch_*")
	Timeout  int          // Optional timeout in seconds; 0 = use default
	Callback HookCallback // Callback function

	// OnFailure decides what a failure of Callback does: it returns an
	// error, or a result the CLI rejects. Empty leaves the CLI default,
	// HookOnFailureContinue. HookOnFailureBlock blocks the action the event
	// guards (a tool call, a permission request, a prompt). The CLI ignores
	// it on Stop, SubagentStop, TaskCompleted and TeammateIdle.
	//
	// A CLI that predates the option ignores it, so a failing callback set
	// to block would let the action run. With any matcher set to block,
	// Connect therefore fails with *ErrHookBlockNotHonored unless the
	// initialize reply says the CLI honors it, and also when the session was
	// already running and did not register these hooks (Stream.Reinitialize
	// checks only the first). The first prompt is only sent after Connect
	// returns. Client.Query swallows a Connect error and yields nothing, so
	// call Connect or Stream to see the refusal (sdk.d.ts v0.3.319 L1025,
	// L4838).
	//
	// SettingsHook.OnFailure is the same policy for command and http hooks
	// in settings; this one is for SDK callbacks.
	OnFailure HookOnFailure
}

// HookCallback is invoked when a hook event fires.
//
// The callback can inspect and modify arguments/results via the HookResult.
type HookCallback func(ctx context.Context, input HookInput) (HookResult, error)

// HookInput is the base interface for hook inputs.
type HookInput interface {
	HookType() HookType
	Base() BaseHookInput
}

// HookEffort is the shape of BaseHookInput.effort: the reasoning effort
// applied to the current turn, after any silent downgrade for the selected
// model.
type HookEffort struct {
	// Level is the active effort level for the current turn
	// (e.g., "low", "medium", "high", "xhigh", "max"). Also exposed to
	// hook commands and Bash as the CLAUDE_EFFORT env var.
	Level EffortLevel `json:"level"`
}

// HookContextWindow is the shape of BaseHookInput.context_window. The CLI
// always sends the size inside it, so a window without one is dropped.
type HookContextWindow struct {
	// ContextWindowSize is the size of the model's context window, in
	// tokens.
	ContextWindowSize int `json:"context_window_size"`
}

// BaseHookInput contains common fields for all hook inputs.
type BaseHookInput struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	// PromptID is a UUID correlating a user prompt with all subsequent
	// events until the next prompt. The same value is emitted on
	// OpenTelemetry events as the prompt.id attribute, so hook output can
	// be joined to OTel events at prompt grain. Absent until the first user
	// input of the process lifetime (sdk.d.ts v0.3.201).
	PromptID       string `json:"prompt_id,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	AgentID        string `json:"agent_id,omitempty"`
	AgentType      string `json:"agent_type,omitempty"`
	// Effort is the reasoning effort applied to the current turn. Present for
	// hooks that fire within a tool-use context (PreToolUse, PostToolUse, Stop,
	// SubagentStop, etc.) on a model that supports the effort parameter; absent
	// for session-lifecycle hooks and models without effort support.
	Effort *HookEffort `json:"effort,omitempty"`
	// Model is the ID of the model in use, including any [1m] suffix. In a
	// subagent it is the subagent's model. Present on events such as
	// PreToolUse, PostToolUse, PermissionRequest, Stop and SubagentStop, and
	// on SessionStart when known. On a SessionStartInput, read it through
	// Base().Model or the SessionStartInput.Model pointer: the protocol fills
	// both, but a plain json.Unmarshal into SessionStartInput fills only the
	// pointer, which shadows this field.
	Model string `json:"model,omitempty"`
	// ContextWindow describes Model's context window. Present on the same
	// events as Model, except SessionStart.
	ContextWindow *HookContextWindow `json:"context_window,omitempty"`
}

// ConfigChangeInput contains data for ConfigChange hooks.
type ConfigChangeInput struct {
	BaseHookInput
	Source   string `json:"source"`
	FilePath string `json:"file_path,omitempty"`
}

// HookType implements HookInput.
func (ConfigChangeInput) HookType() HookType { return HookTypeConfigChange }

// Base implements HookInput.
func (i ConfigChangeInput) Base() BaseHookInput { return i.BaseHookInput }

// InstructionsLoadedInput contains data for InstructionsLoaded hooks.
type InstructionsLoadedInput struct {
	BaseHookInput
	FilePath        string   `json:"file_path"`
	MemoryType      string   `json:"memory_type"`
	LoadReason      string   `json:"load_reason"`
	Globs           []string `json:"globs,omitempty"`
	TriggerFilePath string   `json:"trigger_file_path,omitempty"`
	ParentFilePath  string   `json:"parent_file_path,omitempty"`
}

// HookType implements HookInput.
func (InstructionsLoadedInput) HookType() HookType { return HookTypeInstructionsLoaded }

// Base implements HookInput.
func (i InstructionsLoadedInput) Base() BaseHookInput { return i.BaseHookInput }

// MessageDisplayInput contains data for MessageDisplay hooks per sdk.d.ts
// v0.3.168 L1153-L1180.
type MessageDisplayInput struct {
	BaseHookInput
	TurnID    string `json:"turn_id"`
	MessageID string `json:"message_id"`
	Index     int    `json:"index"`
	Final     bool   `json:"final"`
	Delta     string `json:"delta"`
}

// HookType implements HookInput.
func (MessageDisplayInput) HookType() HookType { return HookTypeMessageDisplay }

// Base implements HookInput.
func (i MessageDisplayInput) Base() BaseHookInput { return i.BaseHookInput }

// PreSkillShellCommandInput contains data for PreSkillShellCommand hooks.
// Mirrors PreSkillShellCommandHookInput in sdk.d.ts v0.3.332 L2959.
// HookResult.Modify has no effect on this event: the CLI never applies an
// updatedInput here, and any value keeps the command from running
// (sdk.d.ts L2995).
type PreSkillShellCommandInput struct {
	BaseHookInput
	// ToolName is the shell tool that runs the command: Bash or PowerShell.
	ToolName string `json:"tool_name"`
	// ToolInput holds the command the shell tool would run.
	ToolInput PreSkillShellCommandToolInput `json:"tool_input"`
	// ToolUseID identifies this command. It names no tool call in the
	// transcript.
	ToolUseID string `json:"tool_use_id"`
	// CommandName is the skill or slash command whose text holds the shell
	// command.
	CommandName string `json:"command_name"`
	// CommandSource is where that skill or command was loaded from, for
	// example "plugin" or "projectSettings". Empty when the CLI does not say.
	CommandSource string `json:"command_source,omitempty"`
	// InvokedBy says who started the load: "user" (typed, or sent by an SDK
	// host), "claude" (the Skill tool, or a turn Claude scheduled), or
	// "other" (a subagent's preload, a channel message, or not known).
	InvokedBy string `json:"invoked_by"`
}

// PreSkillShellCommandToolInput is PreSkillShellCommandInput's tool_input.
type PreSkillShellCommandToolInput struct {
	// Command is the command as it would run, with arguments filled in.
	Command string `json:"command"`
}

// HookType implements HookInput.
func (PreSkillShellCommandInput) HookType() HookType {
	return HookTypePreSkillShellCommand
}

// Base implements HookInput.
func (i PreSkillShellCommandInput) Base() BaseHookInput { return i.BaseHookInput }

// PreToolUseInput contains data for PreToolUse hooks.
type PreToolUseInput struct {
	BaseHookInput
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
	// MCPServer identifies the MCP server behind an mcp__* tool and where its
	// definition came from. Nil for non-MCP tools and on CLIs that predate the
	// field; neither case licenses a hook to assume SDK provenance. Key any
	// policy on MCPServerProvenance.IsSDK, never on the tool-name prefix
	// (sdk.d.ts v0.3.278 L2644).
	MCPServer *MCPServerProvenance `json:"mcp_server,omitempty"`
}

// HookType implements HookInput.
func (PreToolUseInput) HookType() HookType { return HookTypePreToolUse }

// Base implements HookInput.
func (i PreToolUseInput) Base() BaseHookInput { return i.BaseHookInput }

// PostToolUseInput contains data for PostToolUse hooks.
type PostToolUseInput struct {
	BaseHookInput
	ToolName     string          `json:"tool_name"`
	ToolInput    json.RawMessage `json:"tool_input"`
	ToolResponse json.RawMessage `json:"tool_response"`
	// MCPServer identifies the MCP server behind an mcp__* tool and where its
	// definition came from. Nil for non-MCP tools and on CLIs that predate the
	// field; neither case licenses a hook to assume SDK provenance. Key any
	// policy on MCPServerProvenance.IsSDK, never on the tool-name prefix
	// (sdk.d.ts v0.3.278 L2566).
	MCPServer *MCPServerProvenance `json:"mcp_server,omitempty"`
}

// HookType implements HookInput.
func (PostToolUseInput) HookType() HookType { return HookTypePostToolUse }

// Base implements HookInput.
func (i PostToolUseInput) Base() BaseHookInput { return i.BaseHookInput }

// UserPromptSubmitInput contains data for UserPromptSubmit hooks.
type UserPromptSubmitInput struct {
	BaseHookInput
	Prompt string `json:"prompt"`
	// Source names who authored or injected the prompt: "user" (interactive
	// composer), "sdk" (non-interactive entrypoint, -p / Agent SDK),
	// "loop_wakeup" (dynamic /loop wakeup), "schedule_wakeup" (scheduled-task
	// fire), "system" (other machine-injected turns: peer/channel messages,
	// task notifications, auto-continuation), or "poll_event" (the poll-event
	// channel enqueue-time pass, added in sdk.d.ts v0.3.241 L8228).
	//
	// A "poll_event" pass is the one source where a blocking verdict rejects
	// something that has not been delivered yet: the hook fires when the host
	// submits the event, before its delivery ack exists.
	//
	// Empty when absent — as of v0.3.215 it is only set for
	// Anthropic-internal sessions while the field is trialed; external
	// payloads omit it (sdk.d.ts v0.3.215).
	Source string `json:"source,omitempty"`
	// SessionTitle is the optional user-facing session label from TS L6094.
	// Nil means the field was absent on the wire.
	SessionTitle *string `json:"session_title,omitempty"`
	// Attachments are the images and documents sent with the prompt. Nil
	// when there are none; files the prompt names by path are not listed
	// (sdk.d.ts v0.3.353 L11832).
	Attachments []UserPromptAttachment `json:"attachments,omitempty"`
}

// UserPromptAttachment is an image or document sent with a prompt, as a
// UserPromptSubmit hook sees it.
type UserPromptAttachment struct {
	// Type is "image" or "document".
	Type string `json:"type"`
	// MediaType is the MIME type, e.g. "image/png". Empty when the CLI
	// doesn't report one.
	MediaType string `json:"media_type,omitempty"`
	// FilePath is a saved copy of the image. Empty for documents, and for an
	// image the CLI could not save.
	FilePath string `json:"file_path,omitempty"`
}

// HookType implements HookInput.
func (UserPromptSubmitInput) HookType() HookType { return HookTypeUserPromptSubmit }

// Base implements HookInput.
func (i UserPromptSubmitInput) Base() BaseHookInput { return i.BaseHookInput }

// BackgroundTaskSummary is a snapshot of an in-flight background task
// registered in the session.
type BackgroundTaskSummary struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	Description string `json:"description"`
	Command     string `json:"command,omitempty"`
	AgentType   string `json:"agent_type,omitempty"`
	Server      string `json:"server,omitempty"`
	Tool        string `json:"tool,omitempty"`
	Name        string `json:"name,omitempty"`
}

// SessionCronSummary is a snapshot of a session-scoped cron task that will
// wake this session later (CronCreate, ScheduleWakeup, /loop).
type SessionCronSummary struct {
	ID        string `json:"id"`
	Schedule  string `json:"schedule"`
	Recurring bool   `json:"recurring"`
	Prompt    string `json:"prompt"`
}

// StopInput contains data for Stop hooks.
//
// LastAssistantMessage is the text of the last assistant message before
// stopping. With an output schema and a main agent whose tools leave out
// StructuredOutput, its first line can be the JSON answer (sdk.d.ts v0.3.358
// L11773).
type StopInput struct {
	BaseHookInput
	StopHookActive       bool                    `json:"stop_hook_active"`
	LastAssistantMessage string                  `json:"last_assistant_message,omitempty"`
	BackgroundTasks      []BackgroundTaskSummary `json:"background_tasks,omitempty"`
	SessionCrons         []SessionCronSummary    `json:"session_crons,omitempty"`
}

// HookType implements HookInput.
func (StopInput) HookType() HookType { return HookTypeStop }

// Base implements HookInput.
func (i StopInput) Base() BaseHookInput { return i.BaseHookInput }

// SubagentStopInput contains data for SubagentStop hooks.
//
// AgentID and AgentType live on the embedded BaseHookInput (TS treats them as
// base hook fields) — read them via i.Base() or i.BaseHookInput.AgentID.
//
// LastAssistantMessage is the text of the subagent's last assistant message,
// or, if it ended by reporting through the SubagentHandback tool, that report
// (sdk.d.ts v0.3.358 L11814).
type SubagentStopInput struct {
	BaseHookInput
	AgentName            string                  `json:"agent_name"`
	Status               string                  `json:"status"`
	Result               string                  `json:"result"`
	StopHookActive       bool                    `json:"stop_hook_active"`
	AgentTranscriptPath  string                  `json:"agent_transcript_path,omitempty"`
	LastAssistantMessage string                  `json:"last_assistant_message,omitempty"`
	BackgroundTasks      []BackgroundTaskSummary `json:"background_tasks,omitempty"`
	SessionCrons         []SessionCronSummary    `json:"session_crons,omitempty"`
}

// HookType implements HookInput.
func (SubagentStopInput) HookType() HookType { return HookTypeSubagentStop }

// Base implements HookInput.
func (i SubagentStopInput) Base() BaseHookInput { return i.BaseHookInput }

// PreCompactInput contains data for PreCompact hooks.
type PreCompactInput struct {
	BaseHookInput
	Trigger            string  `json:"trigger"` // "manual" or "auto"
	CustomInstructions *string `json:"custom_instructions,omitempty"`
	MessageCount       int     `json:"message_count"`
}

// HookType implements HookInput.
func (PreCompactInput) HookType() HookType { return HookTypePreCompact }

// Base implements HookInput.
func (i PreCompactInput) Base() BaseHookInput { return i.BaseHookInput }

// PostCompactInput contains data for PostCompact hooks.
type PostCompactInput struct {
	BaseHookInput
	Trigger        string `json:"trigger"`
	CompactSummary string `json:"compact_summary"`
}

// HookType implements HookInput.
func (PostCompactInput) HookType() HookType { return HookTypePostCompact }

// Base implements HookInput.
func (i PostCompactInput) Base() BaseHookInput { return i.BaseHookInput }

// CacheTTL is the lifetime of a prompt-cache entry. It bounds how long a warm
// cache stays warm, and so how much of a model switch or a session resume can
// be served without paying a fresh cache write.
type CacheTTL string

const (
	// CacheTTL5m is the default prompt-cache lifetime.
	CacheTTL5m CacheTTL = "5m"

	// CacheTTL1h is the extended prompt-cache lifetime.
	CacheTTL1h CacheTTL = "1h"
)

// ModelSwitchSource identifies what initiated a model switch.
type ModelSwitchSource string

const (
	// ModelSwitchSourceCommand is a switch from the /model slash command.
	ModelSwitchSourceCommand ModelSwitchSource = "command"

	// ModelSwitchSourcePicker is a switch from the interactive model picker.
	ModelSwitchSourcePicker ModelSwitchSource = "picker"

	// ModelSwitchSourceSDK is a switch driven by the SDK's set_model control
	// request.
	ModelSwitchSourceSDK ModelSwitchSource = "sdk"

	// ModelSwitchSourceAuto is a switch the CLI performed on its own, such as
	// a fallback after a refusal. PostModelSwitch only — see
	// PostModelSwitchInput.Source.
	ModelSwitchSourceAuto ModelSwitchSource = "auto"

	// ModelSwitchSourceResume is the model being restored when a session is
	// resumed. PostModelSwitch only — see PostModelSwitchInput.Source.
	ModelSwitchSourceResume ModelSwitchSource = "resume"
)

// ModelPricingBasis says where the per-token prices behind a cost estimate came
// from.
type ModelPricingBasis string

const (
	// ModelPricingConfigured means Settings.ModelPricing supplied the rates.
	ModelPricingConfigured ModelPricingBasis = "configured"

	// ModelPricingCatalog means the rates came from the published model
	// catalog.
	ModelPricingCatalog ModelPricingBasis = "catalog"

	// ModelPricingDefault means neither applied and a fallback rate was used,
	// so the estimate is indicative only.
	ModelPricingDefault ModelPricingBasis = "default"
)

// modelSwitchContext is the prompt-cache economics both model-switch hooks
// carry. A switch invalidates the warm cache for the outgoing model, so the
// interesting question at hook time is what re-warming will cost.
type modelSwitchContext struct {
	// FromModel is the model in effect before the switch.
	FromModel string `json:"from_model"`

	// ToModel is the model that will be (or has been) switched to.
	ToModel string `json:"to_model"`

	// RequestedModel is what the user or caller actually asked for, when that
	// differs from the resolved ToModel. Nil when the request named no target
	// — cycling the picker, say — and also on CLIs that predate the field;
	// the two are not distinguishable and nothing consumes the difference.
	RequestedModel *string `json:"requested_model,omitempty"`

	// ContextTokens is the size of the context that would have to be re-sent
	// against the new model.
	ContextTokens int `json:"context_tokens"`

	// PromptCacheWarm reports whether the outgoing model's prompt cache is
	// currently warm. Switching away from a warm cache is what makes
	// EstimatedCacheWriteUSD non-trivial.
	PromptCacheWarm bool `json:"prompt_cache_warm"`

	// CacheTTL is the prompt-cache lifetime in effect.
	CacheTTL CacheTTL `json:"cache_ttl"`

	// EstimatedCacheWriteUSD is the projected cost of writing the context into
	// the new model's cache.
	EstimatedCacheWriteUSD float64 `json:"estimated_cache_write_usd"`

	// Pricing says where the rates behind EstimatedCacheWriteUSD came from.
	// ModelPricingDefault means treat the figure as indicative.
	Pricing ModelPricingBasis `json:"pricing"`
}

// PreModelSwitchInput contains data for PreModelSwitch hooks.
//
// The hook can veto the switch: returning HookResult.PermissionDecision "deny"
// cancels it, "ask" asks the user to confirm (a headless session refuses
// instead), and "allow" proceeds while skipping the interactive cache-miss
// confirm (sdk.d.ts v0.3.251 L2482).
type PreModelSwitchInput struct {
	BaseHookInput
	modelSwitchContext

	// Source is what initiated the switch: ModelSwitchSourceCommand,
	// ModelSwitchSourcePicker, or ModelSwitchSourceSDK. A switch the CLI made
	// on its own has no vetoable pre-phase and so never reaches this hook.
	Source ModelSwitchSource `json:"source"`
}

// HookType implements HookInput.
func (PreModelSwitchInput) HookType() HookType { return HookTypePreModelSwitch }

// Base implements HookInput.
func (i PreModelSwitchInput) Base() BaseHookInput { return i.BaseHookInput }

// PostModelSwitchInput contains data for PostModelSwitch hooks.
type PostModelSwitchInput struct {
	BaseHookInput
	modelSwitchContext

	// Source is what initiated the switch. Beyond the three values
	// PreModelSwitch admits, this also reports ModelSwitchSourceAuto and
	// ModelSwitchSourceResume — switches the CLI performed itself, which by
	// construction only ever surface after the fact.
	Source ModelSwitchSource `json:"source"`
}

// HookType implements HookInput.
func (PostModelSwitchInput) HookType() HookType { return HookTypePostModelSwitch }

// Base implements HookInput.
func (i PostModelSwitchInput) Base() BaseHookInput { return i.BaseHookInput }

// PostToolBatchInput contains data for PostToolBatch hooks.
type PostToolBatchInput struct {
	BaseHookInput
	ToolCalls []PostToolBatchToolCall `json:"tool_calls"`
}

// PostToolBatchToolCall contains one tool call result from a PostToolBatch hook.
type PostToolBatchToolCall struct {
	ToolName     string          `json:"tool_name"`
	ToolInput    json.RawMessage `json:"tool_input"`
	ToolUseID    string          `json:"tool_use_id"`
	ToolResponse json.RawMessage `json:"tool_response,omitempty"`
}

// HookType implements HookInput.
func (PostToolBatchInput) HookType() HookType { return HookTypePostToolBatch }

// Base implements HookInput.
func (i PostToolBatchInput) Base() BaseHookInput { return i.BaseHookInput }

// PostToolUseFailureInput contains data for PostToolUseFailure hooks.
type PostToolUseFailureInput struct {
	BaseHookInput
	ToolName    string          `json:"tool_name"`
	ToolInput   json.RawMessage `json:"tool_input"`
	Error       string          `json:"error"`
	IsInterrupt bool            `json:"is_interrupt,omitempty"`
	// MCPServer identifies the MCP server behind an mcp__* tool and where its
	// definition came from. Nil for non-MCP tools and on CLIs that predate the
	// field; neither case licenses a hook to assume SDK provenance. Key any
	// policy on MCPServerProvenance.IsSDK, never on the tool-name prefix
	// (sdk.d.ts v0.3.278 L2548).
	MCPServer *MCPServerProvenance `json:"mcp_server,omitempty"`
}

// HookType implements HookInput.
func (PostToolUseFailureInput) HookType() HookType { return HookTypePostToolUseFailure }

// Base implements HookInput.
func (i PostToolUseFailureInput) Base() BaseHookInput { return i.BaseHookInput }

// NotificationInput contains data for Notification hooks.
type NotificationInput struct {
	BaseHookInput
	Message string `json:"message"`
	Title   string `json:"title,omitempty"`
}

// HookType implements HookInput.
func (NotificationInput) HookType() HookType { return HookTypeNotification }

// Base implements HookInput.
func (i NotificationInput) Base() BaseHookInput { return i.BaseHookInput }

// SessionStartInput contains data for SessionStart hooks.
type SessionStartInput struct {
	BaseHookInput
	Source string `json:"source"` // "startup", "resume", "clear", "compact", or "fork" (v0.3.215)
	// SessionTitle is the optional user-facing session label from TS L3978.
	// Nil means the field was absent on the wire.
	SessionTitle *string `json:"session_title,omitempty"`

	// Model is the session's model id. Nil when the wire field was absent.
	Model *string `json:"model,omitempty"`

	// SecondsSinceLastResponse is the age of the resumed transcript's last
	// assistant response. Set on "resume" and "fork" only.
	SecondsSinceLastResponse *float64 `json:"seconds_since_last_response,omitempty"`

	// ContextTokens is the size of the window that would be re-sent: the
	// resumed transcript's last response input + cache_read + cache_creation
	// + output tokens. For a server-side tool loop this is the last
	// iteration's window, not the summed totals. Set on "resume" and "fork"
	// only.
	ContextTokens *int `json:"context_tokens,omitempty"`

	// PromptCacheLikelyExpired is true when SecondsSinceLastResponse exceeds
	// the prompt-cache TTL, so the first request of the resumed session
	// re-caches ContextTokens rather than reading them back. Set on "resume"
	// and "fork" only.
	PromptCacheLikelyExpired *bool `json:"prompt_cache_likely_expired,omitempty"`

	// EstimatedCacheWriteUSD is the estimated cost of that re-cache on the
	// session model, priced from the managed Settings.ModelPricing when one
	// is configured and list price otherwise. Excludes the response. Set on
	// "resume" and "fork" only.
	//
	// Together with the three above, this is what lets a SessionStart hook
	// decide whether resuming this session is worth the cache write before
	// it commits to injecting context (sdk.d.ts v0.3.251 L5367).
	EstimatedCacheWriteUSD *float64 `json:"estimated_cache_write_usd,omitempty"`
}

// HookType implements HookInput.
func (SessionStartInput) HookType() HookType { return HookTypeSessionStart }

// Base implements HookInput.
func (i SessionStartInput) Base() BaseHookInput { return i.BaseHookInput }

// SessionEndInput contains data for SessionEnd hooks.
type SessionEndInput struct {
	BaseHookInput
	Reason string `json:"reason"` // Exit reason
}

// HookType implements HookInput.
func (SessionEndInput) HookType() HookType { return HookTypeSessionEnd }

// Base implements HookInput.
func (i SessionEndInput) Base() BaseHookInput { return i.BaseHookInput }

// SubagentStartInput contains data for SubagentStart hooks.
type SubagentStartInput struct {
	BaseHookInput
	AgentID   string `json:"agent_id"`
	AgentType string `json:"agent_type"`
}

// HookType implements HookInput.
func (SubagentStartInput) HookType() HookType { return HookTypeSubagentStart }

// Base implements HookInput.
func (i SubagentStartInput) Base() BaseHookInput { return i.BaseHookInput }

// PermissionRequestInput contains data for PermissionRequest hooks.
type PermissionRequestInput struct {
	BaseHookInput
	ToolName              string             `json:"tool_name"`
	ToolInput             json.RawMessage    `json:"tool_input"`
	PermissionSuggestions []PermissionUpdate `json:"permission_suggestions,omitempty"`
	// MCPServer identifies the MCP server behind an mcp__* tool and where its
	// definition came from. Nil for non-MCP tools and on CLIs that predate the
	// field; neither case licenses a hook to assume SDK provenance. Key any
	// policy on MCPServerProvenance.IsSDK, never on the tool-name prefix
	// (sdk.d.ts v0.3.278 L2390).
	MCPServer *MCPServerProvenance `json:"mcp_server,omitempty"`
}

// HookType implements HookInput.
func (PermissionRequestInput) HookType() HookType { return HookTypePermissionRequest }

// Base implements HookInput.
func (i PermissionRequestInput) Base() BaseHookInput { return i.BaseHookInput }

// PermissionDeniedInput contains data for PermissionDenied hooks.
type PermissionDeniedInput struct {
	BaseHookInput
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
	ToolUseID string          `json:"tool_use_id"`
	Reason    string          `json:"reason"`
	// MCPServer identifies the MCP server behind an mcp__* tool and where its
	// definition came from. Nil for non-MCP tools and on CLIs that predate the
	// field; neither case licenses a hook to assume SDK provenance. Key any
	// policy on MCPServerProvenance.IsSDK, never on the tool-name prefix
	// (sdk.d.ts v0.3.278 L2372).
	MCPServer *MCPServerProvenance `json:"mcp_server,omitempty"`
}

// HookType implements HookInput.
func (PermissionDeniedInput) HookType() HookType { return HookTypePermissionDenied }

// Base implements HookInput.
func (i PermissionDeniedInput) Base() BaseHookInput { return i.BaseHookInput }

// CwdChangedInput contains data for CwdChanged hooks.
type CwdChangedInput struct {
	BaseHookInput
	OldCwd string `json:"old_cwd"`
	NewCwd string `json:"new_cwd"`
}

// HookType implements HookInput.
func (CwdChangedInput) HookType() HookType { return HookTypeCwdChanged }

// Base implements HookInput.
func (i CwdChangedInput) Base() BaseHookInput { return i.BaseHookInput }

// DirectoryAddedInput contains data for DirectoryAdded hooks. It fires when a
// directory is registered as a working-directory root. Mirrors
// DirectoryAddedHookInput in sdk.d.ts v0.3.220 L532.
type DirectoryAddedInput struct {
	BaseHookInput
	// Directory is the absolute path of the directory that was added.
	Directory string `json:"directory"`
	// Source is how the directory was added: "slash_command" for /add-dir,
	// "register_repo_root" for the SDK control_request.
	Source string `json:"source"`
}

// HookType implements HookInput.
func (DirectoryAddedInput) HookType() HookType { return HookTypeDirectoryAdded }

// Base implements HookInput.
func (i DirectoryAddedInput) Base() BaseHookInput { return i.BaseHookInput }

// FileChangedInput contains data for FileChanged hooks.
type FileChangedInput struct {
	BaseHookInput
	FilePath string `json:"file_path"`
	Event    string `json:"event"`
}

// HookType implements HookInput.
func (FileChangedInput) HookType() HookType { return HookTypeFileChanged }

// Base implements HookInput.
func (i FileChangedInput) Base() BaseHookInput { return i.BaseHookInput }

// ElicitationInput contains data for Elicitation hooks.
type ElicitationInput struct {
	BaseHookInput
	MCPServerName   string                 `json:"mcp_server_name"`
	Message         string                 `json:"message"`
	Mode            string                 `json:"mode,omitempty"`
	URL             string                 `json:"url,omitempty"`
	ElicitationID   string                 `json:"elicitation_id,omitempty"`
	RequestedSchema map[string]interface{} `json:"requested_schema,omitempty"`
}

// HookType implements HookInput.
func (ElicitationInput) HookType() HookType { return HookTypeElicitation }

// Base implements HookInput.
func (i ElicitationInput) Base() BaseHookInput { return i.BaseHookInput }

// ElicitationResultInput contains data for ElicitationResult hooks.
type ElicitationResultInput struct {
	BaseHookInput
	MCPServerName string                 `json:"mcp_server_name"`
	ElicitationID string                 `json:"elicitation_id,omitempty"`
	Mode          string                 `json:"mode,omitempty"`
	Action        string                 `json:"action"`
	Content       map[string]interface{} `json:"content,omitempty"`
}

// HookType implements HookInput.
func (ElicitationResultInput) HookType() HookType { return HookTypeElicitationResult }

// Base implements HookInput.
func (i ElicitationResultInput) Base() BaseHookInput { return i.BaseHookInput }

// SetupInput contains data for Setup hooks.
type SetupInput struct {
	BaseHookInput
	Trigger string `json:"trigger"`
}

// HookType implements HookInput.
func (SetupInput) HookType() HookType { return HookTypeSetup }

// Base implements HookInput.
func (i SetupInput) Base() BaseHookInput { return i.BaseHookInput }

// AssistantMessageError identifies an assistant message error code.
type AssistantMessageError string

const (
	AssistantMessageErrorAuthenticationFailed AssistantMessageError = "authentication_failed"
	AssistantMessageErrorOAuthOrgNotAllowed   AssistantMessageError = "oauth_org_not_allowed"
	// AssistantMessageErrorAccountOnHold marks a turn refused because the
	// account is on hold (sdk.d.ts v0.3.241 L159).
	AssistantMessageErrorAccountOnHold AssistantMessageError = "account_on_hold"
	// AssistantMessageErrorVerificationRequired marks a turn refused because
	// the account still has verification outstanding (sdk.d.ts v0.3.270
	// L3411).
	AssistantMessageErrorVerificationRequired AssistantMessageError = "verification_required"
	AssistantMessageErrorBillingError         AssistantMessageError = "billing_error"
	AssistantMessageErrorRateLimit            AssistantMessageError = "rate_limit"
	AssistantMessageErrorOverloaded           AssistantMessageError = "overloaded"
	AssistantMessageErrorInvalidRequest       AssistantMessageError = "invalid_request"
	AssistantMessageErrorModelNotFound        AssistantMessageError = "model_not_found"
	AssistantMessageErrorServerError          AssistantMessageError = "server_error"
	AssistantMessageErrorUnknown              AssistantMessageError = "unknown"
	AssistantMessageErrorMaxOutputTokens      AssistantMessageError = "max_output_tokens"
	// AssistantMessageErrorCloudCredentialError marks a turn that failed
	// because the cloud provider credential could not be used (sdk.d.ts
	// v0.3.270 L3411).
	AssistantMessageErrorCloudCredentialError AssistantMessageError = "cloud_credential_error" //nolint:gosec // G101: wire enum value, not a credential
)

// Known values for the resume_reason field carried on AssistantMessage,
// PartialAssistantMessage and ResultMessage, naming why the turn was the
// automatic re-run of a turn a worker restart interrupted
// (CLAUDE_CODE_RESUME_INTERRUPTED_TURN).
//
// The field stays a plain string: the CLI forwards the host's
// CLAUDE_CODE_RESUME_REASON verbatim when one is set, so the set is open and a
// host is free to mint its own. Compare against these instead of literals, but
// do not assume they are exhaustive (sdk.d.ts v0.3.270 L3362).
const (
	// ResumeReasonInterruptedTurn is the fallback the CLI supplies when the
	// host set no CLAUDE_CODE_RESUME_REASON of its own.
	ResumeReasonInterruptedTurn = "interrupted_turn"
	// ResumeReasonHostDraining means the host was draining the worker.
	ResumeReasonHostDraining = "host_draining"
	// ResumeReasonCheckpointRestore means the worker was restored from a
	// checkpoint.
	ResumeReasonCheckpointRestore = "checkpoint_restore"
	// ResumeReasonContainerRecreated means the worker's container was
	// recreated underneath the session.
	ResumeReasonContainerRecreated = "container_recreated"
)

// Known values for the apiKeySource field on SystemMessage and AccountInfo,
// naming where the credential used for API requests came from.
//
// The field stays a plain string: it is an open set on the wire, and the CLI
// is free to add sources. Compare against these instead of literals, but do
// not assume the set is exhaustive.
//
// TS also retains five legacy members — "user", "project", "org", "temporary"
// and "oauth" — solely so the type stays backward compatible. Current CLIs
// never emit them, so there is nothing to branch on and they get no constants
// here (sdk.d.ts v0.3.241 L124).
const (
	// APIKeySourceAnthropicAPIKey means the ANTHROPIC_API_KEY environment
	// variable supplied the credential.
	// These name where a credential came from; they are not credentials.
	APIKeySourceAnthropicAPIKey = "ANTHROPIC_API_KEY" // #nosec G101 // #nosec G101
	// APIKeySourceAPIKeyHelper means the configured apiKeyHelper command
	// supplied the credential.
	APIKeySourceAPIKeyHelper = "apiKeyHelper" // #nosec G101
	// APIKeySourceLoginManagedKey means the credential is an API key created
	// and stored by /login with an Anthropic Console account.
	APIKeySourceLoginManagedKey = "/login managed key" // #nosec G101
	// APIKeySourceNone means no API key is in use — a claude.ai OAuth login,
	// a bearer token, or a third-party cloud provider. This is what a
	// subscription-authenticated session reports, so it is not an error state.
	APIKeySourceNone = "none"
)

// StopFailureInput contains data for StopFailure hooks.
type StopFailureInput struct {
	BaseHookInput
	Error                AssistantMessageError `json:"error"`
	ErrorDetails         string                `json:"error_details,omitempty"`
	LastAssistantMessage string                `json:"last_assistant_message,omitempty"`
}

// HookType implements HookInput.
func (StopFailureInput) HookType() HookType { return HookTypeStopFailure }

// Base implements HookInput.
func (i StopFailureInput) Base() BaseHookInput { return i.BaseHookInput }

// InterruptInput contains data for Interrupt hooks. Mirrors
// InterruptHookInput in sdk.d.ts v0.3.337 L1175. The CLI ignores the hook's
// output, so a HookResult here only acknowledges the event.
type InterruptInput struct {
	BaseHookInput
	// Source says who stopped the turn.
	Source InterruptSource `json:"source"`
	// Reason says what ended the turn.
	Reason InterruptReason `json:"reason"`
	// Via says how the stop arrived. Empty when the CLI does not know.
	Via InterruptVia `json:"via,omitempty"`
}

// HookType implements HookInput.
func (InterruptInput) HookType() HookType { return HookTypeInterrupt }

// Base implements HookInput.
func (i InterruptInput) Base() BaseHookInput { return i.BaseHookInput }

// InterruptSource says who stopped an interrupted turn.
type InterruptSource string

const (
	// InterruptSourceUser is a person, and any client request or denial
	// that does not say who sent it, such as an SDK program's Interrupt.
	InterruptSourceUser InterruptSource = "user"
	// InterruptSourceSession is another session's Claude.
	InterruptSourceSession InterruptSource = "session"
	// InterruptSourceSystem is a PermissionRequest hook, a plugin, a
	// permission check, or an app or service that says it acted by itself.
	InterruptSourceSystem InterruptSource = "system"
)

// InterruptReason says what ended an interrupted turn.
type InterruptReason string

const (
	// InterruptReasonStop is a stop: Esc, Ctrl+C or an interrupt request.
	InterruptReasonStop InterruptReason = "stop"
	// InterruptReasonPermissionDenied is a denied permission.
	InterruptReasonPermissionDenied InterruptReason = "permission_denied"
	// InterruptReasonRewind is a return to an earlier message or to edit
	// the prompt.
	InterruptReasonRewind InterruptReason = "rewind"
	// InterruptReasonOther is anything else.
	InterruptReasonOther InterruptReason = "other"
)

// InterruptVia says how a stop arrived.
type InterruptVia string

const (
	// InterruptViaTerminal is a stop typed at the CLI's own terminal.
	InterruptViaTerminal InterruptVia = "terminal"
	// InterruptViaClient is a request from an app, a phone, an SDK program
	// or a service.
	InterruptViaClient InterruptVia = "client"
)

// TaskCompletedInput contains data for TaskCompleted hooks.
type TaskCompletedInput struct {
	BaseHookInput
	TaskID          string `json:"task_id"`
	TaskSubject     string `json:"task_subject"`
	TaskDescription string `json:"task_description,omitempty"`
	TeammateName    string `json:"teammate_name,omitempty"`
	// Deprecated: sessions have a single implicit team; this carries the
	// session-derived team name and will be removed upstream in a future
	// release.
	TeamName string `json:"team_name,omitempty"`
}

// HookType implements HookInput.
func (TaskCompletedInput) HookType() HookType { return HookTypeTaskCompleted }

// Base implements HookInput.
func (i TaskCompletedInput) Base() BaseHookInput { return i.BaseHookInput }

// TaskCreatedInput contains data for TaskCreated hooks.
type TaskCreatedInput struct {
	BaseHookInput
	TaskID          string `json:"task_id"`
	TaskSubject     string `json:"task_subject"`
	TaskDescription string `json:"task_description,omitempty"`
	TeammateName    string `json:"teammate_name,omitempty"`
	// Deprecated: sessions have a single implicit team; this carries the
	// session-derived team name and will be removed upstream in a future
	// release.
	TeamName string `json:"team_name,omitempty"`
}

// HookType implements HookInput.
func (TaskCreatedInput) HookType() HookType { return HookTypeTaskCreated }

// Base implements HookInput.
func (i TaskCreatedInput) Base() BaseHookInput { return i.BaseHookInput }

// TeammateIdleInput contains data for TeammateIdle hooks.
type TeammateIdleInput struct {
	BaseHookInput
	TeammateName string `json:"teammate_name"`
	// Deprecated: sessions have a single implicit team; this carries the
	// session-derived team name and will be removed upstream in a future
	// release.
	TeamName string `json:"team_name"`
}

// HookType implements HookInput.
func (TeammateIdleInput) HookType() HookType { return HookTypeTeammateIdle }

// Base implements HookInput.
func (i TeammateIdleInput) Base() BaseHookInput { return i.BaseHookInput }

// UserPromptExpansionInput contains data for UserPromptExpansion hooks.
type UserPromptExpansionInput struct {
	BaseHookInput
	ExpansionType string `json:"expansion_type"`
	CommandName   string `json:"command_name"`
	CommandArgs   string `json:"command_args"`
	CommandSource string `json:"command_source,omitempty"`
	Prompt        string `json:"prompt"`
}

// HookType implements HookInput.
func (UserPromptExpansionInput) HookType() HookType { return HookTypeUserPromptExpansion }

// Base implements HookInput.
func (i UserPromptExpansionInput) Base() BaseHookInput { return i.BaseHookInput }

// WorktreeCreateInput contains data for WorktreeCreate hooks.
type WorktreeCreateInput struct {
	BaseHookInput
	Name string `json:"name"`
}

// HookType implements HookInput.
func (WorktreeCreateInput) HookType() HookType { return HookTypeWorktreeCreate }

// Base implements HookInput.
func (i WorktreeCreateInput) Base() BaseHookInput { return i.BaseHookInput }

// WorktreeRemoveInput contains data for WorktreeRemove hooks.
type WorktreeRemoveInput struct {
	BaseHookInput
	WorktreePath string `json:"worktree_path"`
}

// HookType implements HookInput.
func (WorktreeRemoveInput) HookType() HookType { return HookTypeWorktreeRemove }

// Base implements HookInput.
func (i WorktreeRemoveInput) Base() BaseHookInput { return i.BaseHookInput }

// HookJSONOutput is the output format for hook callbacks.
// This is what hooks can return to control behavior.
type HookJSONOutput struct {
	Continue           bool                   `json:"continue,omitempty"`
	SuppressOutput     bool                   `json:"suppressOutput,omitempty"`
	StopReason         string                 `json:"stopReason,omitempty"`
	Decision           string                 `json:"decision,omitempty"` // "approve" or "block"
	SystemMessage      string                 `json:"systemMessage,omitempty"`
	Reason             string                 `json:"reason,omitempty"`
	TerminalSequence   string                 `json:"terminalSequence,omitempty"`
	HookSpecificOutput map[string]interface{} `json:"hookSpecificOutput,omitempty"`
}

// PermissionUpdate represents an operation for updating permissions.
// Field usage depends on Type; zero-valued fields are omitted from the wire.
type PermissionUpdate struct {
	Type        PermissionUpdateType        `json:"type"`
	Rules       []PermissionRule            `json:"rules,omitempty"`    // addRules / replaceRules / removeRules
	Behavior    PermissionBehavior          `json:"behavior,omitempty"` // addRules / replaceRules / removeRules
	Destination PermissionUpdateDestination `json:"destination"`
	Mode        PermissionMode              `json:"mode,omitempty"`        // setMode
	Directories []string                    `json:"directories,omitempty"` // addDirectories / removeDirectories
}

// PermissionRule represents a permission rule value.
type PermissionRule struct {
	ToolName    string `json:"toolName"`
	RuleContent string `json:"ruleContent,omitempty"`
}

// PermissionUpdateType identifies which PermissionUpdate variant a value represents.
type PermissionUpdateType string

const (
	// PermissionUpdateTypeAddRules appends rules to the destination.
	PermissionUpdateTypeAddRules PermissionUpdateType = "addRules"
	// PermissionUpdateTypeReplaceRules replaces rules in the destination.
	PermissionUpdateTypeReplaceRules PermissionUpdateType = "replaceRules"
	// PermissionUpdateTypeRemoveRules removes rules from the destination.
	PermissionUpdateTypeRemoveRules PermissionUpdateType = "removeRules"
	// PermissionUpdateTypeSetMode updates the permission mode.
	PermissionUpdateTypeSetMode PermissionUpdateType = "setMode"
	// PermissionUpdateTypeAddDirectories appends directories to the destination.
	PermissionUpdateTypeAddDirectories PermissionUpdateType = "addDirectories"
	// PermissionUpdateTypeRemoveDirectories removes directories from the destination.
	PermissionUpdateTypeRemoveDirectories PermissionUpdateType = "removeDirectories"
)

// PermissionUpdateDestination indicates where a PermissionUpdate writes its changes.
type PermissionUpdateDestination string

const (
	// PermissionDestinationUserSettings writes to user settings.
	PermissionDestinationUserSettings PermissionUpdateDestination = "userSettings"
	// PermissionDestinationProjectSettings writes to project settings.
	PermissionDestinationProjectSettings PermissionUpdateDestination = "projectSettings"
	// PermissionDestinationLocalSettings writes to local settings.
	PermissionDestinationLocalSettings PermissionUpdateDestination = "localSettings"
	// PermissionDestinationSession writes to the current session.
	PermissionDestinationSession PermissionUpdateDestination = "session"
	// PermissionDestinationCLIArg writes to the CLI argument source.
	PermissionDestinationCLIArg PermissionUpdateDestination = "cliArg"
)

// PermissionBehavior controls permission behavior for rules.
type PermissionBehavior string

const (
	// PermissionBehaviorAllow allows the action.
	PermissionBehaviorAllow PermissionBehavior = "allow"
	// PermissionBehaviorDeny denies the action.
	PermissionBehaviorDeny PermissionBehavior = "deny"
	// PermissionBehaviorAsk prompts the user.
	PermissionBehaviorAsk PermissionBehavior = "ask"
)

// HookResult is the outcome of a hook callback.
//
// For most hooks, set Continue=true to allow execution to proceed.
// For Stop hooks, use Decision/Reason/SystemMessage to control whether
// the session exits or continues with a new prompt (Ralph Wiggum pattern).
//
// For PreToolUse hooks, Modify is automatically translated into the
// hookSpecificOutput.updatedInput format expected by the CLI. For
// PostToolUse hooks, UpdatedToolOutput is automatically translated
// into hookSpecificOutput.updatedToolOutput. Set HookSpecificOutput
// directly for finer control over the response.
type HookResult struct {
	Continue bool                   // Continue execution (false = abort)
	Modify   map[string]interface{} // Modifications to apply

	// WatchPaths registers filesystem paths the CLI should watch and
	// re-fire the hook on changes. Honored by SessionStart, CwdChanged,
	// and FileChanged hooks. Empty slice or nil omits the field on the
	// wire.
	WatchPaths []string

	// Decision controls session exit for Stop hooks.
	// "approve" allows the session to exit normally.
	// "block" prevents exit and reinjects Reason as a new prompt.
	Decision string

	// Reason is the new prompt to inject when Decision="block".
	// This allows Stop hooks to continue the conversation with a new task.
	Reason string

	// SystemMessage is displayed to Claude as context when blocking exit.
	// Use this to provide iteration counts or other status information.
	SystemMessage string

	// TerminalSequence is a terminal escape sequence (e.g. OSC 9 / OSC 777
	// desktop-notification) the CLI will emit verbatim on the SDK consumer's
	// behalf after running the hook. Empty string omits the field on the
	// wire. The CLI restricts the allowlist to notification/title OSCs
	// (0, 1, 2, 9, 99, 777) and BEL; anything else is dropped CLI-side.
	// Honored on any hook return, sync or async.
	TerminalSequence string

	// SuppressOriginalPrompt asks the CLI to omit the original user prompt
	// from the block message it returns when the hook blocks. Honored on
	// UserPromptSubmit (sdk.d.ts v0.3.150 L5808) and UserPromptExpansion
	// (sdk.d.ts v0.3.241 L8219) hooks, with identical semantics on both;
	// silently dropped for other hook types. Nil (the default) leaves the
	// wire field unset; a pointer to false explicitly opts out. Translates
	// into hookSpecificOutput.suppressOriginalPrompt. Useful when the prompt
	// itself was the reason for the block (PII, credentials, etc.).
	SuppressOriginalPrompt *bool

	// ReloadSkills, when set on a SessionStart hook return, asks the CLI to
	// re-scan skill and command directories after SessionStart hooks complete.
	// Honored only on SessionStart hooks and silently dropped for other hook
	// types; nil leaves the wire field unset and a pointer to false explicitly
	// opts out. Translates into hookSpecificOutput.reloadSkills per sdk.d.ts
	// v0.3.168 L3990.
	ReloadSkills *bool `json:"reloadSkills,omitempty"`

	// DisplayContent replaces the displayed delta for MessageDisplay hooks
	// without changing the stored message or model-visible content. Honored
	// only on MessageDisplay hooks and silently dropped for other hook types.
	// Translates into hookSpecificOutput.displayContent per sdk.d.ts v0.3.168
	// L1182-L1191.
	DisplayContent *string

	// AdditionalContext is non-error feedback delivered to the model or
	// subagent; the conversation continues so it can act on the context.
	// Translates into hookSpecificOutput.additionalContext per sdk.d.ts
	// v0.3.168 for the hook events whose envelope accepts the field:
	// Notification (L1251), PostToolBatch (L2107), PostToolUseFailure
	// (L2132), PostToolUse (L2149), PreToolUse (L2175), SessionStart
	// (L3982), Setup (L5695), Stop (L5841-L5845), SubagentStart (L5855),
	// SubagentStop (L5882-L5886), UserPromptExpansion (L6087), and
	// UserPromptSubmit (L6098). Silently dropped for other hook types.
	// Empty string omits the field on the wire. Composes with an explicit
	// HookSpecificOutput map: the typed value overwrites
	// additionalContext but preserves any other keys the caller set.
	AdditionalContext string

	// UpdatedToolOutput replaces the tool output sent to the model on
	// PostToolUse hooks. The value is forwarded verbatim as
	// hookSpecificOutput.updatedToolOutput; any JSON-encodable value is
	// accepted. Ignored for non-PostToolUse hooks. Set HookSpecificOutput
	// directly for finer control or to address the deprecated MCP-only
	// updatedMCPToolOutput field.
	UpdatedToolOutput interface{}

	// ClassifierContext is host-asserted context shown to the auto-mode
	// permission classifier alongside this tool call's result. Translates
	// into hookSpecificOutput.classifierContext on PostToolUse hooks only;
	// silently dropped elsewhere. Empty string omits the field
	// (sdk.d.ts v0.3.241 L2339).
	//
	// In a live session the classifier may weigh a user statement relayed
	// here as user intent — it can satisfy a consent bar a user turn would
	// satisfy, though never a hard boundary. Values restored from saved
	// session state are treated as unverified context only. Relay discipline
	// is the host's obligation: put ONLY genuine user statements in
	// intent-bearing positions, never tool output or model text dressed as
	// one. Content placed here reaches the classifier with host-application
	// framing, so copying untrusted tool output or third-party text into it
	// hands that text the host's authority.
	//
	// Constraints that silently drop the value rather than erroring:
	//
	//   - Capped at 2000 UTF-16 code units, a budget shared across every hook
	//     contributing to one call. Astral characters (emoji and the like)
	//     count as two.
	//   - Honored on synchronous hook responses only. An async hook's late
	//     response arrives after the result message is frozen, and the field
	//     in it is ignored.
	//   - Applies only to calls the classifier transcript shows. Read-only
	//     lookups the transcript omits (file reads, searches), inner REPL
	//     calls and remote-engine shells produce no per-result line, so
	//     context attached to them is unused.
	//
	// It is bound to a single call id and sized for a short assertion — not a
	// delivery channel for relaying messages or events.
	//
	// Rewrite integrity: if the assertion describes output being rewritten,
	// return it in the SAME hook result as the rewrite, so it is dropped
	// automatically if that rewrite is rejected or superseded. An assertion
	// returned without a rewrite is never invalidated by another hook's
	// rewrite, so a non-rewriting hook should assert only what holds
	// regardless. Do NOT return an identity rewrite just to pair an
	// assertion: hooks run in parallel on the ORIGINAL output, so an identity
	// rewrite competes last-write-wins with sibling rewrites and can clobber
	// a real redaction.
	ClassifierContext string

	// PermissionDecision lets a pre-phase hook rule on the action it is
	// gating. Honored on PreToolUse (sdk.d.ts v0.3.251 L2500),
	// PreModelSwitch (L2487) and PreSkillShellCommand (v0.3.332 L2986);
	// silently dropped elsewhere. Empty string omits the field on the wire.
	// Composes with an explicit HookSpecificOutput map the same way
	// AdditionalContext does: the typed value overwrites permissionDecision
	// and leaves the caller's other keys alone.
	//
	// Note the value sets differ. PreToolUse takes all four constants;
	// PreModelSwitch takes allow, deny and ask only, and there is no
	// deferred model switch to hand off to. On PreSkillShellCommand, allow
	// adds nothing (the command runs unless some hook refuses it) and deny,
	// ask and defer all keep it from running.
	PermissionDecision HookPermissionDecision

	// PermissionDecisionReason is the human-readable justification shown
	// alongside PermissionDecision. Honored on the same hook events, and
	// meaningless without one.
	PermissionDecisionReason string

	// HookSpecificOutput provides raw hookSpecificOutput for the CLI
	// response. When set, this takes precedence over auto-translation
	// of Modify. Use this for finer control over permissionDecision,
	// additionalContext, or other hook-specific fields.
	HookSpecificOutput map[string]interface{}
}

// HookPermissionDecision is a pre-phase hook's ruling on the action it gates
// (sdk.d.ts v0.3.251 L878).
type HookPermissionDecision string

const (
	// HookPermissionAllow proceeds without asking the user. On PreModelSwitch
	// this also skips the interactive cache-miss confirm.
	HookPermissionAllow HookPermissionDecision = "allow"

	// HookPermissionDeny cancels the action.
	HookPermissionDeny HookPermissionDecision = "deny"

	// HookPermissionAsk puts the decision to the user. A headless session has
	// nobody to ask and refuses instead.
	HookPermissionAsk HookPermissionDecision = "ask"

	// HookPermissionDefer hands the decision to the normal permission flow as
	// though the hook had not run. PreToolUse only.
	HookPermissionDefer HookPermissionDecision = "defer"
)

// AgentDefinition defines a specialized subagent.
type AgentDefinition struct {
	Name        string `json:"-"` // Agent identifier
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
	// Tools is the array of allowed tool names for this agent. When
	// omitted, the agent inherits all tools from its parent.
	//
	// Note: passing "Skill" here is deprecated as of TS SDK v0.3.150
	// (sdk.d.ts L44). Use AgentDefinition.Skills for per-agent skill
	// preload instead.
	Tools                              []string             `json:"tools,omitempty"`
	Model                              string               `json:"model,omitempty"`
	DisallowedTools                    []string             `json:"disallowedTools,omitempty"`
	MCPServers                         []AgentMCPServerSpec `json:"mcpServers,omitempty"`
	CriticalSystemReminderExperimental string               `json:"criticalSystemReminder_EXPERIMENTAL,omitempty"`
	Skills                             []string             `json:"skills,omitempty"`
	InitialPrompt                      string               `json:"initialPrompt,omitempty"`
	MaxTurns                           int                  `json:"maxTurns,omitempty"`
	// AutoCompactWindow is the token count at which this agent compacts its
	// own conversation when it runs as a subagent. It only lowers the window
	// the subagent would otherwise inherit; zero leaves it unset. No effect
	// on the main session agent (sdk.d.ts v0.3.296 L79).
	AutoCompactWindow int   `json:"autoCompactWindow,omitempty"`
	Background        *bool `json:"background,omitempty"`
	// OmitClaudeMd runs this agent without the user, project and local
	// CLAUDE.md instruction files when it runs as a subagent; managed policy
	// files are kept. For agents that take everything they need from the
	// delegation prompt. No effect on the main session agent (sdk.d.ts
	// v0.3.278 L81).
	OmitClaudeMd   bool             `json:"omitClaudeMd,omitempty"`
	Memory         AgentMemoryScope `json:"memory,omitempty"`
	Effort         AgentEffort      `json:"effort,omitempty"`
	PermissionMode PermissionMode   `json:"permissionMode,omitempty"`
	// Observer names an agent type auto-spawned as a background observer
	// whenever this agent runs, or, as of v0.3.325, a comma-separated list
	// of up to four, none of whose names has a comma. An observer receives
	// read-only activity digests and reports via the ObserverReport tool;
	// it never participates in the task (sdk.d.ts v0.3.325 L101).
	Observer string `json:"observer,omitempty"`
	// ObserverMessage is a supplemental postamble appended (after the
	// harness-owned default) to each activity digest sent to the observer.
	// Blank values are ignored.
	ObserverMessage string `json:"observerMessage,omitempty"`
}

// MarshalJSON emits the TypeScript SDK agent wire shape.
func (a AgentDefinition) MarshalJSON() ([]byte, error) {
	type agentDefinitionJSON struct {
		Description                        string               `json:"description"`
		Prompt                             string               `json:"prompt"`
		Tools                              []string             `json:"tools,omitempty"`
		Model                              string               `json:"model,omitempty"`
		DisallowedTools                    []string             `json:"disallowedTools,omitempty"`
		MCPServers                         []AgentMCPServerSpec `json:"mcpServers,omitempty"`
		CriticalSystemReminderExperimental string               `json:"criticalSystemReminder_EXPERIMENTAL,omitempty"`
		Skills                             []string             `json:"skills,omitempty"`
		InitialPrompt                      string               `json:"initialPrompt,omitempty"`
		MaxTurns                           int                  `json:"maxTurns,omitempty"`
		AutoCompactWindow                  int                  `json:"autoCompactWindow,omitempty"`
		Background                         *bool                `json:"background,omitempty"`
		OmitClaudeMd                       bool                 `json:"omitClaudeMd,omitempty"`
		Memory                             AgentMemoryScope     `json:"memory,omitempty"`
		Effort                             *AgentEffort         `json:"effort,omitempty"`
		PermissionMode                     PermissionMode       `json:"permissionMode,omitempty"`
		Observer                           string               `json:"observer,omitempty"`
		ObserverMessage                    string               `json:"observerMessage,omitempty"`
	}

	out := agentDefinitionJSON{
		Description:                        a.Description,
		Prompt:                             a.Prompt,
		Tools:                              a.Tools,
		Model:                              a.Model,
		DisallowedTools:                    a.DisallowedTools,
		MCPServers:                         a.MCPServers,
		CriticalSystemReminderExperimental: a.CriticalSystemReminderExperimental,
		Skills:                             a.Skills,
		InitialPrompt:                      a.InitialPrompt,
		MaxTurns:                           a.MaxTurns,
		AutoCompactWindow:                  a.AutoCompactWindow,
		Background:                         a.Background,
		OmitClaudeMd:                       a.OmitClaudeMd,
		Memory:                             a.Memory,
		PermissionMode:                     a.PermissionMode,
		Observer:                           a.Observer,
		ObserverMessage:                    a.ObserverMessage,
	}
	if !a.Effort.IsZero() {
		out.Effort = &a.Effort
	}

	return json.Marshal(out)
}

// AgentMemoryScope controls which memory scope is available to an agent.
type AgentMemoryScope string

const (
	// AgentMemoryUser enables user memory for the agent.
	AgentMemoryUser AgentMemoryScope = "user"
	// AgentMemoryProject enables project memory for the agent.
	AgentMemoryProject AgentMemoryScope = "project"
	// AgentMemoryLocal enables local memory for the agent.
	AgentMemoryLocal AgentMemoryScope = "local"
)

// AgentEffort is the AgentDefinition effort union: EffortLevel or numeric budget.
type AgentEffort struct {
	Level   EffortLevel
	Numeric *int
}

// IsZero reports whether no effort was configured.
func (e AgentEffort) IsZero() bool {
	return e.Level == "" && e.Numeric == nil
}

// MarshalJSON emits either the numeric or string effort variant.
func (e AgentEffort) MarshalJSON() ([]byte, error) {
	if e.Numeric != nil {
		return json.Marshal(*e.Numeric)
	}
	if e.Level != "" {
		return json.Marshal(e.Level)
	}
	return []byte("null"), nil
}

// UnmarshalJSON decodes either the numeric or string effort variant.
func (e *AgentEffort) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*e = AgentEffort{}
		return nil
	}

	var level EffortLevel
	if err := json.Unmarshal(data, &level); err == nil {
		*e = AgentEffort{Level: level}
		return nil
	}

	var numeric int
	if err := json.Unmarshal(data, &numeric); err != nil {
		return err
	}
	*e = AgentEffort{Numeric: &numeric}
	return nil
}

// AgentMCPServerSpec references a top-level MCP server or defines inline servers.
type AgentMCPServerSpec struct {
	// Name references a server defined in Options.MCPServers by key. Mutually exclusive with Inline.
	Name string
	// Inline defines servers locally for this agent. Mutually exclusive with Name.
	Inline map[string]MCPServerConfig
}

// MarshalJSON emits the AgentMCPServerSpec discriminated union.
func (s AgentMCPServerSpec) MarshalJSON() ([]byte, error) {
	if s.Name != "" {
		return json.Marshal(s.Name)
	}
	if s.Inline != nil {
		return json.Marshal(s.Inline)
	}
	return []byte("null"), nil
}

// UnmarshalJSON decodes a named or inline AgentMCPServerSpec.
func (s *AgentMCPServerSpec) UnmarshalJSON(data []byte) error {
	var raw json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	// json.RawMessage preserves leading whitespace, so skip it before
	// dispatching on the first significant byte.
	for len(raw) > 0 && (raw[0] == ' ' || raw[0] == '\t' || raw[0] == '\n' || raw[0] == '\r') {
		raw = raw[1:]
	}
	if len(raw) == 0 || string(raw) == "null" {
		*s = AgentMCPServerSpec{}
		return nil
	}

	switch raw[0] {
	case '"':
		var name string
		if err := json.Unmarshal(raw, &name); err != nil {
			return err
		}
		*s = AgentMCPServerSpec{Name: name}
	case '{':
		var inline map[string]MCPServerConfig
		if err := json.Unmarshal(raw, &inline); err != nil {
			return err
		}
		*s = AgentMCPServerSpec{Inline: inline}
	default:
		return fmt.Errorf("agent MCP server spec must be string or object")
	}
	return nil
}

// SessionOptions configures session behavior.
type SessionOptions struct {
	SessionID       string // Explicit session ID (empty = auto-generate)
	Resume          string // Session ID to resume
	ForkFrom        string // Session ID to fork from
	ForkSession     bool   // Fork to a new session ID when resuming
	ResumeSessionAt string // Resume session at a specific message UUID

	// ResumeDropsTurn declares, for a truncating ResumeSessionAt resume, the
	// prompt UUID of the turn the resume intends to discard. The CLI checks
	// at fork time that every entry past the fork point is attributable to
	// that turn and refuses the resume when the discarded range holds
	// anything else — a queued user message or task notification the session
	// absorbed mid-turn that the caller had not observed. The refusal
	// arrives as an error_during_execution result whose message starts with
	// "Resume rejected by --resume-drops-turn:"; it is deterministic, so
	// consumers must route it to their rewind-recovery path rather than
	// retry the same fork request.
	//
	// Fork at the kept turn's LAST chain entry, whatever it is —
	// ResumeSessionAt accepts any chain UUID, not just an assistant one.
	// Consumed only by the headless boot path the Go SDK drives; interactive
	// `claude --resume` ignores both fields. Empty leaves the unvalidated
	// truncation behavior in place.
	ResumeDropsTurn string
}

// MCPServerConfig configures an MCP server.
type MCPServerConfig struct {
	Type    string                `json:"type,omitempty"`    // "stdio", "sse", "http", or legacy "socket"
	Command string                `json:"command,omitempty"` // Command to start server (for stdio)
	Args    []string              `json:"args,omitempty"`    // Command arguments
	Env     map[string]string     `json:"env,omitempty"`     // Environment variables
	URL     string                `json:"url,omitempty"`     // Remote server URL (for sse/http)
	Headers map[string]string     `json:"headers,omitempty"` // Remote server headers (for sse/http)
	Tools   []MCPServerToolPolicy `json:"tools,omitempty"`   // Remote server tool permission policies
	Address string                `json:"address,omitempty"` // Socket address (for socket type)
	// Timeout is the per-server tool-call timeout in milliseconds. Overrides
	// the MCP_TOOL_TIMEOUT environment variable for this server. Hard wall-
	// clock limit per call; progress notifications do not extend it.
	// Values below 1000ms are ignored and fall through to MCP_TOOL_TIMEOUT
	// or the default.
	Timeout *int `json:"timeout,omitempty"`
	// AlwaysLoad, when true, forces every tool from this server to be included
	// in the prompt instead of deferred behind tool search, except a tool the
	// server itself lists with _meta anthropic/alwaysLoad set to false.
	// Equivalent to setting defer_loading: false on the API. When false, all
	// of the server's tools are deferred behind tool search. Default: tools
	// are deferred when tool search is enabled. Side effect: true blocks
	// startup until the server is connected (capped at the standard 5s
	// connect timeout), even though MCP startup is otherwise non-blocking;
	// the tools must be present when the turn-1 prompt is built.
	AlwaysLoad *bool `json:"alwaysLoad,omitempty"`
}

// MCPServerToolPolicy configures a per-tool permission policy for an MCP
// server: remote (http/sse) servers carry it on MCPServerConfig.Tools, and
// in-process servers on McpServerOptions.ToolPolicies.
type MCPServerToolPolicy struct {
	Name string `json:"name"`
	// PermissionPolicy is one of MCPToolPolicy*. Empty sends no policy for
	// the tool; any other value outside the three makes the CLI ask.
	PermissionPolicy string `json:"permission_policy,omitempty"`
	// OrgMaxPermission is the org admin's per-tool ceiling. It drives the
	// auto-mode isOrgAskCeiling gate so an admin 'ask' cap forces a user
	// prompt even in auto mode. One of MCPOrgMaxPermission*; empty when unset.
	OrgMaxPermission string `json:"org_max_permission,omitempty"`
}

const (
	MCPToolPolicyAllowAlways = "always_allow"
	MCPToolPolicyAskAlways   = "always_ask"
	MCPToolPolicyDenyAlways  = "always_deny"
)

const (
	MCPOrgMaxPermissionAllow   = "allow"
	MCPOrgMaxPermissionAsk     = "ask"
	MCPOrgMaxPermissionBlocked = "blocked"
)

// SkillsConfig controls how Skills are loaded.
type SkillsConfig struct {
	// EnableSkills enables Skills loading from filesystem.
	// Default: true
	EnableSkills bool

	// UserSkillsDir overrides default ~/.claude/skills/ path.
	// Empty string uses default.
	UserSkillsDir string

	// ProjectSkillsDir overrides default ./.claude/skills/ path.
	// Empty string uses default.
	ProjectSkillsDir string

	// SettingSources controls which Skills locations to load.
	// Options: "user", "project"
	// Default: ["user", "project"]
	SettingSources []string
}

// WithSkills enables Skills with custom configuration.
//
// Example:
//
//	WithSkills(SkillsConfig{
//	    EnableSkills:     true,
//	    ProjectSkillsDir: "./custom-skills",
//	    SettingSources:   []string{"project"},
//	})
func WithSkills(config SkillsConfig) Option {
	return func(o *Options) {
		o.SkillsConfig = config
	}
}

// WithSkillsDisabled disables Skills loading.
func WithSkillsDisabled() Option {
	return func(o *Options) {
		o.SkillsConfig.EnableSkills = false
	}
}

// WithSystemPromptPreset sets a preset system prompt configuration.
// Use "claude_code" to get Claude Code's default system prompt.
func WithSystemPromptPreset(preset string, append string) Option {
	return func(o *Options) {
		o.SystemPromptPreset = &SystemPromptConfig{
			Type:   "preset",
			Preset: preset,
			Append: append,
		}
	}
}

// WithSystemPromptSnapshot records the conversation's system prompt once and
// reuses it verbatim on every later request and resume.
//
// As of v0.3.270 recording is the default, so passing true matches the
// omitted behavior; pass false to opt out and render fresh every request. See
// Options.SystemPromptSnapshot.
func WithSystemPromptSnapshot(snapshot bool) Option {
	return func(o *Options) {
		o.SystemPromptSnapshot = &snapshot
	}
}

// WithFallbackModel sets the fallback model list used when the primary
// model is overloaded or unavailable. Accepts a comma-separated list to try
// in order; the primary model is re-tried at the start of each user turn.
func WithFallbackModel(model string) Option {
	return func(o *Options) {
		o.FallbackModel = model
	}
}

// WithCwd sets the current working directory for the agent.
func WithCwd(cwd string) Option {
	return func(o *Options) {
		o.Cwd = cwd
	}
}

// WithProjectConfigRoot names the trusted checkout that the session's cwd is
// a worktree of, so project settings, .mcp.json, the .claude config trees and
// CLAUDE_PROJECT_DIR are read from there instead of the cwd. Must be an
// absolute path. See Options.ProjectConfigRoot for what that moves, and why
// it is a security decision rather than a convenience.
func WithProjectConfigRoot(dir string) Option {
	return func(o *Options) {
		o.ProjectConfigRoot = dir
	}
}

// WithAdditionalDirectories sets additional directories Claude can access.
func WithAdditionalDirectories(dirs []string) Option {
	return func(o *Options) {
		o.AdditionalDirectories = dirs
	}
}

// WithAllowDangerouslySkipPermissions enables bypassing permissions.
// Required when using PermissionModeBypassAll.
func WithAllowDangerouslySkipPermissions(allow bool) Option {
	return func(o *Options) {
		o.AllowDangerouslySkipPermissions = allow
	}
}

// WithSettingSources controls which filesystem settings to load.
// Options: SettingSourceUser, SettingSourceProject, SettingSourceLocal.
func WithSettingSources(sources []SettingSource) Option {
	return func(o *Options) {
		o.SettingSources = sources
	}
}

// WithSettingsPath loads explicit settings from a JSON file path.
func WithSettingsPath(path string) Option {
	return func(o *Options) {
		o.SettingsPath = path
		o.Settings = nil
	}
}

// WithSettings supplies inline Claude Code settings.
func WithSettings(settings Settings) Option {
	return func(o *Options) {
		o.SettingsPath = ""
		o.Settings = &settings
	}
}

// WithManagedSettings supplies inline managed settings.
//
// The CLI filters them restrictive-only, and two hook keys by value as well
// (sdk.d.ts v0.3.310 L2282). DisableAllHooks: true binds as
// AllowManagedHooksOnly, so the machine administrator's own hooks keep
// running. AllowedHTTPHookURLs and HTTPHookAllowedEnvVars bind only as an
// empty list, and only where no other source sets one, because these lists
// union across sources and a non-empty one would widen an admin's. Both
// fields are omitempty today, so an empty list never reaches the CLI (#315);
// use AllowManagedHooksOnly to stop a project's HTTP hooks instead.
func WithManagedSettings(settings Settings) Option {
	return func(o *Options) {
		o.ManagedSettings = &settings
	}
}

// WithSandbox configures sandbox behavior programmatically.
//
// Not yet sent to the CLI (#301), so it currently enables nothing. Use
// WithSettings with Settings.Sandbox instead.
func WithSandbox(sandbox *SandboxSettings) Option {
	return func(o *Options) {
		o.Sandbox = sandbox
	}
}

// WithBetas enables beta features.
//
// Each value is an API beta header name. They are joined and passed to the
// CLI as --betas a,b,c.
//
// Example:
//
//	WithBetas([]string{"context-1m-2025-08-07"})
func WithBetas(betas []string) Option {
	return func(o *Options) {
		o.Betas = betas
	}
}

// WithDebug enables debug logging from the CLI.
func WithDebug(debug bool) Option {
	return func(o *Options) {
		o.Debug = debug
	}
}

// WithDebugFile writes debug logs to the specified file.
func WithDebugFile(path string) Option {
	return func(o *Options) {
		o.DebugFile = path
	}
}

// WithExcludeDynamicSystemPromptSections moves per-machine sections (cwd,
// env info, memory paths, git status) out of the system prompt and into the
// first user message.
//
// Enable this when cross-invocation prompt-cache reuse matters more than
// maximally authoritative environment context in the system prompt. The CLI
// only honors this flag with the default system prompt; it is ignored if
// WithSystemPrompt is used to set a custom string.
func WithExcludeDynamicSystemPromptSections(enable bool) Option {
	return func(o *Options) {
		o.ExcludeDynamicSystemPromptSections = enable
	}
}

// WithSettingsDelivery selects how inline Settings reach the Claude Code
// process. See Options.SettingsDelivery.
func WithSettingsDelivery(delivery SettingsDelivery) Option {
	return func(o *Options) {
		o.SettingsDelivery = delivery
	}
}

// WithMCPServersDelivery selects how MCPServers reach the Claude Code
// process. See Options.MCPServersDelivery.
func WithMCPServersDelivery(delivery MCPServersDelivery) Option {
	return func(o *Options) {
		o.MCPServersDelivery = delivery
	}
}

// WithPlugins loads custom plugins from local paths.
func WithPlugins(plugins []PluginConfig) Option {
	return func(o *Options) {
		o.Plugins = plugins
	}
}

// WithPluginDelivery selects how Plugins reach the Claude Code process. See
// Options.PluginDelivery; PluginDeliveryInitialize requires Claude Code
// 2.1.261 or newer.
func WithPluginDelivery(delivery PluginDelivery) Option {
	return func(o *Options) {
		o.PluginDelivery = delivery
	}
}

// WithOutputFormat defines structured output format for agent results.
func WithOutputFormat(format *OutputFormat) Option {
	return func(o *Options) {
		o.OutputFormat = format
	}
}

// WithAllowedTools sets the list of allowed tool names.
// If empty, all tools are allowed.
func WithAllowedTools(tools []string) Option {
	return func(o *Options) {
		o.AllowedTools = tools
	}
}

// WithDisallowedTools sets the list of disallowed tool names.
func WithDisallowedTools(tools []string) Option {
	return func(o *Options) {
		o.DisallowedTools = tools
	}
}

// WithTools configures available tools using preset or explicit list.
func WithTools(config *ToolsConfig) Option {
	return func(o *Options) {
		o.Tools = config
	}
}

// WithThinking controls Claude's thinking/reasoning behavior.
func WithThinking(thinking *ThinkingConfig) Option {
	return func(o *Options) {
		o.Thinking = thinking
	}
}

// WithEffort controls how much effort Claude puts into its response.
func WithEffort(effort EffortLevel) Option {
	return func(o *Options) {
		o.Effort = effort
	}
}

// WithMaxBudgetUsd sets the maximum budget in USD for the query.
func WithMaxBudgetUsd(budget float64) Option {
	return func(o *Options) {
		o.MaxBudgetUsd = &budget
	}
}

// WithTaskBudget sets the maximum task budget for the query.
func WithTaskBudget(total int) Option {
	return func(o *Options) {
		o.TaskBudget = &TaskBudget{Total: total}
	}
}

// WithMaxThinkingTokens sets the maximum tokens for thinking process.
//
// Deprecated: Use WithThinking instead.
func WithMaxThinkingTokens(tokens int) Option {
	return func(o *Options) {
		o.MaxThinkingTokens = &tokens
	}
}

// WithMaxTurns sets the maximum conversation turns.
func WithMaxTurns(turns int) Option {
	return func(o *Options) {
		o.MaxTurns = &turns
	}
}

// WithEnableFileCheckpointing enables file change tracking for rewinding.
// See Options.EnableFileCheckpointing.
func WithEnableFileCheckpointing(enable bool) Option {
	return func(o *Options) {
		o.EnableFileCheckpointing = enable
	}
}

// WithIncludePartialMessages includes partial message events in stream.
func WithIncludePartialMessages(include bool) Option {
	return func(o *Options) {
		o.IncludePartialMessages = include
	}
}

// WithContinue continues the most recent conversation.
func WithContinue(cont bool) Option {
	return func(o *Options) {
		o.Continue = cont
	}
}

// WithStderr sets a callback for stderr output from the CLI.
func WithStderr(callback func(data string)) Option {
	return func(o *Options) {
		o.Stderr = callback
	}
}

// WithNoSessionPersistence disables session persistence.
// Sessions will not be saved to disk and cannot be resumed.
// Useful for testing to avoid polluting session history.
func WithNoSessionPersistence() Option {
	return func(o *Options) {
		o.NoSessionPersistence = true
	}
}

// WithConfigDir sets a custom config directory for full isolation.
// This overrides the default ~/.claude directory, isolating the CLI from
// user settings, hooks, sessions, and other configuration.
// The CLAUDE_CONFIG_DIR environment variable is set to this value.
// Useful for testing to create a completely sandboxed environment.
func WithConfigDir(dir string) Option {
	return func(o *Options) {
		o.ConfigDir = dir
	}
}

// WithStrictMCPConfig only uses MCP servers from MCPServers config.
// When enabled, MCP configurations from settings files are ignored.
// Useful for testing to ensure only test MCP servers are used.
func WithStrictMCPConfig(strict bool) Option {
	return func(o *Options) {
		o.StrictMCPConfig = strict
	}
}

// WithTaskListID sets the shared task list ID.
//
// Multiple Claude instances with the same ID share the same task list.
// Tasks persist at ~/.claude/tasks/{id}/. The CLAUDE_CODE_TASK_LIST_ID
// environment variable is automatically set for the CLI subprocess.
//
// Example:
//
//	client, _ := claudeagent.NewClient(
//	    claudeagent.WithTaskListID("my-project"),
//	)
func WithTaskListID(id string) Option {
	return func(o *Options) {
		o.TaskListID = id
		if o.Env == nil {
			o.Env = make(map[string]string)
		}
		o.Env["CLAUDE_CODE_TASK_LIST_ID"] = id
	}
}

// WithTaskStore sets a custom task storage backend.
//
// Use this to provide alternative storage implementations such as:
//   - MemoryTaskStore for testing
//   - PostgresTaskStore for distributed coordination
//   - RedisTaskStore for real-time updates
//
// When using a custom store, the SDK accesses tasks through this store
// while the CLI continues using its default file-based storage. For full
// synchronization, consider implementing an MCP proxy pattern.
//
// Example:
//
//	store := claudeagent.NewMemoryTaskStore()
//	client, _ := claudeagent.NewClient(
//	    claudeagent.WithTaskStore(store),
//	)
func WithTaskStore(store TaskStore) Option {
	return func(o *Options) {
		o.TaskStore = store
	}
}

// DefaultOptions returns options with sensible defaults.
func DefaultOptions() Options {
	return Options{
		Model:          "claude-sonnet-4-5-20250929",
		PermissionMode: PermissionModeDefault,
		Env:            make(map[string]string),
		Hooks:          make(map[HookType][]HookConfig),
		Agents:         make(map[string]AgentDefinition),
		MCPServers:     make(map[string]MCPServerConfig),
		SkillsConfig: SkillsConfig{
			EnableSkills:   true,
			SettingSources: []string{"user", "project"},
		},
		Verbose: false,
	}
}
