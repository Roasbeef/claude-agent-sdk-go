package claudeagent

// SlashCommand represents an available slash command.
type SlashCommand struct {
	Name         string   `json:"name"`              // Command name (without slash)
	Description  string   `json:"description"`       // Command description
	ArgumentHint string   `json:"argumentHint"`      // Hint for command arguments
	Aliases      []string `json:"aliases,omitempty"` // Alternate names resolving to this command (e.g. /cost and /stats both resolve to /usage)
	// Builtin is true when the command is Claude Code's own; absent for a
	// command defined by a user, project, plugin or MCP server. Rows can share
	// a name: when a marked row carries it, /name runs that one; an unmarked
	// row is the one /name runs only when no marked row shares its name. The
	// marker describes the row's name, not its aliases (sdk.d.ts v0.3.278
	// L8938).
	Builtin bool `json:"builtin,omitempty"`
}

// ModelInfo contains information about an available model.
type ModelInfo struct {
	Value       string `json:"value"`       // Model ID to use in API calls
	DisplayName string `json:"displayName"` // Human-readable model name
	Description string `json:"description"` // Model capabilities description
	// ResolvedModel is the canonical wire model id this row's Value
	// resolves to (e.g. "sonnet" -> "claude-sonnet-5"). Lets hosts match a
	// persisted explicit id against the alias row that covers it. Present
	// only for alias rows (sdk.d.ts v0.3.201).
	ResolvedModel string `json:"resolvedModel,omitempty"`
	// CanonicalModel is the canonical model id used for the pricing lookup
	// (e.g. "claude-opus-4-7"). May differ from the raw Value this row is
	// keyed by (provider-specific ids, aliases). sdk.d.ts v0.3.220 L1274.
	CanonicalModel string `json:"canonicalModel,omitempty"`
	// Provider is the API provider that served this model: one of
	// "firstParty", "bedrock", "vertex", "foundry", "anthropicAws",
	// "anthropicGoogleCloud", "mantle", "gateway". sdk.d.ts v0.3.220 L1278.
	Provider string `json:"provider,omitempty"`
}

// AgentInfo describes a subagent available to the Task tool.
type AgentInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Model       string `json:"model,omitempty"`
}

// SDKControlInitializeResponse is the parsed initialize control response.
type SDKControlInitializeResponse struct {
	Commands              []SlashCommand `json:"commands"`
	Agents                []AgentInfo    `json:"agents"`
	OutputStyle           string         `json:"output_style"`
	AvailableOutputStyles []string       `json:"available_output_styles"`
	Models                []ModelInfo    `json:"models"`
	Account               AccountInfo    `json:"account"`
	// ClaudeCodeVersion is the Claude Code version of the process that runs
	// this session's turns — the same value SystemMessage.ClaudeCodeVersion
	// carries on system/init, but available before the first turn, so a
	// caller can gate features straight after Connect. Empty on CLIs that
	// predate the field, and when the responder is not that process and does
	// not know its version (sdk.d.ts v0.3.296 L4623).
	ClaudeCodeVersion string `json:"claude_code_version,omitempty"`
	FastModeState     string `json:"fast_mode_state,omitempty"`
	// FastModeDisabledReason explains why fast mode could not serve, when
	// FastModeState is not "on". Absent when nothing blocks it.
	FastModeDisabledReason FastModeDisabledReason `json:"fast_mode_disabled_reason,omitempty"`
	// HooksApplied reports whether the hooks this initialize carried were
	// registered: true on a session's first initialize, and on a repeated
	// initialize from the process that owns the CLI's stdin — its set replaces
	// the one registered earlier. False when a repeated initialize's hooks were
	// ignored, which happens to a client joining a remote session another
	// client configured.
	//
	// Nil means either the request carried no hooks, or the CLI predates the
	// field — and those are not equivalent, because a CLI that predates it
	// ignored hooks on every repeated initialize. So a nil here after a
	// Reinitialize that did carry hooks is not evidence they took effect.
	//
	// Reinitialize is where a false is actionable: a caller reattaching to a
	// session it did not configure keeps whatever hooks the owning client
	// registered, and its own callbacks will never fire (sdk.d.ts v0.3.241
	// L3752).
	HooksApplied *bool `json:"hooks_applied,omitempty"`
	// HookOnFailureSupported is true on every initialize reply from a CLI
	// that honors HookConfig.OnFailure. Nil from CLIs that predate the
	// option, which ignore it, and from responders that do not run the
	// host's hooks. It says nothing about this request's hooks; HooksApplied
	// does (sdk.d.ts v0.3.319 L4838).
	HookOnFailureSupported *bool `json:"hook_on_failure_supported,omitempty"`
	// ResumesDeferredTool is true when a turn for a tool call a PreToolUse
	// hook deferred will start with no prompt, and a result follows it. The
	// call's hook callbacks answer over stdin, so a host with nothing to write
	// must keep stdin open until that result. This SDK never closes stdin on
	// its own, so it matters only to a host that calls Transport.EndInput.
	// Nil otherwise, and from CLIs that predate the field (sdk.d.ts v0.3.346
	// L5333).
	ResumesDeferredTool *bool `json:"resumes_deferred_tool,omitempty"`
	// PluginsApplied reports whether every plugin this initialize listed is
	// loaded in the process: true when each one is among the plugins loaded at
	// launch, whether they arrived through PluginDeliveryInitialize under
	// --await-initialize or as --plugin-dir flags. A re-sent initialize naming
	// the launch set therefore also reads true.
	//
	// The request's plugin list never loads anything after launch, so a false
	// here is not a transient state that a later initialize can repair — it
	// means the running process does not have those plugins and will not get
	// them. The usual cause is a CLI older than 2.1.261, which ignores
	// --await-initialize's contract entirely.
	//
	// Nil when the request listed no plugins, and on CLIs that predate the
	// field (sdk.d.ts v0.3.263 L4033).
	PluginsApplied *bool `json:"plugins_applied,omitempty"`
	// MCPServersApplied reports whether the MCPServers this initialize sent
	// under MCPServersDeliveryInitialize are the set the process read at
	// launch; a re-sent initialize naming the same set also reads true. True
	// does not mean each one connected: a server missing from system/init's
	// mcp_servers was not loaded. False means the process does not have them
	// and will not get them from a later initialize.
	//
	// Nil when the request sent none, and on CLIs that predate the field,
	// which never read them; Connect then fails with
	// *ErrMCPServersNotDelivered (sdk.d.ts v0.3.330 L5046).
	MCPServersApplied *bool `json:"mcp_servers_applied,omitempty"`
	// SettingsApplied reports whether the Settings this initialize sent under
	// SettingsDeliveryInitialize are the ones the process took at launch; a
	// re-sent initialize with the same settings also reads true. False means
	// this Claude Code knows the field and doesn't confirm these settings
	// (the launch flag was lost on the way, the process started with others,
	// or they nest too deeply to compare). True doesn't say every rule in
	// them is in force; Stream.ListPermissionRules does.
	//
	// Nil when the request carried none, and on CLIs that predate the field.
	// Connect fails with *ErrSettingsNotDelivered on anything but true
	// (sdk.d.ts v0.3.346 L5354).
	SettingsApplied *bool `json:"settings_applied,omitempty"`
}

// McpServerStatus reports the connection status of an MCP server.
type McpServerStatus struct {
	Name       string         `json:"name"`       // Server name
	Status     McpServerState `json:"status"`     // Connection state
	ServerInfo *McpServerInfo `json:"serverInfo"` // Server metadata (if connected)
	// Source is where the server definition came from. It answers the same
	// question MCPServerProvenance.Source does on a permission or hook
	// payload, with the same rule: MCPServerSourceSDK is the only value
	// meaning an in-process server this host registered, and a configured
	// server cannot reach it by sharing the name. Empty on CLIs that predate
	// the field, which means unknown rather than "not an SDK server"
	// (sdk.d.ts v0.3.278 L1197).
	Source MCPServerSource `json:"source,omitempty"`
	// Error describes why the server failed to connect.
	Error string `json:"error,omitempty"`
	// Scope is the configuration scope the server was loaded from (project,
	// user, local, claudeai, managed, ...).
	Scope string `json:"scope,omitempty"`
	// Tools are the tools the server provides; populated once it is
	// connected.
	Tools []McpServerStatusTool `json:"tools,omitempty"`
}

// McpServerStatusTool is one tool a connected MCP server provides, as
// mcp_status reports it.
type McpServerStatusTool struct {
	Name        string                    `json:"name"`
	Description string                    `json:"description,omitempty"`
	Annotations *McpServerToolAnnotations `json:"annotations,omitempty"`
	// Meta carries the MCP Apps (SEP-1865) members of the tool's _meta, for a
	// host that renders the tool's ui:// resource, under the keys the server
	// used: "ui" (an object with resourceUri, a ui:// string, visibility, an
	// array of "model" | "app", and any other member the server sent) and the
	// deprecated flat "ui/resourceUri". The CLI validates and size-bounds
	// each and withholds one that fails, along with every other _meta key.
	// Of a "ui" that fails, only visibility still arrives: the "model" and
	// "app" entries the server listed, or [] when ui is not an object or
	// visibility not an array. So a tool with no visibility declared none,
	// except from a CLI that does not advertise
	// mcp_call_result_not_for_model_v1, which may withhold a failed ui
	// whole. Present only on a tool that declares one, from CLIs advertising the
	// mcp_tool_ui_meta_v1 capability (sdk.d.ts v0.3.310 L1314).
	Meta map[string]interface{} `json:"_meta,omitempty"`
}

// UIResourceURI returns the ui:// resource the tool declares for MCP Apps
// rendering, preferring the nested ui.resourceUri over the deprecated flat
// ui/resourceUri key. Empty when the tool declares neither.
func (t McpServerStatusTool) UIResourceURI() string {
	if ui, ok := t.Meta["ui"].(map[string]interface{}); ok {
		if uri, ok := ui["resourceUri"].(string); ok {
			return uri
		}
	}
	uri, _ := t.Meta["ui/resourceUri"].(string)
	return uri
}

// McpServerToolAnnotations are the behavior hints a server declares for one
// of its tools.
type McpServerToolAnnotations struct {
	ReadOnly    *bool `json:"readOnly,omitempty"`
	Destructive *bool `json:"destructive,omitempty"`
	OpenWorld   *bool `json:"openWorld,omitempty"`
}

// IsSDK reports whether the server is an in-process one this SDK host
// registered. Mirrors MCPServerProvenance.IsSDK, and is false for the empty
// source an older CLI reports.
func (s McpServerStatus) IsSDK() bool {
	return s.Source == MCPServerSourceSDK
}

// McpServerState represents MCP server connection states.
type McpServerState string

const (
	// McpServerStateConnected indicates successful connection.
	McpServerStateConnected McpServerState = "connected"
	// McpServerStateFailed indicates connection failure.
	McpServerStateFailed McpServerState = "failed"
	// McpServerStateNeedsAuth indicates authentication required.
	McpServerStateNeedsAuth McpServerState = "needs-auth"
	// McpServerStatePending indicates connection in progress.
	McpServerStatePending McpServerState = "pending"
	// McpServerStateDisabled indicates the server is configured but turned
	// off.
	McpServerStateDisabled McpServerState = "disabled"
)

// McpServerInfo contains metadata about a connected MCP server.
type McpServerInfo struct {
	Name    string `json:"name"`    // Server name
	Version string `json:"version"` // Server version
}

// SDKControlMcpReadResourceResponse is the server's resources/read result for
// an mcp_read_resource request (sdk.d.ts v0.3.290 L4733).
type SDKControlMcpReadResourceResponse struct {
	Contents []McpResourceContents `json:"contents"`
}

// McpResourceContents is one content item of a resources/read result. Exactly
// one of Text or Blob is normally set.
type McpResourceContents struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
	// Blob is base64, for a binary item.
	Blob string `json:"blob,omitempty"`
	// Meta is the item's own _meta as the server sent it (MCP Apps puts the
	// resource's ui.csp and ui.permissions here), minus keys under the
	// CLI-reserved com.anthropic/ prefix.
	Meta map[string]interface{} `json:"_meta,omitempty"`
}

// McpSetServersResult is the response from Stream.SetMcpServers.
type McpSetServersResult struct {
	Added   []string          `json:"added"`
	Removed []string          `json:"removed"`
	Errors  map[string]string `json:"errors"`
}

// RewindFilesOptions controls a file checkpoint rewind.
type RewindFilesOptions struct {
	DryRun bool `json:"dryRun,omitempty"`
}

// RewindFilesResult is the response from Stream.RewindFiles.
type RewindFilesResult struct {
	CanRewind    bool     `json:"canRewind"`
	Error        string   `json:"error,omitempty"`
	FilesChanged []string `json:"filesChanged,omitempty"`
	Insertions   int      `json:"insertions,omitempty"`
	Deletions    int      `json:"deletions,omitempty"`
	// SkippedLinks counts tracked files NOT restored or deleted because a
	// symlink, hard link, or other non-regular file was detected at the tracked
	// path (or its parent no longer resolves where it pointed at checkpoint
	// time, it is on another computer and the session was resumed, it sits
	// behind a link in a folder sandboxed commands can write, its backup
	// could not be safely read, or a backup failed; see
	// SkippedForFailedBackup). Populated only by a real (non-dryRun) rewind;
	// absent or 0 means no link-safety refusals occurred (sdk.d.ts v0.3.353
	// L4065).
	SkippedLinks int `json:"skippedLinks,omitempty"`
	// SkippedForFailedBackup counts files the rewind leaves as they are
	// because a backup failed: each file whose backup failed at the
	// checkpoint, every file created since such a failure (it may hold text
	// moved out of one), and each file edited since that could not be backed
	// up at all. A real rewind counts them in SkippedLinks too; a DryRun
	// reports this count as well and leaves these files out of FilesChanged
	// (sdk.d.ts v0.3.353 L4071).
	SkippedForFailedBackup int `json:"skippedForFailedBackup,omitempty"`
}

// ReadFileOptions controls Stream.ReadFile.
type ReadFileOptions struct {
	MaxBytes int `json:"maxBytes,omitempty"`
	// Encoding selects how the CLI encodes file bytes in the response.
	// Valid values are "utf-8" (default; lossy for binary) and "base64"
	// (required for arbitrary binary). Empty string lets the CLI pick its
	// default.
	Encoding string `json:"encoding,omitempty"`
}

// SDKControlReadFileResponse contains file contents from Stream.ReadFile.
type SDKControlReadFileResponse struct {
	Contents  string `json:"contents"`
	AbsPath   string `json:"absPath"`
	Truncated bool   `json:"truncated,omitempty"`
	// Encoding is set to "base64" when the CLI honored a base64 request.
	// Empty string means utf-8, including when older CLIs ignore the request.
	Encoding string `json:"encoding,omitempty"`
	// Lossy is set on every utf-8 answer from a current CLI: true when the
	// bytes read were not all valid UTF-8, so Contents has U+FFFD in place of
	// replaced bytes and is not the file's own text (a binary file, another
	// encoding, or a cut inside a character when Truncated is set); false
	// when Contents is exactly the bytes read, even if the file itself
	// contains U+FFFD. Nil on a base64 answer, which is exact, and from an
	// older CLI or tool container, in which case a utf-8 answer may or may
	// not be exact (sdk.d.ts v0.3.319 L5185).
	Lossy *bool `json:"lossy,omitempty"`
}

// SDKControlReloadPluginsResponse reports refreshed session components.
type SDKControlReloadPluginsResponse struct {
	Commands   []SlashCommand    `json:"commands"`
	Agents     []AgentInfo       `json:"agents"`
	Plugins    []PluginInfo      `json:"plugins"`
	McpServers []McpServerStatus `json:"mcpServers"`
	ErrorCount int               `json:"error_count"`

	// Held reports the outcome of the cache-impact check, and is set only
	// when ReloadPluginsOptions.HoldOnCacheImpact asked for one and the CLI
	// ran it.
	//
	// True: nothing was applied. The lists above describe the session as it
	// still is, and CacheImpact says what applying would change. False: the
	// check found no impact and the reload went through. Nil: the request did
	// not ask, or the CLI predates the option and applied the reload
	// unchecked — which is not the same as a check that came back clean
	// (sdk.d.ts v0.3.270 L4564).
	Held *bool `json:"held,omitempty"`

	// CacheImpact describes what applying the held reload would change in the
	// session's tool list. Present only alongside Held == true.
	CacheImpact *ReloadPluginsCacheImpact `json:"cache_impact,omitempty"`
}

// ReloadPluginsCacheImpact describes the tool-list change a held plugin reload
// would make. The server names are plugin-authored and scoped
// plugin:<plugin>:<server> — render-unsafe, so sanitize before display
// (sdk.d.ts v0.3.270 L4571).
type ReloadPluginsCacheImpact struct {
	MCPServersAdded   []string `json:"mcp_servers_added"`
	MCPServersRemoved []string `json:"mcp_servers_removed"`
	// LSPToolChange is whether applying would add or remove the LSP tool.
	// Nil when it would do neither. The "may-" forms mean the preview could
	// not fully see the pending plugin set, so the change is possible rather
	// than certain.
	LSPToolChange *LSPToolChange `json:"lsp_tool_change"`
}

// LSPToolChange is how a held plugin reload would affect the LSP tool.
type LSPToolChange string

const (
	// LSPToolChangeAdds means applying would add the LSP tool.
	LSPToolChangeAdds LSPToolChange = "adds"
	// LSPToolChangeMayAdd means applying might add it — the preview could
	// not fully see the pending plugin set.
	LSPToolChangeMayAdd LSPToolChange = "may-add"
	// LSPToolChangeRemoves means applying would remove the LSP tool.
	LSPToolChangeRemoves LSPToolChange = "removes"
	// LSPToolChangeMayRemove means applying might remove it, with the same
	// caveat as LSPToolChangeMayAdd.
	LSPToolChangeMayRemove LSPToolChange = "may-remove"
)

// SDKControlReloadSkillsResponse reports refreshed skill commands.
type SDKControlReloadSkillsResponse struct {
	Skills []SlashCommand `json:"skills"`
}

// SDKControlReloadOutputStylesResponse reports the output style names after a
// reload — built-in and custom, in the order the initialize response lists them.
type SDKControlReloadOutputStylesResponse struct {
	AvailableOutputStyles []string `json:"available_output_styles"`
}

// PluginInfo describes a plugin loaded by the CLI.
type PluginInfo struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Version is the plugin's version as declared in its plugin.json
	// manifest, emitted verbatim. Plugin-author-controlled — validate before
	// trusting. Omitted when the manifest declares no version (sdk.d.ts
	// v0.3.215).
	Version string `json:"version,omitempty"`
	Source  string `json:"source,omitempty"`
}

// APIProvider names the active CLI API backend. Anthropic OAuth login only
// applies for APIProviderFirstParty; for 3P providers the other AccountInfo
// fields are absent and auth is external (AWS creds, gcloud ADC, etc.).
// APIProviderGateway means the CLI is authenticated against an enterprise
// gateway.
type APIProvider string

const (
	APIProviderFirstParty   APIProvider = "firstParty"
	APIProviderBedrock      APIProvider = "bedrock"
	APIProviderVertex       APIProvider = "vertex"
	APIProviderFoundry      APIProvider = "foundry"
	APIProviderAnthropicAWS APIProvider = "anthropicAws"
	// APIProviderAnthropicGoogleCloud is the Anthropic-managed Google Cloud
	// backend (sdk.d.ts v0.3.215).
	APIProviderAnthropicGoogleCloud APIProvider = "anthropicGoogleCloud"
	APIProviderMantle               APIProvider = "mantle"
	APIProviderGateway              APIProvider = "gateway"
)

// AccountInfo contains user account information.
type AccountInfo struct {
	Email            string      `json:"email,omitempty"`            // User email
	Organization     string      `json:"organization,omitempty"`     // Organization name
	SubscriptionType string      `json:"subscriptionType,omitempty"` // Subscription tier
	TokenSource      string      `json:"tokenSource,omitempty"`      // How token was obtained
	APIKeySource     string      `json:"apiKeySource,omitempty"`     // API key source
	APIProvider      APIProvider `json:"apiProvider,omitempty"`      // Active API backend
}

// SDKControlGetContextUsageResponse mirrors the context usage control response.
type SDKControlGetContextUsageResponse struct {
	Categories   []ContextUsageCategory   `json:"categories"`
	TotalTokens  int                      `json:"totalTokens"`
	MaxTokens    int                      `json:"maxTokens"`
	RawMaxTokens int                      `json:"rawMaxTokens"`
	Percentage   float64                  `json:"percentage"`
	GridRows     [][]ContextUsageGridCell `json:"gridRows"`
	Model        string                   `json:"model"`
	MemoryFiles  []ContextUsageMemoryFile `json:"memoryFiles"`
	McpTools     []ContextUsageMcpTool    `json:"mcpTools"`
	// McpInstructions splits the mcp_instructions category row by server.
	// Only the row's total is counted; each server's share is estimated
	// from the length of its text. Present only when the CLI answers on its
	// own stdio and no server stores or forwards the reply (sdk.d.ts
	// v0.3.310 L4092).
	McpInstructions      []ContextUsageMcpInstructions `json:"mcpInstructions,omitempty"`
	DeferredBuiltinTools []ContextUsageBuiltinTool     `json:"deferredBuiltinTools,omitempty"`
	SystemTools          []ContextUsageSystemTool      `json:"systemTools,omitempty"`
	SystemPromptSections []ContextUsageSection         `json:"systemPromptSections,omitempty"`
	Agents               []ContextUsageAgent           `json:"agents"`
	SlashCommands        *ContextUsageSlashCommands    `json:"slashCommands,omitempty"`
	Skills               *ContextUsageSkills           `json:"skills,omitempty"`
	AutoCompactThreshold *float64                      `json:"autoCompactThreshold,omitempty"`
	IsAutoCompactEnabled bool                          `json:"isAutoCompactEnabled"`
	MessageBreakdown     *ContextUsageMessageBreakdown `json:"messageBreakdown,omitempty"`
	APIUsage             *ContextUsageAPIUsage         `json:"apiUsage"`
}

// SDKControlGetUsageResponse is the structured data behind the `/usage`
// command: session cost/usage totals plus claude.ai plan rate-limit
// utilization windows.
//
// EXPERIMENTAL: the wire shape is unstable upstream and may change or be
// removed in any release without notice. See Stream.GetUsageExperimental.
type SDKControlGetUsageResponse struct {
	// Session is the cost and usage accumulated by the current session.
	Session UsageSession `json:"session"`

	// SubscriptionType is the claude.ai subscription tier ('pro', 'max',
	// 'team', 'enterprise') or nil for API key / 3P provider sessions.
	SubscriptionType *string `json:"subscription_type"`

	// RateLimitsAvailable is false when plan rate limits do not apply (API
	// key, Bedrock, Vertex, or missing profile scope) — RateLimits is nil.
	RateLimitsAvailable bool `json:"rate_limits_available"`

	// RateLimits holds plan rate-limit utilization windows from the
	// claude.ai usage endpoint, or nil when unavailable.
	RateLimits *UsageRateLimits `json:"rate_limits"`

	// Behaviors describes what's contributing to limits usage, from a scan
	// of local transcripts on this machine. Approximate; nil for
	// non-claude.ai-subscriber sessions or when the scan fails.
	Behaviors *UsageBehaviors `json:"behaviors"`
}

// UsageSession is the per-session cost/usage rollup.
type UsageSession struct {
	TotalCostUSD       float64               `json:"total_cost_usd"`
	TotalAPIDurationMS int                   `json:"total_api_duration_ms"`
	TotalDurationMS    int                   `json:"total_duration_ms"`
	TotalLinesAdded    int                   `json:"total_lines_added"`
	TotalLinesRemoved  int                   `json:"total_lines_removed"`
	ModelUsage         map[string]ModelUsage `json:"model_usage"`
}

// UsageRateLimits holds the plan rate-limit utilization windows. Each window
// is a pointer so absent (nil) and present-but-null are both representable.
type UsageRateLimits struct {
	FiveHour          *UsageRateLimitWindow `json:"five_hour,omitempty"`
	SevenDay          *UsageRateLimitWindow `json:"seven_day,omitempty"`
	SevenDayOAuthApps *UsageRateLimitWindow `json:"seven_day_oauth_apps,omitempty"`
	SevenDayOpus      *UsageRateLimitWindow `json:"seven_day_opus,omitempty"`
	SevenDaySonnet    *UsageRateLimitWindow `json:"seven_day_sonnet,omitempty"`
	// ModelScoped holds per-model weekly windows from the server limits[]
	// array, filtered by the overage-included-models allowlist. Additive, and
	// nil is not the same as empty: nil means nothing is known about them (an
	// answer served from cached data, or rows the allowlist hides), while a
	// present-but-empty slice means the endpoint itself answered and listed no
	// per-model weekly window for this account, before the allowlist applied
	// (sdk.d.ts v0.3.270 L4010).
	ModelScoped []UsageModelScopedWindow `json:"model_scoped,omitempty"`
	ExtraUsage  *UsageExtraUsage         `json:"extra_usage,omitempty"`
}

// UsageModelScopedWindow is a per-model weekly rate-limit window.
type UsageModelScopedWindow struct {
	// DisplayName is the server-supplied label for the model bucket (e.g.
	// "Fable").
	DisplayName string `json:"display_name"`
	// Utilization is the percentage of the window used, or nil.
	Utilization *float64 `json:"utilization"`
	// UtilizationPrecise is the same percentage to one decimal, for
	// display. Nil when not known. Use Utilization to tell whether the limit
	// is reached: a blocked account can read just under 100 here (sdk.d.ts
	// v0.3.337 L4801).
	UtilizationPrecise *float64 `json:"utilization_precise,omitempty"`
	// ResetsAt is the ISO 8601 timestamp when the window resets, or nil.
	ResetsAt *string `json:"resets_at"`
}

// UsageRateLimitWindow is a single rate-limit window's utilization.
type UsageRateLimitWindow struct {
	// Utilization is the percentage of the window used, 0-100, or nil.
	Utilization *float64 `json:"utilization"`
	// UtilizationPrecise is the same percentage to one decimal, for
	// display. Nil when not known. Use Utilization to tell whether the limit
	// is reached: a blocked account can read just under 100 here (sdk.d.ts
	// v0.3.337 L4801).
	UtilizationPrecise *float64 `json:"utilization_precise,omitempty"`
	// ResetsAt is the ISO 8601 timestamp when the window resets, or nil.
	ResetsAt *string `json:"resets_at"`
}

// UsageExtraUsage describes overage/extra-usage credit state.
type UsageExtraUsage struct {
	IsEnabled    bool     `json:"is_enabled"`
	MonthlyLimit *float64 `json:"monthly_limit"`
	UsedCredits  *float64 `json:"used_credits"`
	Utilization  *float64 `json:"utilization"`
	Currency     *string  `json:"currency,omitempty"`
}

// UsageBehaviors holds the day/week behavioral attribution scanned from local
// transcripts.
type UsageBehaviors struct {
	Day  UsageBehaviorsWindow `json:"day"`  // Last 24 hours.
	Week UsageBehaviorsWindow `json:"week"` // Last 7 days.
}

// UsageBehaviorsWindow is the attribution for a single time window.
type UsageBehaviorsWindow struct {
	RequestCount int                  `json:"request_count"`
	SessionCount int                  `json:"session_count"`
	Behaviors    []UsageBehaviorEntry `json:"behaviors"`
	// Recommendations holds one suggested change per notable behavior or
	// source, largest share first, worded for display (sdk.d.ts v0.3.310
	// L4512).
	Recommendations []UsageRecommendation `json:"recommendations,omitempty"`
	// Fix describes what a single "fix" action does, or nil when nothing
	// can be fixed in the session that answered.
	Fix        *UsageFix               `json:"fix,omitempty"`
	Agents     []UsageAttributionEntry `json:"agents"`
	Skills     []UsageAttributionEntry `json:"skills"`
	Plugins    []UsageAttributionEntry `json:"plugins"`
	McpServers []UsageAttributionEntry `json:"mcp_servers"`
}

// UsageBehaviorEntry is one behavioral characteristic. Categories overlap —
// percentages do not sum to 100.
type UsageBehaviorEntry struct {
	// Key is one of cache_miss, long_context, subagent_heavy, high_parallel,
	// cron, max_effort, workflow, always_on_context, large_tool_results.
	// Open string for forward-compat with new categories on the wire.
	Key string `json:"key"`
	// Pct is the share of weighted local usage for this behavior, 0-100.
	Pct float64 `json:"pct"`
	// Count is requests in the window exhibiting the behavior.
	Count int `json:"count"`
}

// UsageRecommendation is one suggested change from the usage scan.
type UsageRecommendation struct {
	// Key is a UsageBehaviorEntry key, or "agent", "skill", "plugin" or
	// "mcp_server" for a named source.
	Key string `json:"key"`
	// Pct is the share of weighted local usage this touches, 0-100.
	Pct float64 `json:"pct"`
	// Title says what to do, verb first.
	Title string `json:"title"`
	// Detail is a few words: what the scan saw, or the command to run.
	Detail string `json:"detail,omitempty"`
}

// UsageFix describes the one-step fix for a set of recommendations.
type UsageFix struct {
	// Keys are the recommendations the fix covers.
	Keys []string `json:"keys"`
	// Messages are user messages to send on the person's behalf, one each
	// and in order, at UserMessagePriorityLater so a running turn cannot
	// reorder them. Any /effort commands come first, then one prompt for
	// the rest, which goes with UserMessage.ClientComposed set.
	Messages []string `json:"messages"`
}

// UsageAttributionEntry attributes a share of local usage to a named
// agent/skill/plugin/MCP server.
type UsageAttributionEntry struct {
	Name string  `json:"name"`
	Pct  float64 `json:"pct"` // Share of weighted local usage, 0-100.
}

// ContextUsageCategory is one row of the get_context_usage report.
type ContextUsageCategory struct {
	// ID says which row this is. Match a particular row on it rather than
	// on Name, which is English and may be reworded. Empty from a CLI that
	// predates it, and a later CLI may add values: treat one you don't
	// know like an empty ID (sdk.d.ts v0.3.310 L4055).
	ID ContextUsageCategoryID `json:"id,omitempty"`

	// Name is the row's English label. Do not classify on it — the CLI is
	// free to reword these, and Kind is what carries the meaning.
	Name       string `json:"name"`
	Tokens     int    `json:"tokens"`
	Color      string `json:"color"`
	IsDeferred bool   `json:"isDeferred,omitempty"`

	// Kind is what the row is, the same classification the /context result's
	// context_usage rows carry (see AssistantContextUsageCategory.Kind).
	// Required on the wire as of sdk.d.ts v0.3.270 L3675; empty only from a
	// CLI that predates it, where IsDeferred is the sole usable signal.
	Kind ContextUsageCategoryKind `json:"kind,omitempty"`
}

// ContextUsageCategoryID identifies a context-usage category row, on both
// get_context_usage and the /context result's context_usage. Open set: a
// newer CLI may send values not listed here.
type ContextUsageCategoryID string

const (
	ContextUsageCategorySystemPrompt        ContextUsageCategoryID = "system_prompt"
	ContextUsageCategorySystemTools         ContextUsageCategoryID = "system_tools"
	ContextUsageCategoryMcpTools            ContextUsageCategoryID = "mcp_tools"
	ContextUsageCategoryMcpInstructions     ContextUsageCategoryID = "mcp_instructions"
	ContextUsageCategoryMcpToolsDeferred    ContextUsageCategoryID = "mcp_tools_deferred"
	ContextUsageCategorySystemToolsDeferred ContextUsageCategoryID = "system_tools_deferred"
	ContextUsageCategoryCustomAgents        ContextUsageCategoryID = "custom_agents"
	ContextUsageCategoryMemoryFiles         ContextUsageCategoryID = "memory_files"
	ContextUsageCategorySkills              ContextUsageCategoryID = "skills"
	ContextUsageCategoryMessages            ContextUsageCategoryID = "messages"
	ContextUsageCategoryAutocompactBuffer   ContextUsageCategoryID = "autocompact_buffer"
	ContextUsageCategoryCompactBuffer       ContextUsageCategoryID = "compact_buffer"
	ContextUsageCategoryFreeSpace           ContextUsageCategoryID = "free_space"
)

type ContextUsageGridCell struct {
	Color          string  `json:"color"`
	IsFilled       bool    `json:"isFilled"`
	CategoryName   string  `json:"categoryName"`
	Tokens         int     `json:"tokens"`
	Percentage     float64 `json:"percentage"`
	SquareFullness float64 `json:"squareFullness"`
}

type ContextUsageMemoryFile struct {
	Path   string `json:"path"`
	Type   string `json:"type"`
	Tokens int    `json:"tokens"`
}

type ContextUsageMcpTool struct {
	Name       string `json:"name"`
	ServerName string `json:"serverName"`
	Tokens     int    `json:"tokens"`
	IsLoaded   bool   `json:"isLoaded,omitempty"`
}

// ContextUsageMcpInstructions is one MCP server's estimated share of the
// mcp_instructions category row.
type ContextUsageMcpInstructions struct {
	// ServerName is the server's name as McpServerStatus reports it and
	// mcp_toggle takes it: not normalized, unlike ContextUsageMcpTool's.
	ServerName string `json:"serverName"`
	Tokens     int    `json:"tokens"`
}

type ContextUsageBuiltinTool struct {
	Name     string `json:"name"`
	Tokens   int    `json:"tokens"`
	IsLoaded bool   `json:"isLoaded"`
}

type ContextUsageSystemTool struct {
	Name   string `json:"name"`
	Tokens int    `json:"tokens"`
}

type ContextUsageSection struct {
	Name   string `json:"name"`
	Tokens int    `json:"tokens"`
}

type ContextUsageAgent struct {
	AgentType string `json:"agentType"`
	Source    string `json:"source"`
	// PluginID is the providing plugin's id (its name and marketplace),
	// when there is one.
	PluginID string `json:"pluginId,omitempty"`
	// Path is the absolute path of the agent's file on the machine the CLI
	// runs on, which over SSH or WSL is not the host's. Empty for an agent
	// with no file.
	Path   string `json:"path,omitempty"`
	Tokens int    `json:"tokens"`
}

type ContextUsageSlashCommands struct {
	TotalCommands    int `json:"totalCommands"`
	IncludedCommands int `json:"includedCommands"`
	Tokens           int `json:"tokens"`
}

type ContextUsageSkills struct {
	TotalSkills      int                       `json:"totalSkills"`
	IncludedSkills   int                       `json:"includedSkills"`
	Tokens           int                       `json:"tokens"`
	SkillFrontmatter []ContextUsageSkillSource `json:"skillFrontmatter"`
}

type ContextUsageSkillSource struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	// PluginName is the providing plugin's name, when there is one. It is
	// not unique across marketplaces; PluginID is.
	PluginName string `json:"pluginName,omitempty"`
	PluginID   string `json:"pluginId,omitempty"`
	// Path is the absolute path of the skill's file on the machine the CLI
	// runs on. Empty for a skill with no file.
	Path   string `json:"path,omitempty"`
	Tokens int    `json:"tokens"`
}

type ContextUsageMessageBreakdown struct {
	ToolCallTokens          int                        `json:"toolCallTokens"`
	ToolResultTokens        int                        `json:"toolResultTokens"`
	AttachmentTokens        int                        `json:"attachmentTokens"`
	AssistantMessageTokens  int                        `json:"assistantMessageTokens"`
	UserMessageTokens       int                        `json:"userMessageTokens"`
	RedirectedContextTokens int                        `json:"redirectedContextTokens"`
	UnattributedTokens      int                        `json:"unattributedTokens"`
	ToolCallsByType         []ContextUsageToolCallType `json:"toolCallsByType"`
	AttachmentsByType       []ContextUsageAttachment   `json:"attachmentsByType"`
}

type ContextUsageToolCallType struct {
	Name         string `json:"name"`
	CallTokens   int    `json:"callTokens"`
	ResultTokens int    `json:"resultTokens"`
}

type ContextUsageAttachment struct {
	Name   string `json:"name"`
	Tokens int    `json:"tokens"`
}

type ContextUsageAPIUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

// SDKSettingsParseError describes a settings file the CLI skipped because it
// failed to parse or validate. A file listed here contributed nothing to the
// session — its rules are neither in effect nor reported anywhere else
// (sdk.d.ts v0.3.270 L5450).
type SDKSettingsParseError struct {
	// File is the path to the settings file that failed. Absent when the CLI
	// could not attribute the error to a specific file.
	File string `json:"file,omitempty"`
	// Path is the dot-notation path to the offending field, or the empty
	// string for a whole-file error.
	Path    string `json:"path"`
	Message string `json:"message"`
}

// SDKControlListPermissionRulesResponse is the success payload of
// list_permission_rules.
type SDKControlListPermissionRulesResponse struct {
	State SDKControlPermissionRulesState `json:"state"`
}

// SDKControlPermissionRulesState is the session's live permission rules and
// workspace directories — the same data /permissions lists in the terminal
// (sdk.d.ts v0.3.270 L4324).
type SDKControlPermissionRulesState struct {
	Rules                []PermissionRuleEntry          `json:"rules"`
	WorkspaceDirectories []PermissionWorkspaceDirectory `json:"workspaceDirectories"`
	// OriginalCwd is the session's original working directory.
	OriginalCwd string `json:"originalCwd"`
	// ManagedOnly is true when enterprise managed settings pin
	// allowManagedPermissionRulesOnly: the session applies policy rules only,
	// and rules from other settings files are still listed but carry
	// NotInEffect.
	ManagedOnly bool `json:"managedOnly"`
	// Errors lists settings files skipped by the merge. When non-empty, those
	// files' rules are not in the session and not in Rules above.
	Errors []SDKSettingsParseError `json:"errors,omitempty"`
	// Withheld is true when the answer was cut because the connection
	// stores its answers (a cloud or self-hosted session). Rules then holds
	// only rows from settings sources and mcpServerPolicy,
	// WorkspaceDirectories only folders from settings sources, and each
	// Errors entry only a fixed message with an empty path. Where session
	// folders are withheld, WorkspaceDirectories is empty, OriginalCwd is
	// "", and a rule other than a bare tool name loses its Description and
	// reads Tool(withheld), or (withheld) when its tool name cannot be sent;
	// an ask or deny rule of that last kind reads *(withheld), so a client
	// matching rules by tool name treats it as covering every tool
	// (sdk.d.ts v0.3.325 L5279).
	Withheld bool `json:"withheld,omitempty"`
}

// PermissionRuleEntry is one permission rule with its provenance and where it
// lives (sdk.d.ts v0.3.270 L5148).
type PermissionRuleEntry struct {
	Behavior PermissionRuleBehavior `json:"behavior"`
	Source   PermissionRuleSource   `json:"source"`
	// Rule is the stored rule string VERBATIM, exactly as the session holds
	// it. Two stored spellings that parse identically each get their own
	// entry rather than being deduplicated. It can carry invisible or control
	// characters by design, so escape it before display. Where the state's
	// Withheld is true, the text may be cut.
	Rule string `json:"rule"`
	// Description is the CLI's plain-language reading of the rule. Nil where
	// the terminal shows no subtitle either.
	Description *PermissionRuleDescription `json:"description,omitempty"`
	Editability PermissionRuleEditability  `json:"editability"`
	// NotInEffect is true when enterprise managed settings pin
	// allowManagedPermissionRulesOnly and this rule, read from a non-policy
	// settings file, is ignored by the session. Such rows are always
	// PermissionRuleEditabilityReadonly.
	NotInEffect bool `json:"notInEffect,omitempty"`
}

// PermissionRuleDescription is the CLI's plain-language reading of a rule
// (e.g. "Any Bash command starting with npm run"), split so a host can render
// the rule-derived fragment the way the terminal does — emphasized.
//
// Prefix and Suffix are fixed words. Emphasis is rule content, so it needs the
// same display hygiene as PermissionRuleEntry.Rule: escape invisible
// characters before rendering (sdk.d.ts v0.3.270 L5143).
type PermissionRuleDescription struct {
	Prefix   string `json:"prefix"`
	Emphasis string `json:"emphasis,omitempty"`
	Suffix   string `json:"suffix,omitempty"`
}

// PermissionWorkspaceDirectory is one additional working directory in the
// permission scope (sdk.d.ts v0.3.270 L5190).
type PermissionWorkspaceDirectory struct {
	Path string `json:"path"`
	// Source is where the directory grant came from: a settings source (e.g.
	// "localSettings"), "cliArg" (--add-dir), or "session" (/add-dir, IDE
	// workspace folders).
	Source string `json:"source"`
}

// PermissionRuleBehavior is what a permission rule does when it matches.
type PermissionRuleBehavior string

const (
	PermissionRuleBehaviorAllow PermissionRuleBehavior = "allow"
	PermissionRuleBehaviorDeny  PermissionRuleBehavior = "deny"
	PermissionRuleBehaviorAsk   PermissionRuleBehavior = "ask"
)

// PermissionRuleSource is where a permission rule came from. It mirrors the
// CLI's PermissionRuleSource union; upstream keeps a parity test against it,
// so treat this as closed rather than open.
type PermissionRuleSource string

const (
	PermissionRuleSourceUserSettings    PermissionRuleSource = "userSettings"
	PermissionRuleSourceProjectSettings PermissionRuleSource = "projectSettings"
	PermissionRuleSourceLocalSettings   PermissionRuleSource = "localSettings"
	PermissionRuleSourceFlagSettings    PermissionRuleSource = "flagSettings"
	PermissionRuleSourcePolicySettings  PermissionRuleSource = "policySettings"
	PermissionRuleSourceCLIArg          PermissionRuleSource = "cliArg"
	PermissionRuleSourceCommand         PermissionRuleSource = "command"
	PermissionRuleSourceSession         PermissionRuleSource = "session"
	// PermissionRuleSourceMcpMount marks rules added by a Remote Control
	// server mount. list_permission_rules reports them as readonly
	// (sdk.d.ts v0.3.316 L5844, L5856).
	PermissionRuleSourceMcpMount        PermissionRuleSource = "mcpMount"
	PermissionRuleSourceToolsNarrowing  PermissionRuleSource = "toolsNarrowing"
	PermissionRuleSourceMcpServerPolicy PermissionRuleSource = "mcpServerPolicy"
	PermissionRuleSourceHostCredential  PermissionRuleSource = "hostCredential" //nolint:gosec // G101: wire enum value, not a credential
)

// PermissionRuleEditability is where a permission rule lives, and so what
// changing it would take. Informational only — list_permission_rules never
// changes rules.
type PermissionRuleEditability string

const (
	// PermissionRuleEditabilityPersistent covers user, project and local
	// settings: the rule is saved in a settings file.
	PermissionRuleEditabilityPersistent PermissionRuleEditability = "persistent"
	// PermissionRuleEditabilitySession covers cliArg and session sources: the
	// rule is in memory only, for the rest of this session.
	PermissionRuleEditabilitySession PermissionRuleEditability = "session"
	// PermissionRuleEditabilityReadonly covers policy, flag and command
	// sources and every other source — the set the terminal's /permissions
	// treats as read-only.
	PermissionRuleEditabilityReadonly PermissionRuleEditability = "readonly"
)

// SDKControlGetTaskOutputResponse answers get_task_output with the tail of a
// background shell or Monitor task's output (sdk.d.ts v0.3.290 L4222).
type SDKControlGetTaskOutputResponse struct {
	// Output is the end of the output decoded as UTF-8; empty when the
	// command has written nothing yet.
	Output string `json:"output"`
	// TotalBytes is the size of the whole output in bytes.
	TotalBytes int64 `json:"total_bytes"`
	// Truncated reports that Output holds only the last 8 KiB of a longer
	// output.
	Truncated bool `json:"truncated"`
	// TaskID is the task this reply answers. Clients sharing a session can
	// reuse a request_id, so a TaskID that differs from the one you asked
	// about means the reply is another client's; drop it. Empty from an
	// older CLI, always so for a local shell task before 2.1.353 (sdk.d.ts
	// v0.3.353 L5019).
	TaskID string `json:"task_id,omitempty"`
}

// SDKControlGetHooksListingResponse is the read-only snapshot of the CLI's
// /hooks menu — settings-file, session and plugin hooks grouped by event and
// matcher, with display-ready strings and the policy/safe-mode state the menu
// banners on. A snapshot at request time; re-request when a surface reopens
// (sdk.d.ts v0.3.270 L3672).
type SDKControlGetHooksListingResponse struct {
	// Events are the hook events that have at least one listed hook, in the
	// /hooks menu's lifecycle order.
	Events []HooksListingEvent `json:"events"`
	// Hooks is one row per listed hook: events in lifecycle order, matchers in
	// the menu's priority order.
	Hooks []HooksListingHook `json:"hooks"`
	// EventCatalog is every hook event in lifecycle order — for an add-hook
	// form — whether or not it currently has hooks.
	EventCatalog []HooksListingEventCatalogEntry `json:"eventCatalog"`
	Policy       HooksListingPolicy              `json:"policy"`
	// SafeMode is present only when the session runs under --safe-mode.
	SafeMode *HooksListingSafeMode `json:"safeMode,omitempty"`
	// BareMode is present only under --bare / CLAUDE_CODE_SIMPLE with the hooks
	// surface gated off: settings-file, flag, policy and a person's plugin
	// hooks never fire there; session hooks and the hooks of plugins managed
	// settings enable still run (sdk.d.ts v0.3.330 L4539).
	BareMode *HooksListingBareMode `json:"bareMode,omitempty"`
	// Errors lists settings files skipped by the merge — their hooks are
	// neither listed above nor running.
	Errors []SDKSettingsParseError `json:"errors,omitempty"`
}

// HooksListingEvent summarizes one hook event that has listed hooks.
type HooksListingEvent struct {
	Name string `json:"name"`
	// Summary is the one-line description the /hooks event list shows.
	Summary string `json:"summary"`
	// SupportsMatcher is whether hooks on this event can carry a matcher.
	SupportsMatcher bool `json:"supportsMatcher"`
	// HookCount is the number of listed hooks on this event.
	HookCount int `json:"hookCount"`
}

// HooksListingHook is one row of the /hooks listing. Every display string has
// control characters revealed; escape again for the host's own surface.
type HooksListingHook struct {
	Event string `json:"event"`
	// Matcher is the matcher with control characters revealed; empty when the
	// entry has none.
	Matcher string `json:"matcher"`
	// Source is the raw source name (userSettings, sessionHook, pluginHook, …).
	Source string `json:"source"`
	// SourceLabel is the user-facing source description.
	SourceLabel string `json:"sourceLabel"`
	PluginName  string `json:"pluginName,omitempty"`
	// Type is the hook type (command, prompt, agent, http, mcp_tool, …).
	Type string `json:"type"`
	// DisplayText is the list-row label: StatusMessage when set, else the
	// identity text; one line, control characters revealed.
	DisplayText string `json:"displayText"`
	// CommandText is the identity text — the literal command/prompt/URL that
	// runs, control characters revealed.
	CommandText string `json:"commandText"`
	// ContentLabel labels CommandText (Command, Prompt, URL, …).
	ContentLabel string `json:"contentLabel"`
	// Condition is the if-condition, revealed, when set.
	Condition        string `json:"condition,omitempty"`
	Timeout          int    `json:"timeout,omitempty"`
	StatusMessage    string `json:"statusMessage,omitempty"`
	RunsOnce         bool   `json:"runsOnce,omitempty"`
	RunsInBackground bool   `json:"runsInBackground,omitempty"`
	// Disabled is true when the session's mode or policy keeps this hook from
	// running (Policy and SafeMode/BareMode say why); absent on rows that run.
	Disabled bool `json:"disabled,omitempty"`
	// Editable carries the entry as stored — for a host's edit form and as the
	// target it names to `claude edit-hook`. Present only on rows from a
	// settings file this session reads and may write.
	Editable *HooksListingEditable `json:"editable,omitempty"`
}

// HooksListingEditable is a hook entry as stored, with no display escaping —
// the raw matcher and hook object a host edit form round-trips.
type HooksListingEditable struct {
	// Matcher is the raw matcher, empty when the entry has none.
	Matcher string `json:"matcher"`
	// Config is the raw stored hook object.
	Config map[string]any `json:"config"`
	// HeadersRedacted is true when HTTP header values were blanked; a replace
	// that sends no headers keeps the stored ones.
	HeadersRedacted bool `json:"headersRedacted,omitempty"`
}

// HooksListingEventCatalogEntry is one hook event in an add-hook form.
type HooksListingEventCatalogEntry struct {
	Name            string `json:"name"`
	Summary         string `json:"summary"`
	SupportsMatcher bool   `json:"supportsMatcher"`
}

// HooksListingPolicy is the managed-settings state the /hooks menu banners on.
type HooksListingPolicy struct {
	// DisabledByPolicy is managed disableAllHooks — nothing runs at all.
	DisabledByPolicy bool `json:"disabledByPolicy"`
	// ManagedOnly is managed allowManagedHooksOnly — non-managed hooks are
	// blocked and managed hooks are intentionally not listed.
	ManagedOnly bool `json:"managedOnly"`
	// PluginOnly is managed strictPluginOnlyCustomization locking the surface.
	PluginOnly bool `json:"pluginOnly"`
	// AllDisabled is the effective disableAllHooks, whatever source set it.
	AllDisabled bool `json:"allDisabled"`
	// PolicyHookCount is hooks configured in managed settings — they run even
	// under a non-managed disableAllHooks.
	PolicyHookCount int `json:"policyHookCount"`
	// PolicyUnreadable is set when a managed settings source exists but could
	// not be read: what the organization configured is unknown, so edit_hook
	// refuses every edit (fail-closed) and a host locks its editing controls.
	// The wire only ever carries true, so absence means readable (sdk.d.ts
	// v0.3.278 L3957).
	PolicyUnreadable bool `json:"policyUnreadable,omitempty"`
}

// HooksListingSafeMode describes the session's --safe-mode state.
type HooksListingSafeMode struct {
	ManagedHooksStillApply bool `json:"managedHooksStillApply"`
	// ExitHint is how to leave safe mode, per its activation source.
	ExitHint string `json:"exitHint"`
}

// HooksListingBareMode describes the session's --bare / CLAUDE_CODE_SIMPLE
// state.
type HooksListingBareMode struct {
	// ExitHint is how to leave bare mode, per its activation source.
	ExitHint string `json:"exitHint"`
}
