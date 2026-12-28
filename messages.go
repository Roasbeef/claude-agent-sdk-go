package claudeagent

import (
	"encoding/json"
	"time"
)

// Message is the base interface for all messages exchanged with Claude Code CLI.
//
// Messages can be user prompts, assistant responses, control protocol requests,
// streaming events, or result notifications. The MessageType method returns a
// string identifier used for routing and serialization.
type Message interface {
	MessageType() string
}

// UserMessage represents a user prompt sent to Claude.
//
// This message type initiates or continues a conversation. The ParentToolUseID
// field links this message to a specific tool call when providing tool results.
type UserMessage struct {
	Type            string               `json:"type"`                      // Always "user"
	UUID            string               `json:"uuid,omitempty"`            // Unique message ID
	SessionID       string               `json:"session_id"`                // Session identifier
	Message         APIUserMessage       `json:"message"`                   // Message content
	ParentToolUseID *string              `json:"parent_tool_use_id"`        // For tool results (null if not tool result)
	IsSynthetic     bool                 `json:"isSynthetic,omitempty"`     // True for system-generated messages
	ToolUseResult   interface{}          `json:"tool_use_result,omitempty"` // Tool result JSON if applicable
	Priority        *UserMessagePriority `json:"priority,omitempty"`        // Scheduling priority
	// AgentID is the id of the subagent that produced this message: the
	// task_id of its task events, unchanged when the subagent is resumed.
	// Empty on main-thread messages (sdk.d.ts v0.3.296 L6393).
	AgentID         string `json:"agent_id,omitempty"`
	SubagentType    string `json:"subagent_type,omitempty"`    // Subagent type that produced this message
	TaskDescription string `json:"task_description,omitempty"` // Description of the subagent task that produced this message
	// SenderTaskID is the task id of the in-process background subagent that
	// sent this message, stamped by the harness from the sending loop (never
	// from tool input). Absent for cross-session peers. Note: camelCase wire
	// key, matching the TS SDK.
	SenderTaskID string `json:"senderTaskId,omitempty"`
	// PastedContent is content the user pasted into the prompt rather than
	// typed: each entry a string or an array of content blocks. The CLI
	// appends the text of each entry after the typed text, in order, and may
	// wrap it in <pasted_content> tags. Blocks other than text are ignored;
	// send images and documents in Message.Content instead. A list of over
	// 1,000 entries and blocks in all is ignored (sdk.d.ts v0.3.296 L6383).
	PastedContent []PastedContentEntry `json:"pasted_content,omitempty"`
	// InlinePastes is text the user pasted that still sits in
	// Message.Content where they put it, one entry per paste. The host leaves
	// the prompt as is; the CLI may wrap each entry in <pasted_content> tags
	// where it still stands in the last text block, or where a text block
	// holds nothing else, looking at the first 100 non-blank entries only. A
	// paste the host took out of the message belongs in PastedContent
	// instead (sdk.d.ts v0.3.330 L7068).
	InlinePastes []string `json:"inline_pastes,omitempty"`
	// ClientComposed marks a turn the client assembled from content the user
	// did not type: the CLI delivers its text as written, with no @path
	// expansion and no slash-command dispatch. Current CLIs also skip the
	// whole turn-start attachment pass (nested CLAUDE.md, skill and tool
	// listings, reminders), so that context arrives after the first tool call
	// instead. Options.VerbatimPrompts sets it on every message (sdk.d.ts
	// v0.3.290 L6284).
	ClientComposed bool `json:"client_composed,omitempty"`
}

// PastedContentEntry is one entry of UserMessage.PastedContent, the union
// MessageParam['content'] the TS SDK carries per entry: either a plain string
// or an array of content blocks. Exactly one of Text / Blocks is meaningful;
// Blocks takes precedence when both are set.
type PastedContentEntry struct {
	// Text is the entry as a plain pasted string.
	Text string
	// Blocks is the entry as an array of content blocks. Only text blocks are
	// honored by the CLI.
	Blocks []UserContentBlock
}

// MarshalJSON emits the entry as the TS union: a bare string, or an array of
// content blocks when Blocks is set.
func (e PastedContentEntry) MarshalJSON() ([]byte, error) {
	if e.Blocks != nil {
		return json.Marshal(e.Blocks)
	}
	return json.Marshal(e.Text)
}

// UnmarshalJSON accepts either wire form of the union.
func (e *PastedContentEntry) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		e.Text = s
		e.Blocks = nil
		return nil
	}
	var blocks []UserContentBlock
	if err := json.Unmarshal(data, &blocks); err != nil {
		return err
	}
	e.Text = ""
	e.Blocks = blocks
	return nil
}

// APIUserMessage represents the message content in Anthropic API format.
type APIUserMessage struct {
	Role    string             `json:"role"`    // Always "user"
	Content []UserContentBlock `json:"content"` // Array of content blocks
}

// UserContentBlock represents a content block in a user message.
type UserContentBlock struct {
	Type string `json:"type"`           // "text" or other types
	Text string `json:"text,omitempty"` // Text content
}

// UserMessageReplay represents a replayed user message during session resume.
type UserMessageReplay struct {
	Type            string               `json:"type"`       // Always "user"
	UUID            string               `json:"uuid"`       // Unique message ID
	SessionID       string               `json:"session_id"` // Session identifier
	Message         APIUserMessage       `json:"message"`    // Message content
	ParentToolUseID *string              `json:"parent_tool_use_id"`
	IsReplay        bool                 `json:"isReplay"` // True for replayed messages
	Priority        *UserMessagePriority `json:"priority,omitempty"`
}

// UserMessagePriority indicates when a user message should be handled.
type UserMessagePriority string

const (
	UserMessagePriorityNow   UserMessagePriority = "now"
	UserMessagePriorityNext  UserMessagePriority = "next"
	UserMessagePriorityLater UserMessagePriority = "later"
)

// MessageType implements Message.
func (m UserMessage) MessageType() string { return "user" }

// MessageType implements Message.
func (m UserMessageReplay) MessageType() string { return "user" }

// AssistantMessage represents a response from Claude.
//
// Assistant messages contain one or more content blocks that can be text,
// tool use requests, or thinking blocks. Each message includes usage
// information for billing and rate limiting.
type AssistantMessage struct {
	Type      string `json:"type"`                 // Always "assistant"
	UUID      string `json:"uuid,omitempty"`       // Unique message ID
	SessionID string `json:"session_id,omitempty"` // Session identifier
	Message   struct {
		Role    string         `json:"role"`    // Always "assistant"
		Content []ContentBlock `json:"content"` // Response content blocks
	} `json:"message"`
	ParentToolUseID *string `json:"parent_tool_use_id,omitempty"` // Parent tool use if in subagent
	Usage           *Usage  `json:"usage,omitempty"`              // Token usage for this message

	// RequestID is the upstream API request id that produced this message,
	// when available. Optional.
	RequestID string `json:"request_id,omitempty"`

	// UserMessageUUID is the client uuid of the user message that triggered
	// this turn, so a consumer can bind a reply to the send it answers
	// without waiting for the result. A wrapper-level sibling — never inside
	// message.content — so it is not replayed to the model.
	//
	// It marks the turn's FIRST reply frame only. In complete-message mode
	// that is this message; with IncludePartialMessages the stamp normally
	// rides the first non-ping stream event instead (see
	// PartialAssistantMessage.UserMessageUUID), though a turn that produces
	// no stream events still stamps its first assistant message. Every later
	// frame of the turn leaves it empty, as do subagent frames
	// (ParentToolUseID set), turns the caller sent no uuid for, and older
	// producers.
	//
	// A synthetic or scheduled (meta) turn normally leaves it empty, but as of
	// v0.3.270 it re-stamps: each user message folded into the turn mid-run
	// takes the echo over, and the first reply frame of each kind after that
	// fold carries the folded message's uuid. A meta turn's own uuid is stamped
	// only when the host vouches it is the client event's own (sdk.d.ts
	// v0.3.270 L3352).
	UserMessageUUID string `json:"user_message_uuid,omitempty"`
	// UserMessageUUIDs lists the client uuids of every user message whose
	// prompt this turn has consumed so far, in consumption order. When the
	// host merges a batch of sends made close together into one turn, that
	// turn's UserMessageUUID names only the LAST member; this list names them
	// all, so any sender in the batch can bind the reply by finding its own
	// uuid anywhere in it. It also picks up any user message folded into the
	// turn before this frame (the meta-turn case above). Always contains
	// UserMessageUUID and holds at most 64 entries. Present exactly when
	// UserMessageUUID is; absent from older producers, where you fall back to
	// the singular field (sdk.d.ts v0.3.270 L3356).
	UserMessageUUIDs []string `json:"user_message_uuids,omitempty"`

	// ResumeReason says why this frame's turn is the automatic re-run of a
	// turn a worker restart interrupted. It rides the same frames as
	// UserMessageUUID, which on such a re-run names the interrupted turn's own
	// last user prompt — so a consumer can tell the re-run's first reply from
	// the interrupted attempt's. Empty on every other turn and from older
	// producers. See the ResumeReason* constants (sdk.d.ts v0.3.270 L3362).
	ResumeReason string `json:"resume_reason,omitempty"`

	// Supersedes lists wire UUIDs of earlier messages that this message
	// replaces: after a refusal fallback, or, as of v0.3.325, after a
	// response whose tool call could not be parsed. It can name user
	// messages too, such as a refused attempt's tool results. Remove the
	// named messages when this one arrives; eviction is idempotent. After a
	// refusal fallback, ModelRefusalFallbackMessage.RetractedMessageUUIDs
	// remains the complete audit record for the turn (sdk.d.ts v0.3.325
	// L3882). Absent when emitted by an older CLI.
	Supersedes []string `json:"supersedes,omitempty"`

	// ResumedFromIncompleteThinking is true when this turn continued the
	// preceding truncated assistant turn inside its trailing signed thinking
	// block (max-output-tokens recovery). The thinking signatures are
	// cumulative over that preceding thinking-only turn, so history replayed
	// through the bridge must carry this flag back for the normalizer to keep
	// the run's prefix on the wire. A wrapper-level sibling — never inside
	// message.content — so it is not replayed to the model (sdk.d.ts
	// v0.3.215).
	ResumedFromIncompleteThinking bool `json:"resumed_from_incomplete_thinking,omitempty"`

	// Aborted is true when this assistant message was truncated by an
	// interrupt/abort before the stream completed: stop_reason was never
	// received and the content may end mid-word. Absent on normally completed
	// messages (sdk.d.ts v0.3.215).
	Aborted bool `json:"aborted,omitempty"`

	// AgentID is the id of the subagent that produced this message: the
	// task_id of its task events, unchanged when the subagent is resumed, so
	// it joins this message to TaskStartedMessage.TaskID. Empty for
	// top-level assistant turns (sdk.d.ts v0.3.296 L3669).
	AgentID string `json:"agent_id,omitempty"`

	// SubagentType is the subagent type that produced this message, when
	// the message originated from a subagent task. Empty for top-level
	// assistant turns.
	SubagentType string `json:"subagent_type,omitempty"`

	// TaskDescription is a short description of the subagent task that
	// produced this message. Set alongside SubagentType.
	TaskDescription string `json:"task_description,omitempty"`

	// Timestamp is the ISO-8601 time at which this content block finished on
	// the originating process. One API assistant turn may produce several
	// assistant messages sharing a message.id, each with its own timestamp.
	// It uses the originating host's clock, so it is for display only — do not
	// order messages by this field. Older emitters omit it; consumers should
	// fall back to receive time (sdk.d.ts v0.3.215).
	Timestamp string `json:"timestamp,omitempty"`

	// Error is the upstream API error code, if the assistant turn failed.
	// Empty for a successful turn. See AssistantMessageError for known
	// variants.
	Error AssistantMessageError `json:"error,omitempty"`

	// ContextUsage is the structured twin of the /context report, carried on
	// the synthetic assistant message that delivers the markdown table. Set
	// only on /context results from CLIs new enough to attach it; the markdown
	// in Message.Content stays the canonical fallback. A wrapper-level sibling
	// — never inside message.content — so it is not replayed to the model
	// (sdk.d.ts v0.3.233 L3058).
	ContextUsage *AssistantContextUsage `json:"context_usage,omitempty"`

	// UsageReport is the structured twin of the /usage report, carried on the
	// synthetic assistant message that delivers its text. Set only on /usage
	// results from CLIs new enough to attach it and from claude.ai-subscriber
	// sessions; the text in Message.Content stays the canonical fallback. A
	// wrapper-level sibling — never inside message.content — so it is not
	// replayed to the model.
	//
	// Experimental: the TS SDK marks the shape as subject to change
	// (sdk.d.ts v0.3.278 L3463).
	UsageReport *UsageReport `json:"usage_report,omitempty"`
}

// UsageReport is the structured twin of a /usage result, carried beside its
// text for clients that render a card from data rather than parsing prose.
//
// It carries the session totals, the plan's usage rows as the server sent
// them, and the extra-usage spend. Nothing else from the usage body: the
// get_usage control reply carries the rest.
//
// Experimental — the TS SDK says the shape may change (sdk.d.ts v0.3.278
// L5807).
type UsageReport struct {
	// Session is cost and usage accumulated by the current session.
	Session UsageReportSession `json:"session"`
	// RateLimits is the plan's usage rows and extra-usage spend from the
	// claude.ai usage endpoint. Nil when the CLI could not fetch them: no
	// plan on this lane, or a token without the profile scope.
	RateLimits *UsageReportRateLimits `json:"rate_limits"`
}

// UsageReportSession is the current session's accumulated cost and usage.
type UsageReportSession struct {
	TotalCostUSD       float64               `json:"total_cost_usd"`
	TotalAPIDurationMs int64                 `json:"total_api_duration_ms"`
	TotalDurationMs    int64                 `json:"total_duration_ms"`
	TotalLinesAdded    int                   `json:"total_lines_added"`
	TotalLinesRemoved  int                   `json:"total_lines_removed"`
	ModelUsage         map[string]ModelUsage `json:"model_usage"`
}

// UsageReportRateLimits is the plan's usage rows and extra-usage spend.
type UsageReportRateLimits struct {
	// Limits is the server's usage rows, as sent. Which meters apply, their
	// scope, labels, severity and order are all the server's, so a client
	// renders them verbatim and a new meter needs no client release.
	//
	// The empty and nil cases differ: empty means the server reported no
	// meters, nil means the body carried no rows at all (a server that
	// predates them, or a usage fetch that is currently failing). Only ever
	// the server's current reply — neither the row the CLI builds from
	// rate-limit response headers for its own screen nor its snapshot of an
	// earlier reply appears here.
	Limits []UsageReportLimit `json:"limits"`
	// ExtraUsage is overage spend for the billing period, when the plan has
	// it. Nil when it does not.
	ExtraUsage *UsageReportExtraUsage `json:"extra_usage,omitempty"`
}

// UsageReportLimit is one server-authored usage row.
//
// Kind, Group and Severity are the server's strings rather than Go enums on
// purpose: the server owns the meter taxonomy, and a new meter has to render
// without an SDK release. Classify a row on Kind, never on a label.
type UsageReportLimit struct {
	// Kind is the server's meter kind, e.g. "session", "weekly_all" or
	// "weekly_scoped".
	Kind string `json:"kind"`
	// Group is the server's row group, e.g. "session" or "weekly". Rows
	// render grouped under it, in the server's order.
	Group string `json:"group"`
	// Percent is the share of the window used, 0-100.
	Percent float64 `json:"percent"`
	// ResetsAt is when the window resets, ISO 8601. Nil when the server sent
	// no reset time.
	ResetsAt *string `json:"resets_at"`
	// Scope is what a scoped row is for, a model or a surface, with the
	// server's display label. Nil on unscoped rows.
	Scope *UsageReportLimitScope `json:"scope,omitempty"`
	// Severity is the server's reading of the row, e.g. "normal", "warning"
	// or "critical". Every row here is the server's, so a client never grades
	// a row itself.
	Severity string `json:"severity"`
	// IsActive marks the server's headline pick: the row a single-value
	// indicator shows.
	IsActive bool `json:"is_active"`
}

// UsageReportLimitScope names what a scoped usage row covers.
type UsageReportLimitScope struct {
	Model   *UsageReportScopeLabel `json:"model,omitempty"`
	Surface *UsageReportScopeLabel `json:"surface,omitempty"`
}

// UsageReportScopeLabel is a server-authored display label.
type UsageReportScopeLabel struct {
	DisplayName string `json:"display_name"`
}

// UsageReportExtraUsage is overage spend for the billing period.
//
// Amounts are in minor units of Currency (cents for USD), so rendering them
// as a major-unit figure without dividing is off by a hundred.
type UsageReportExtraUsage struct {
	// IsEnabled is false while extra usage cannot cover sends.
	IsEnabled bool `json:"is_enabled"`
	// MonthlyLimit is the cap in minor units. Nil when uncapped or unknown.
	MonthlyLimit *int64 `json:"monthly_limit"`
	// UsedCredits is spend so far in minor units. Nil when unknown.
	UsedCredits *int64 `json:"used_credits"`
	// Utilization is the fraction of the cap used. Nil when unknown.
	Utilization *float64 `json:"utilization"`
	// Currency is the ISO currency code the amounts are denominated in.
	Currency *string `json:"currency,omitempty"`
}

// AssistantContextUsage is the structured twin of the /context report: the data
// a client needs to render the context-usage card without parsing the markdown
// table.
//
// This is a deliberately smaller and more stable shape than
// SDKControlGetContextUsageResponse, which mirrors the camelCase /context
// *control response*. They are separate wire shapes — this one is snake_case and
// rides on the assistant message. It evolves additively (new optional fields); a
// breaking reshape would ship as a sibling field, so consumers can trust the
// fields they know (sdk.d.ts v0.3.233 L3152).
type AssistantContextUsage struct {
	// Model is the main-loop model the usage was computed for.
	Model string `json:"model"`

	// TotalTokens is the estimated tokens in use, unclamped — it may exceed
	// RawMaxTokens when over limit.
	TotalTokens int `json:"total_tokens"`

	// RawMaxTokens is the window usage is measured against: the resolved
	// autocompact window — the model's believed limit, or a smaller
	// compaction-policy window (a configured value, or e.g. the 200K boundary
	// on 1M-window models).
	RawMaxTokens int `json:"raw_max_tokens"`

	// Percentage is the rounded TotalTokens / RawMaxTokens, 0-100+.
	Percentage float64 `json:"percentage"`

	// OverLimit is set when TotalTokens exceeds RawMaxTokens.
	OverLimit *ContextUsageOverLimit `json:"over_limit,omitempty"`

	Categories  []AssistantContextUsageCategory `json:"categories"`
	McpTools    []ContextUsageReportMcpTool     `json:"mcp_tools"`
	MemoryFiles []ContextUsageReportMemoryFile  `json:"memory_files"`
	Agents      []ContextUsageReportAgent       `json:"agents"`

	// Skills is omitted when no skills contribute tokens.
	Skills []ContextUsageReportSkill `json:"skills,omitempty"`
}

// ContextUsageOverLimit describes by how much a context window was overrun.
type ContextUsageOverLimit struct {
	TokensOver int `json:"tokens_over"`

	// Kind says how the window was resolved, not whether the API will accept
	// the next request: ContextWindowHardLimit means the window is the model's
	// believed limit, so the API will refuse past it; ContextWindowCompaction
	// means a compaction-policy window, which may or may not coincide with the
	// model's hard limit.
	Kind ContextWindowKind `json:"kind"`
}

// ContextWindowKind identifies how a context window limit was resolved.
type ContextWindowKind string

const (
	// ContextWindowHardLimit is the model's believed limit — the API refuses
	// requests past it.
	ContextWindowHardLimit ContextWindowKind = "hard_limit"
	// ContextWindowCompaction is a compaction-policy window, which may or may
	// not coincide with the model's hard limit.
	ContextWindowCompaction ContextWindowKind = "compaction_window"
)

// AssistantContextUsageCategory is one row of the /context usage-by-category
// breakdown. Rows may carry zero tokens; renderers typically hide those.
type AssistantContextUsageCategory struct {
	// Name is the display name of the row as the CLI renders it, e.g.
	// "Messages" or "MCP tools (deferred)". Classify rows on Kind, not on this.
	Name   string `json:"name"`
	Tokens int    `json:"tokens"`

	Kind ContextUsageCategoryKind `json:"kind"`

	// ID says which row this is, the same identifiers get_context_usage rows
	// carry (see ContextUsageCategory.ID). Match a particular row on it
	// rather than on Name. Empty from a CLI that predates it; treat an
	// unknown value as empty (sdk.d.ts v0.3.353 L4570).
	ID ContextUsageCategoryID `json:"id,omitempty"`
}

// ContextUsageCategoryKind classifies a context-usage category row.
type ContextUsageCategoryKind string

const (
	// ContextUsageUsed marks content that occupies the window.
	ContextUsageUsed ContextUsageCategoryKind = "used"
	// ContextUsageFree marks the remaining window.
	ContextUsageFree ContextUsageCategoryKind = "free"
	// ContextUsageBuffer marks the compaction reserve (autocompact or manual).
	ContextUsageBuffer ContextUsageCategoryKind = "buffer"
	// ContextUsageDeferred marks out-of-window tool schemas — listed for
	// awareness, excluded from usage math.
	ContextUsageDeferred ContextUsageCategoryKind = "deferred"
)

// ContextUsageReportMcpTool is one MCP tool's contribution to the context.
type ContextUsageReportMcpTool struct {
	// Name is the wire name, e.g. "mcp__linear__create_issue".
	Name       string `json:"name"`
	ServerName string `json:"server_name"`
	Tokens     int    `json:"tokens"`
}

// ContextUsageReportMemoryFile is one memory file's contribution to the context.
type ContextUsageReportMemoryFile struct {
	Path string `json:"path"`
	// Type is the display label of the memory-file source, e.g. "Project" or
	// "User".
	Type   string `json:"type"`
	Tokens int    `json:"tokens"`
}

// ContextUsageReportAgent is one agent definition's contribution to the context.
type ContextUsageReportAgent struct {
	AgentType string `json:"agent_type"`
	// Source is the raw source identifier, e.g. "projectSettings",
	// "userSettings", "plugin". Built-in agents are excluded by the producer;
	// display labels are the renderer's concern.
	Source string `json:"source"`
	Tokens int    `json:"tokens"`
}

// ContextUsageReportSkill is one skill's contribution to the context.
type ContextUsageReportSkill struct {
	Name string `json:"name"`
	// Source is the raw source identifier, e.g. "userSettings", "plugin",
	// "syncedSkills".
	Source     string `json:"source"`
	PluginName string `json:"plugin_name,omitempty"`
	Tokens     int    `json:"tokens"`
}

// MessageType implements Message.
func (m AssistantMessage) MessageType() string { return "assistant" }

// ContentText returns the concatenated text from all text content blocks.
//
// This is a convenience method for extracting the main text response,
// ignoring tool use and thinking blocks.
func (m AssistantMessage) ContentText() string {
	var text string
	for _, block := range m.Message.Content {
		if block.Type == "text" {
			text += block.Text
		}
	}
	return text
}

// ContentBlock represents a single content element in an assistant message.
//
// Content blocks can be:
// - text: Plain text response
// - tool_use: Request to execute a tool
// - thinking: Claude's reasoning process (when extended thinking is enabled)
type ContentBlock struct {
	Type  string          `json:"type"`            // "text", "tool_use", or "thinking"
	Text  string          `json:"text,omitempty"`  // For text and thinking blocks
	ID    string          `json:"id,omitempty"`    // For tool_use blocks (unique ID)
	Name  string          `json:"name,omitempty"`  // For tool_use blocks (tool name)
	Input json.RawMessage `json:"input,omitempty"` // For tool_use blocks (arguments)
}

// BlockType returns the type of this content block.
func (c ContentBlock) BlockType() string { return c.Type }

// ResultMessage represents the final outcome of a conversation turn.
//
// This message signals completion (success or error) and includes cumulative
// usage statistics for the entire interaction.
type ResultMessage struct {
	Type   string `json:"type"`   // Always "result"
	Status string `json:"status"` // "success" or "error" (deprecated: use Subtype)

	// Subtype indicates the result type (TypeScript SDK compatible).
	// Values: "success", "error_max_turns", "error_during_execution",
	// "error_max_budget_usd", "error_max_structured_output_retries"
	Subtype string `json:"subtype,omitempty"`

	UUID      string `json:"uuid,omitempty"`       // Unique message ID
	SessionID string `json:"session_id,omitempty"` // Session identifier

	Result string   `json:"result,omitempty"` // Result text (for success)
	Errors []string `json:"errors,omitempty"` // Error messages (for errors)

	// StartupFailureReason says why Claude Code refused to start, so a host
	// can offer the fix instead of retrying into the same wall.
	//
	// It is set only on the zeroed error_during_execution result a
	// stream-json run writes before exiting on a KNOWN startup failure;
	// Errors carries the failure message. Failures that otherwise end with
	// stderr alone write that result at all only when the host sets
	// CLAUDE_CODE_STARTUP_FAILURE_RESULTS, except org_config_required_unavailable,
	// org_config_refused, config_file_invalid and org_signin_ended, which
	// every stream-json run writes. Absent on every other result, on startup
	// failures with no recognized cause, and from producers older than
	// v0.3.278 — so empty means "no machine-readable cause", never "started
	// fine" (sdk.d.ts v0.3.337 L6555).
	StartupFailureReason StartupFailureReason `json:"startup_failure_reason,omitempty"`

	// InvalidConfigFile is set when StartupFailureReason is
	// StartupFailureConfigFileInvalid: the config file that did not parse
	// and its backup, as fields. Read paths from here, never from the text
	// of Errors. Nil on every other result and from older producers
	// (sdk.d.ts v0.3.325 L6197).
	InvalidConfigFile *InvalidConfigFile `json:"invalid_config_file,omitempty"`

	// CredentialExpiresAt is when the claude.ai credential this process's
	// requests send ends for good, as an ISO 8601 instant read as the result
	// is written. For a stored claude.ai login it is the end of the refresh
	// chain as stored at sign-in, which renewing the access token does not
	// move: the server's date when it sent one, else a 30-day estimate, and
	// the real end can be up to 3 days earlier. The server is not asked, so
	// a login revoked early still shows its date, and a past date means the
	// login has probably ended, not that it has. Empty when no date is known,
	// for every other credential (an API key, a token from the environment,
	// another provider), on results this process did not number, and from
	// older producers (sdk.d.ts v0.3.319 L6081, L6206).
	CredentialExpiresAt string `json:"credential_expires_at,omitempty"`

	DurationMs    int64 `json:"duration_ms,omitempty"`     // Total duration in milliseconds
	DurationAPIMs int64 `json:"duration_api_ms,omitempty"` // API call duration in milliseconds
	TTFTMs        int64 `json:"ttft_ms,omitempty"`         // Time-to-first-token in milliseconds
	/*
		TS SDK v0.3.168 sdk.d.ts L3566-L3569 exposes these spawn-pool timing fields
		between ttft_ms and is_error.
	*/
	TTFTStreamMs    *int64 `json:"ttft_stream_ms,omitempty"`     // Streaming time-to-first-token in milliseconds
	TimeToRequestMs *int64 `json:"time_to_request_ms,omitempty"` // Time to request in milliseconds
	// UserMessageUUID is the client uuid of the user message that drove this
	// turn, echoed back so a consumer can link the result to the send it
	// answers. Carried on both the success and the error result — Go models
	// them as one struct, and v0.3.251 added the field to the error variant
	// upstream (sdk.d.ts L4799), where it rides alone because an error turn
	// has no RequestSentWallMs to report.
	//
	// A synthetic or scheduled (meta) turn echoes its own uuid only when the
	// host vouches it is the client event's own; a meta turn that folded
	// queued user messages in mid-run echoes the LAST of them instead. Empty
	// on turns that neither had a client uuid nor folded a message in, on
	// session-scoped failures with no single triggering send (a crashed
	// worker's zeroed result), and from older producers (sdk.d.ts v0.3.270
	// L5305).
	UserMessageUUID string `json:"user_message_uuid,omitempty"`
	// UserMessageUUIDs lists the client uuids of every user message this turn
	// consumed, in consumption order: a merged prompt batch (whose singular
	// UserMessageUUID is the LAST member's), then any queued user message
	// folded into the running turn between tool rounds once taken off the
	// queue. Because of that folding it can be longer than the list on a
	// reply frame. Always contains UserMessageUUID and holds at most 64
	// entries. Echoed when a headless turn ran; absent on delivery-failure
	// and zeroed results and from older producers, where you fall back to the
	// singular field. Carried on both result variants, like the singular field
	// (sdk.d.ts v0.3.263 L4991 error, L5014 success).
	UserMessageUUIDs []string `json:"user_message_uuids,omitempty"`
	// ResumeReason says why this turn was the automatic re-run of a turn a
	// worker restart interrupted. Present on a headless re-run's result,
	// success or error, with or without an echoed UserMessageUUID — a re-run
	// whose opener could not be vouched still carries the reason. Empty on
	// every other turn, on the Remote Control bridge's per-turn synthetic
	// results, and from older producers. See the ResumeReason* constants
	// (sdk.d.ts v0.3.270 L5315 error, L5343 success).
	ResumeReason         string `json:"resume_reason,omitempty"`
	RequestSentWallMs    *int64 `json:"request_sent_wall_ms,omitempty"`     // Wall-clock time the request was sent, ms since epoch (success only; sdk.d.ts v0.3.220 L4301)
	FirstContentFrameMs  *int64 `json:"first_content_frame_ms,omitempty"`   // Time to the first content frame, relative to TimeOriginMs (success only; sdk.d.ts v0.3.263 L5016)
	FirstStreamPostMs    *int64 `json:"first_stream_post_ms,omitempty"`     // Time to the first stream post, relative to TimeOriginMs (success only; sdk.d.ts v0.3.263 L5017)
	FirstStreamPostAckMs *int64 `json:"first_stream_post_ack_ms,omitempty"` // Time to that post being acked, relative to TimeOriginMs (success only; sdk.d.ts v0.3.263 L5018)
	// FirstStreamPostQueueWaitMs is how long the first stream post waited in
	// the queue before being sent, so the gap between FirstContentFrameMs and
	// FirstStreamPostMs can be split into queueing versus everything else
	// (success only; sdk.d.ts v0.3.278 L5434).
	FirstStreamPostQueueWaitMs *int64 `json:"first_stream_post_queue_wait_ms,omitempty"`
	// FirstStreamPostQueuedBehind says what the first stream post waited on.
	// See the FirstPostQueuedBehind* constants; "none" means it did not wait,
	// which is distinct from the field being absent (success only; sdk.d.ts
	// v0.3.278 L5435).
	FirstStreamPostQueuedBehind FirstPostQueuedBehind `json:"first_stream_post_queued_behind,omitempty"`
	FirstStreamPostWallMs       *int64                `json:"first_stream_post_wall_ms,omitempty"` // Wall-clock time of the first stream post, ms since epoch (success only; sdk.d.ts v0.3.263 L5019)
	// FirstTextPostMs is the time to the first post carrying assistant text,
	// relative to TimeOriginMs. It trails FirstStreamPostMs whenever the
	// first post out was something else, so the two together separate "the
	// stream opened" from "the user saw words" (success only; sdk.d.ts
	// v0.3.278 L5440).
	FirstTextPostMs *int64 `json:"first_text_post_ms,omitempty"`
	// FirstTextPostWallMs is the wall-clock time of that first text post, ms
	// since epoch (success only; sdk.d.ts v0.3.278 L5441).
	FirstTextPostWallMs *int64 `json:"first_text_post_wall_ms,omitempty"`
	// FirstTextPostQueueWaitMs is how long the first text post waited in the
	// queue before being sent; the FirstTextPostMs counterpart of
	// FirstStreamPostQueueWaitMs (success only; sdk.d.ts v0.3.290 L5772).
	FirstTextPostQueueWaitMs *int64 `json:"first_text_post_queue_wait_ms,omitempty"`
	// FirstTextPostQueuedBehind says what the first text post waited on,
	// with the same values and the same "none" versus absent distinction as
	// FirstStreamPostQueuedBehind (success only; sdk.d.ts v0.3.290 L5773).
	FirstTextPostQueuedBehind FirstPostQueuedBehind `json:"first_text_post_queued_behind,omitempty"`
	TimeToRequestFromSpawnMs  *int64                `json:"time_to_request_from_spawn_ms,omitempty"` // Time to request from spawn in milliseconds
	WarmSpareClaimed          *bool                 `json:"warm_spare_claimed,omitempty"`            // Whether a warm spare was claimed
	TimeOriginMs              *int64                `json:"time_origin_ms,omitempty"`                // Wall-clock origin for the above timings, in milliseconds (success only)
	IsError                   bool                  `json:"is_error,omitempty"`                      // Whether this is an error result
	NumTurns                  int                   `json:"num_turns,omitempty"`                     // Number of conversation turns

	// TotalCostUSD is the cumulative estimated cost in USD for this query()
	// call, covering the same calls as ModelUsage (billed permission
	// classifier calls and stopped or cut calls included, so MaxBudgetUSD
	// counts them too) and sharing its lifecycle:
	// cumulative across turns in streaming-input sessions, so read the latest
	// result rather than summing across results. Crash and startup-error
	// results may carry zeroed values; a resumed or forked session continues
	// from the total its transcript saved, when it has one, so the first
	// result already carries the earlier turns (MaxBudgetUSD counts only the
	// spend since this query() call started or last /clear); and a mid-session
	// /clear resets the running total. An estimate, not a billing statement
	// (sdk.d.ts v0.3.330 L6275).
	TotalCostUSD float64 `json:"total_cost_usd,omitempty"`

	// Usage covers the MAIN AGENT LOOP ONLY — it excludes Task subagent,
	// sidechain, and auxiliary model calls, and is per-turn in streaming-input
	// sessions. Prefer ModelUsage for token and cost accounting.
	Usage *NonNullableUsage `json:"usage,omitempty"`
	// ModelUsage holds per-model totals for every model call made through the
	// query pipeline: main loop, Task subagents, sidechains, and internal calls
	// such as compaction and Workflow agents. Cumulative across turns in
	// streaming-input sessions, so read the latest result rather than summing.
	// Auto mode's permission classifier calls are included where they are
	// billed (not on Pro, Max or Team plans, nor on a claude.ai sign-in whose
	// plan cannot be read), and so is a call stopped or cut mid-response,
	// with output tokens estimated from what had streamed (low when a long
	// tool call was being written, since the API holds a call's input until
	// it is whole).
	// Other helper calls outside the pipeline (token-count probes) are
	// excluded. This is the field to account on; treat it as an estimate, not
	// a billing statement (sdk.d.ts v0.3.330 L6283).
	ModelUsage map[string]ModelUsage `json:"modelUsage,omitempty"`

	PermissionDenials []PermissionDenial `json:"permission_denials,omitempty"` // Denied permissions

	// QueuedTurnCount is how many user-initiated sends were still waiting in
	// the command queue (or, in a hosted remote session, held back before
	// reaching it) when this result was produced. Greater than zero
	// means at least one more turn and result follow without further input,
	// barring cancellation — the signal that distinguishes "the run is done"
	// from "more is inbound" for a host draining a queue.
	//
	// Zero means nothing is pending, or the session is ending: end_session or
	// a shutdown latched mid-turn discards the backlog. It counts pending
	// sends, not remaining results, and queued sends may coalesce into fewer
	// turns, so it bounds what follows rather than predicting it.
	// System-generated queue entries are excluded.
	//
	// Nil on fatal startup results, on surfaces with no command queue, and on
	// CLIs that predate the field — none of which are the same as a queue
	// that happens to be empty (sdk.d.ts v0.3.332 L6412).
	QueuedTurnCount  *int            `json:"queued_turn_count,omitempty"`
	StructuredOutput interface{}     `json:"structured_output,omitempty"` // Structured output (if OutputFormat set)
	StopReason       *string         `json:"stop_reason"`                 // Stop reason, explicitly null when absent
	TerminalReason   *TerminalReason `json:"terminal_reason,omitempty"`   // Terminal completion reason
	// ResultIndex is this result's delivery sequence within the run: how many
	// results the run numbered before it, starting at zero, in the order the
	// process writes them. A result held back while background work finishes
	// is numbered when it is finally written, not when its text was produced,
	// and a result whose write fails still consumes its number — so a gap in
	// a stream-json sequence means a result was lost.
	//
	// Distinct from NumTurns, which counts model round-trips within one turn.
	// Numbered by the process hosting the run: a local client relaying a
	// cloud session passes the cloud numbering through and its own locally
	// built error results carry none. Nil from older producers, which is not
	// the same as index zero (sdk.d.ts v0.3.270 L5320 error, L5382 success).
	ResultIndex *int `json:"result_index,omitempty"`
	// LocalCommand names the local slash command this result answers, when
	// the turn was one. Success results only. Carried opaquely: sdk.d.ts
	// v0.3.270 L5344 declares it with no documentation and sdk.mjs never
	// reads it.
	LocalCommand  string         `json:"local_command,omitempty"`
	Origin        *MessageOrigin `json:"origin,omitempty"`          // Originating actor for this result
	FastModeState *FastModeState `json:"fast_mode_state,omitempty"` // Fast mode state at completion
	// FastModeDisabledReason explains why fast mode could not serve, when
	// fast_mode_state is not "on". Absent when nothing blocks it.
	FastModeDisabledReason *FastModeDisabledReason `json:"fast_mode_disabled_reason,omitempty"`
}

// FirstPostQueuedBehind says what the first stream post was waiting on, when
// it waited at all (sdk.d.ts v0.3.278 L5435).
//
// The set is open: treat an unrecognized value as some other queueing cause
// rather than as no wait. FirstPostQueuedBehindNone is a positive statement
// that there was no wait, which is not the same as the field being absent —
// absent means the producer did not report it.
type FirstPostQueuedBehind string

const (
	// FirstPostQueuedBehindDurablePost waited on a durable post.
	FirstPostQueuedBehindDurablePost FirstPostQueuedBehind = "durable_post"
	// FirstPostQueuedBehindEphemeralPost waited on an ephemeral post.
	FirstPostQueuedBehindEphemeralPost FirstPostQueuedBehind = "ephemeral_post"
	// FirstPostQueuedBehindRetryBackoff waited on a retry backoff.
	FirstPostQueuedBehindRetryBackoff FirstPostQueuedBehind = "retry_backoff"
	// FirstPostQueuedBehindHold waited on a hold.
	FirstPostQueuedBehindHold FirstPostQueuedBehind = "hold"
	// FirstPostQueuedBehindNone did not wait.
	FirstPostQueuedBehindNone FirstPostQueuedBehind = "none"
)

// StartupFailureReason is a machine-readable cause for Claude Code refusing to
// start, carried on the result a stream-json run writes before exiting. See
// ResultMessage.StartupFailureReason for when it is present.
//
// The set is open: a newer CLI may report a cause this SDK predates. Treat an
// unrecognized value as an unknown startup failure and fall back to Errors,
// which always carries the human-readable text.
type StartupFailureReason string

const (
	// StartupFailureOrgPinAPIKeyConflict means managed settings pin a
	// first-party or Cloud gateway sign-in, and an Anthropic API key or auth
	// token is configured instead.
	// #nosec G101 -- a startup-failure enum value, not a credential.
	StartupFailureOrgPinAPIKeyConflict StartupFailureReason = "org_pin_api_key_conflict"
	// StartupFailureProviderNotAllowed means managed settings list the API
	// providers this machine may use (allowedProviders) and the session is
	// set up for one that isn't listed.
	StartupFailureProviderNotAllowed StartupFailureReason = "provider_not_allowed"
	// StartupFailureOrgVerifyFailed means the sign-in's organization could
	// not be verified against the pin, through a network failure or a revoked
	// token.
	StartupFailureOrgVerifyFailed StartupFailureReason = "org_verify_failed"
	// StartupFailureOrgPinMismatch means the sign-in belongs to an
	// organization the pin does not allow.
	StartupFailureOrgPinMismatch StartupFailureReason = "org_pin_mismatch"
	// StartupFailureManagedSettingsInvalid means managed policy settings
	// could not be read, the pin names no organization, or managed model
	// settings (deniedModels, or an availableModels list matched exactly)
	// block the default model and leave no allowed model to step down to.
	StartupFailureManagedSettingsInvalid StartupFailureReason = "managed_settings_invalid"
	// StartupFailureRemoteSettingsRequiredUnavailable means managed settings
	// the organization requires could not be loaded.
	StartupFailureRemoteSettingsRequiredUnavailable StartupFailureReason = "remote_settings_required_unavailable"
	// StartupFailureGatewaySignInRequired means the Cloud gateway ended this
	// sign-in.
	StartupFailureGatewaySignInRequired StartupFailureReason = "gateway_signin_required"
	// StartupFailureGatewayAccessDenied means the Cloud gateway refused
	// managed settings for this account.
	StartupFailureGatewayAccessDenied StartupFailureReason = "gateway_access_denied"
	// StartupFailureProxyInvalid means a proxy setting is not a complete URL.
	StartupFailureProxyInvalid StartupFailureReason = "proxy_invalid"
	// StartupFailureTempDirUnusable means the per-user temp directory is
	// unsafe or could not be created.
	StartupFailureTempDirUnusable StartupFailureReason = "temp_dir_unusable"
	// StartupFailureCwdUnavailable means the working directory was deleted,
	// moved, or cannot be read, or (not on Windows) a folder name in its path
	// is not valid UTF-8 and a different file, folder or link stands at the
	// name Claude Code reads it as, for that folder or one above it. Start
	// from another directory, rename that folder, or remove the other entry
	// (sdk.d.ts v0.3.330 L6595).
	StartupFailureCwdUnavailable StartupFailureReason = "cwd_unavailable"
	// StartupFailureShellToolMissing means Windows has no shell tool: Git
	// Bash is missing, and PowerShell is missing or turned off by
	// CLAUDE_CODE_USE_POWERSHELL_TOOL.
	StartupFailureShellToolMissing StartupFailureReason = "shell_tool_missing"
	// StartupFailureSessionHeldByBackground means the conversation to resume
	// or continue is already running as a background session.
	StartupFailureSessionHeldByBackground StartupFailureReason = "session_held_by_background"
	// StartupFailureWorktreeResumeRefused means the resume was refused
	// because the session's worktree failed its safety checks, or the resume
	// was launched from inside it. Errors says whether a re-run continues
	// without the worktree.
	StartupFailureWorktreeResumeRefused StartupFailureReason = "worktree_resume_refused"
	// StartupFailureWorktreeUnverified means the session's worktree could not
	// be verified right now. Retrying may succeed, unlike most causes here.
	StartupFailureWorktreeUnverified StartupFailureReason = "worktree_unverified"
	// StartupFailureCLIVersionTooOld means this Claude Code version is below
	// the minimum Anthropic requires.
	StartupFailureCLIVersionTooOld StartupFailureReason = "cli_version_too_old"
	// StartupFailureBypassRoot means bypass permissions mode was requested
	// while running as root.
	StartupFailureBypassRoot StartupFailureReason = "bypass_root"
	// StartupFailureOrgConfigRequiredUnavailable means the organization
	// requires its policy limits and managed settings before a session
	// starts, and they could not be loaded (network, proxy, or an Anthropic
	// error). Retrying may succeed (sdk.d.ts v0.3.296 L5952).
	StartupFailureOrgConfigRequiredUnavailable StartupFailureReason = "org_config_required_unavailable"
	// StartupFailureOrgConfigRefused means the organization requires its
	// policy limits and managed settings, and Anthropic refused them for
	// this sign-in: an expired or revoked session, or an organization that
	// does not allow Claude Code for this account. Signing in again or an
	// admin's change is the fix, not a retry (sdk.d.ts v0.3.296 L5952).
	StartupFailureOrgConfigRefused StartupFailureReason = "org_config_refused"
	// StartupFailureSandboxRequiredUnavailable means a working sandbox is
	// required and cannot run in this session, for example because
	// bubblewrap is missing or the platform is unsupported. The fix is to
	// make the sandbox available or have the requirement changed
	// (sdk.d.ts v0.3.316 L6211).
	StartupFailureSandboxRequiredUnavailable StartupFailureReason = "sandbox_required_unavailable"
	// StartupFailureInitializeNotFirst means Claude Code was started with
	// --await-initialize and its first stdin line was not the initialize
	// control request. The host or a wrapper script between it and Claude
	// Code wrote or changed that line; the fix is there, not a retry
	// (sdk.d.ts v0.3.319 L6312).
	StartupFailureInitializeNotFirst StartupFailureReason = "initialize_not_first"
	// StartupFailureConfigFileInvalid means a configuration file read at
	// start-up is not valid JSON; Errors names the file and, for the global
	// one, how to restore or repair it. The file is left unchanged and every
	// start without a terminal is refused until it is repaired, so a retry
	// alone does not help (sdk.d.ts v0.3.319 L6312). As of v0.3.325
	// ResultMessage.InvalidConfigFile carries the paths as fields.
	StartupFailureConfigFileInvalid StartupFailureReason = "config_file_invalid"
	// StartupFailureManagedSettingsNotDelivered means Claude Code was started
	// with --managed-settings-in-initialize and could not use the managed
	// settings in the initialize request: stdin ended or failed first, its
	// first line was too long, the request had no usable managedSettings
	// object or a malformed plugins or mcpServers field, or the launch does
	// not read that request at start-up or also passes --managed-settings.
	// Errors says which. No session starts without them; the fix is in the
	// host or a wrapper script, not a retry (sdk.d.ts v0.3.330 L6597).
	StartupFailureManagedSettingsNotDelivered StartupFailureReason = "managed_settings_not_delivered"

	// StartupFailureInitializeFieldsNotDelivered is
	// StartupFailureManagedSettingsNotDelivered for --initialize-fields and
	// the settings or disallowedTools it names, and also fires when a named
	// field's own flag (--settings, --disallowedTools) is passed too. This
	// SDK never sends --initialize-fields and its initialize carries neither
	// field, so passing the flag with settings or disallowedTools through
	// ExtraArgs always ends here, and so does pairing it with
	// Options.Settings or Options.DisallowedTools. An unknown or empty value
	// is refused while flags are parsed instead, with no result frame
	// (sdk.d.ts v0.3.330 L6597).
	StartupFailureInitializeFieldsNotDelivered StartupFailureReason = "initialize_fields_not_delivered"

	// StartupFailureSideloadFlagsDisabled means managed settings set
	// disableSideloadFlags and the launch named plugins, agents or MCP
	// servers of its own: Options.Plugins, Options.Agents, or
	// Options.MCPServers under the default argv delivery. The fix is to drop
	// them or have an administrator approve their source; a launch without
	// them is not refused (sdk.d.ts v0.3.332 L6717).
	StartupFailureSideloadFlagsDisabled StartupFailureReason = "sideload_flags_disabled"

	// StartupFailureResumeTargetNotFound means Options.Resume named a session
	// id or a transcript file and Claude Code found no single conversation
	// to load for it: gone, out of reach for now (a home folder not yet
	// mounted, a folder it cannot read), or stored twice. A retry finds the
	// same unless that changes (sdk.d.ts v0.3.337 L6864).
	StartupFailureResumeTargetNotFound StartupFailureReason = "resume_target_not_found"

	// StartupFailureConsumerTermsReviewInTerminal means the account has not
	// answered the updated Consumer Terms and a start without a terminal
	// cannot ask. The person runs claude in a terminal to review them; a
	// start after that is not refused (sdk.d.ts v0.3.337 L6864).
	StartupFailureConsumerTermsReviewInTerminal StartupFailureReason = "consumer_terms_review_in_terminal"

	// StartupFailureConsumerTermsAcceptOnWeb is
	// StartupFailureConsumerTermsReviewInTerminal for a sign-in that cannot
	// save the answer from Claude Code: the person accepts the terms on
	// claude.ai, at the URL in Errors (sdk.d.ts v0.3.337 L6864).
	StartupFailureConsumerTermsAcceptOnWeb StartupFailureReason = "consumer_terms_accept_on_web"

	// StartupFailureOrgSigninEnded means the person's organization sign-in
	// has ended and Claude Code removed it, and this start must load that
	// organization's managed settings. A retry gets the same answer; the fix
	// is a new sign-in, to that organization or, where the managed settings
	// allow it, to the person's own account. Do not log the person out
	// first: a logout deletes their own login, their saved MCP server logins
	// and their plugin secrets. Every stream-json run writes this result,
	// with or without CLAUDE_CODE_STARTUP_FAILURE_RESULTS (sdk.d.ts v0.3.337
	// L6864).
	StartupFailureOrgSigninEnded StartupFailureReason = "org_signin_ended"
)

// InvalidConfigFile names the config file behind a config_file_invalid
// startup failure. Each path is in the form the machine running Claude Code
// uses, which can differ from the host's.
type InvalidConfigFile struct {
	// Path is the file that is not valid JSON.
	Path string `json:"path"`
	// IsGlobal reports whether this is Claude Code's global config file.
	// Only that file has backups, and only its message says how to repair
	// it.
	IsGlobal bool `json:"is_global"`
	// BackupSearched reports whether Claude Code knows the result of its
	// search for a backup. True with an empty BackupPath means it found
	// none; false means the result is not known, or the file is not the
	// global one.
	BackupSearched bool `json:"backup_searched"`
	// BackupPath is the backup the message in Errors names. Usually it
	// parses, but when no backup does it is the newest found with an
	// account, then the newest holding anything, or at last one that does
	// not parse or could not be read. Show it to a person, or check that it
	// parses before copying it over Path.
	BackupPath string `json:"backup_path,omitempty"`
}

// MessageType implements Message.
func (m ResultMessage) MessageType() string { return "result" }

// MessageOriginKind discriminates a MessageOrigin.
type MessageOriginKind string

const (
	MessageOriginKindHuman            MessageOriginKind = "human"
	MessageOriginKindChannel          MessageOriginKind = "channel"
	MessageOriginKindPeer             MessageOriginKind = "peer"
	MessageOriginKindTaskNotification MessageOriginKind = "task-notification"
	MessageOriginKindCoordinator      MessageOriginKind = "coordinator"
	MessageOriginKindAutoContinuation MessageOriginKind = "auto-continuation"
	// MessageOriginKindObserver marks a message injected by a background
	// observer agent (AgentDefinition.observer). It carries From (the
	// observer agent type) and SenderTaskID (the observer's task id).
	MessageOriginKindObserver MessageOriginKind = "observer"
	// MessageOriginKindObserverActivity marks an activity digest routed to
	// the observer. It carries no additional fields.
	MessageOriginKindObserverActivity MessageOriginKind = "observer-activity"
	// MessageOriginKindUnclassified marks a delivery the harness could not
	// attribute to any of the other kinds. It carries no additional fields
	// (sdk.d.ts v0.3.226 L4227).
	MessageOriginKindUnclassified MessageOriginKind = "unclassified"
)

// MessageOrigin describes the originating actor for a message.
type MessageOrigin struct {
	Kind   MessageOriginKind `json:"kind"`
	Server string            `json:"server,omitempty"`
	From   string            `json:"from,omitempty"`
	Name   string            `json:"name,omitempty"`
	// FromMode is the SENDING session's permission class, as declared by the
	// host that injects this message on local stdin. It lets a recipient
	// deliver a same-class message immediately while a cross-class or
	// undeclared sender is still held at a recipient that runs without
	// asking — so an empty FromMode must be treated as "hold", not as a
	// default. Honored only from the injecting host on local stdin, and set
	// only for the "peer" kind; absent when the host does not declare it
	// (sdk.d.ts v0.3.241 L4350).
	FromMode PeerFromMode `json:"fromMode,omitempty"`
	// SenderTaskID is the observer's task id; set only for the
	// "observer" kind (sdk.d.ts v0.3.201).
	SenderTaskID string `json:"senderTaskId,omitempty"`
	// FromSession is the sender's host-openable session id (the envelope's
	// from-session attribute), set by the sender's host so a receiving UI can
	// link this message back to the sending session. Sender-asserted like
	// From: a navigation target only, never authority. Set only for the
	// "peer" kind; absent when the sender's host provides none and on messages
	// from older senders (sdk.d.ts v0.3.220 L4039).
	FromSession string `json:"fromSession,omitempty"`
	// VerifiedPeerPid is the kernel-verified pid of the process that connected
	// to this session's cross-session messaging socket (SO_PEERCRED /
	// LOCAL_PEERPID) — never read from the payload. Key sender identity on
	// this, never on From, which is sender-authored and forgeable. Absent when
	// unverifiable (Windows, non-UDS ingress); pids are recyclable, so treat
	// it as provenance, not an authentication token (sdk.d.ts v0.3.220 L4052).
	VerifiedPeerPid *int `json:"verifiedPeerPid,omitempty"`
	// Body is the decoded message body with the peer envelope stripped —
	// byte-exact with what the model sees. Set only for the "peer" kind, and
	// only when the turn is exactly one harness-formed envelope; render it
	// instead of re-parsing the message text (sdk.d.ts v0.3.207).
	Body string `json:"body,omitempty"`
	// Subkind refines the "task-notification" kind: a scheduled trigger,
	// the server's notice of an external event, a coordinator co-member
	// SendMessage delivery, a Claude Code Projects relay, or a session-inbox
	// delivery. Absent on plugin and background-event deliveries, and can be
	// absent on webhook and PR-steward ones (sdk.d.ts v0.3.330 L5953).
	Subkind MessageOriginSubkind `json:"subkind,omitempty"`
	// FireReason says why a "scheduled-trigger" delivery fired: a short
	// lowercase token such as "scheduled", "manual", "retry", "catch_up" or
	// "api". Set by the server for cloud routines, or declared by a local
	// host for its own scheduled runs (honored only in a process started
	// with CLAUDE_CODE_HOST_SCHEDULED_RUN=1). Open set; empty when neither
	// sent one (sdk.d.ts v0.3.290 L5383).
	FireReason string `json:"fireReason,omitempty"`
	// RunID is, on a background task's own notification, the run_id its
	// task_* events carried when the notification was queued. Not part of
	// the text the model reads (sdk.d.ts v0.3.296 L5435).
	RunID string `json:"runId,omitempty"`
}

// MessageOriginSubkind refines a MessageOrigin's kind.
type MessageOriginSubkind string

const (
	// MessageOriginSubkindScheduledTrigger marks a "task-notification" origin
	// whose delivery is the fired stored prompt of a scheduled task/routine
	// (stamped from server-asserted provenance; the schedule attests storage,
	// not authorship). The harness frames it as the session's assigned task
	// instead of the generic background-notification frame.
	MessageOriginSubkindScheduledTrigger MessageOriginSubkind = "scheduled-trigger"
	// MessageOriginSubkindPeerSendMessage marks a "task-notification" origin
	// whose delivery is a coordinator co-member SendMessage: model-authored
	// text from another of the same user's sessions, verified by the
	// server-stamped receiver co-membership. It carries task-notification
	// prompt authority but stays distinguishable so the receive-side
	// crossSessionInbound setting can apply to it (sdk.d.ts v0.3.226 L4223).
	MessageOriginSubkindPeerSendMessage MessageOriginSubkind = "peer-send-message"
	// MessageOriginSubkindProjectsRelay marks a "task-notification" origin
	// whose delivery is a Claude Code Projects message that Anthropic servers
	// composed for the project's coordinator session and addressed to one of
	// its thread sessions — either the thread's first message, or a relay
	// carrying project messages. Stamped from server-asserted provenance.
	//
	// The harness frames such a delivery as a message from the coordinator
	// session only when it carries the server's relay stamps; one without them
	// keeps the generic background-notification frame (sdk.d.ts v0.3.241
	// L4377).
	MessageOriginSubkindProjectsRelay MessageOriginSubkind = "projects-relay"
	// MessageOriginSubkindSessionInbox marks a "task-notification" origin
	// delivered through the session's inbox. sdk.d.ts v0.3.290 L5379 adds
	// the value without describing it.
	MessageOriginSubkindSessionInbox MessageOriginSubkind = "session-inbox"
	// MessageOriginSubkindExternalEvent marks the server's own notice of an
	// event outside the session, such as a webhook's. Stamped only from
	// server-asserted provenance; it has the framing and authority of a
	// delivery with no subkind, and the text can quote a third party
	// (sdk.d.ts v0.3.330 L5953).
	MessageOriginSubkindExternalEvent MessageOriginSubkind = "external-event"
)

// PeerFromMode is the sending session's permission class on a "peer" origin.
type PeerFromMode string

const (
	// PeerFromModeBypass marks a sender that runs tools without asking.
	PeerFromModeBypass PeerFromMode = "bypass"
	// PeerFromModePrompting marks a sender that prompts before running tools.
	PeerFromModePrompting PeerFromMode = "prompting"
)

// StreamEvent represents a progressive delta update during streaming.
//
// Stream events allow real-time display of Claude's response as it's generated.
// The Event field indicates whether this is a delta (partial update) or done
// (streaming complete for this message).
type StreamEvent struct {
	Type      string    `json:"type"`  // Always "stream_event"
	Event     string    `json:"event"` // "delta" or "done"
	Delta     string    `json:"delta,omitempty"`
	Timestamp time.Time `json:"timestamp"` // Event timestamp
}

// MessageType implements Message.
func (m StreamEvent) MessageType() string { return "stream_event" }

// TodoUpdateMessage contains task tracking updates from Claude.
//
// Claude automatically creates and updates todos for complex multi-step tasks.
// This message type allows clients to display progress tracking UI.
type TodoUpdateMessage struct {
	Type  string     `json:"type"` // Always "todo_update"
	Items []TodoItem `json:"items"`
}

// MessageType implements Message.
func (m TodoUpdateMessage) MessageType() string { return "todo_update" }

// TodoItem represents a single task in Claude's task list.
//
// Each item has two forms: Content (imperative: "Run tests") and ActiveForm
// (continuous: "Running tests"). The Status field tracks lifecycle state.
type TodoItem struct {
	Content    string     `json:"content"`    // Task description (imperative form)
	ActiveForm string     `json:"activeForm"` // In-progress form (continuous)
	Status     TodoStatus `json:"status"`     // Lifecycle state
}

// TodoStatus represents the lifecycle state of a todo item.
type TodoStatus string

const (
	// TodoStatusPending indicates the task has not started.
	TodoStatusPending TodoStatus = "pending"

	// TodoStatusInProgress indicates the task is currently being worked on.
	TodoStatusInProgress TodoStatus = "in_progress"

	// TodoStatusCompleted indicates the task has finished.
	TodoStatusCompleted TodoStatus = "completed"
)

// SubagentResultMessage contains the result of a subagent invocation.
//
// When Claude delegates work to a specialized subagent, this message
// communicates the outcome back to the main agent.
type SubagentResultMessage struct {
	Type      string `json:"type"`       // Always "subagent_result"
	AgentName string `json:"agent_name"` // Subagent identifier
	Status    string `json:"status"`     // "success" or "error"
	Result    string `json:"result"`     // Subagent output
}

// MessageType implements Message.
func (m SubagentResultMessage) MessageType() string { return "subagent_result" }

// SDKControlRequest represents a control protocol request sent from SDK to CLI.
//
// Control requests are used for initialization, permission checks, hook
// invocations, and other SDK-level coordination. Each request has a unique
// ID for correlation with responses.
type SDKControlRequest struct {
	Type      string                `json:"type"`       // Always "control_request"
	RequestID string                `json:"request_id"` // Unique request ID (snake_case)
	Request   SDKControlRequestBody `json:"request"`    // Nested request payload

	// payload is the request body as the CLI sent it. ParseMessage keeps it
	// because SDKControlRequestBody only types the fields of the requests
	// the SDK sends, and drops the rest of an inbound one.
	payload map[string]interface{}
}

// payloadOnlyControlSubtypes are the inbound control requests whose handlers
// read the untyped payload rather than SDKControlRequestBody.
var payloadOnlyControlSubtypes = map[string]bool{
	"elicitation":             true,
	"request_user_dialog":     true,
	"host_auth_token_refresh": true,
}

// asLegacy rebuilds an inbound request in the legacy control envelope, whose
// handlers read their fields from the untyped payload.
func (r SDKControlRequest) asLegacy() ControlRequest {
	return ControlRequest{
		Type:      "control",
		Subtype:   r.Request.Subtype,
		RequestID: r.RequestID,
		Payload:   r.payload,
	}
}

// ThinkingDisplayOverride is the optional thinking_display payload of a
// set_max_thinking_tokens control request. It distinguishes setting a mode
// from clearing the mode back to the API default: a nil Mode marshals as JSON
// null (clear to API default), while a non-nil Mode marshals as that value.
// Omitting the whole field (a nil *ThinkingDisplayOverride) keeps the display
// mode from session start.
type ThinkingDisplayOverride struct {
	Mode *ThinkingDisplay
}

// MarshalJSON implements json.Marshaler.
func (d ThinkingDisplayOverride) MarshalJSON() ([]byte, error) {
	if d.Mode == nil {
		return []byte("null"), nil
	}
	return json.Marshal(*d.Mode)
}

// UnmarshalJSON implements json.Unmarshaler.
func (d *ThinkingDisplayOverride) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		d.Mode = nil
		return nil
	}
	var mode ThinkingDisplay
	if err := json.Unmarshal(data, &mode); err != nil {
		return err
	}
	d.Mode = &mode
	return nil
}

// MaxThinkingTokensValue is the set_max_thinking_tokens budget. A nil Tokens
// marshals as an explicit null, which resets thinking to the session default;
// omitting the whole field (a nil *MaxThinkingTokensValue) leaves the budget
// as it is. Since v0.3.290 the CLI treats those two differently, where it
// used to read an absent key as null (sdk.d.ts v0.3.290 L5069).
type MaxThinkingTokensValue struct {
	Tokens *int
}

// MarshalJSON implements json.Marshaler.
func (v MaxThinkingTokensValue) MarshalJSON() ([]byte, error) {
	if v.Tokens == nil {
		return []byte("null"), nil
	}
	return json.Marshal(*v.Tokens)
}

// UnmarshalJSON implements json.Unmarshaler.
func (v *MaxThinkingTokensValue) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		v.Tokens = nil
		return nil
	}
	var tokens int
	if err := json.Unmarshal(data, &tokens); err != nil {
		return err
	}
	v.Tokens = &tokens
	return nil
}

// HasSubscribersValue is the set_has_subscribers answer. The key is required
// on the wire, so a nil Watched marshals as an explicit null: the host does
// not know, which the CLI counts as watched (sdk.d.ts v0.3.319 L5387).
type HasSubscribersValue struct {
	Watched *bool
}

// MarshalJSON implements json.Marshaler.
func (v HasSubscribersValue) MarshalJSON() ([]byte, error) {
	if v.Watched == nil {
		return []byte("null"), nil
	}
	return json.Marshal(*v.Watched)
}

// UnmarshalJSON implements json.Unmarshaler.
func (v *HasSubscribersValue) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		v.Watched = nil
		return nil
	}
	var watched bool
	if err := json.Unmarshal(data, &watched); err != nil {
		return err
	}
	v.Watched = &watched
	return nil
}

// SDKMCPServerConfig carries per-server settings for an in-process MCP server
// named in SDKControlRequestBody.SDKMCPServers. The name list stays a bare
// []string; this map sits beside it and is keyed by the same names
// (sdk.d.ts v0.3.251 L3845).
type SDKMCPServerConfig struct {
	// Timeout is the per-server tool-call timeout in milliseconds. See
	// McpServerOptions.Timeout.
	Timeout *int `json:"timeout,omitempty"`

	// Tools is the per-tool permission policy. See
	// McpServerOptions.ToolPolicies.
	Tools []MCPServerToolPolicy `json:"tools,omitempty"`
}

// SDKControlRequestBody contains the actual request data.
// Note: This is a union type - different fields are used for different subtypes.
type SDKControlRequestBody struct {
	Subtype                string                              `json:"subtype"`                          // Request subtype
	Hooks                  map[string][]SDKHookCallbackMatcher `json:"hooks,omitempty"`                  // For initialize
	SDKMCPServers          []string                            `json:"sdkMcpServers,omitempty"`          // For initialize
	SDKMCPServerConfigs    map[string]SDKMCPServerConfig       `json:"sdkMcpServerConfigs,omitempty"`    // For initialize
	MCPServers             map[string]MCPServerConfig          `json:"mcpServers,omitempty"`             // For initialize
	JSONSchema             map[string]interface{}              `json:"jsonSchema,omitempty"`             // For initialize
	SystemPrompt           string                              `json:"systemPrompt,omitempty"`           // For initialize
	AppendSystemPrompt     string                              `json:"appendSystemPrompt,omitempty"`     // For initialize
	SystemPromptSnapshot   *bool                               `json:"systemPromptSnapshot,omitempty"`   // For initialize
	PlanModeInstructions   string                              `json:"planModeInstructions,omitempty"`   // For initialize
	ExcludeDynamicSections *bool                               `json:"excludeDynamicSections,omitempty"` // For initialize
	Agents                 map[string]interface{}              `json:"agents,omitempty"`                 // For initialize
	Title                  string                              `json:"title,omitempty"`                  // For initialize/rename_session
	Skills                 []string                            `json:"skills,omitempty"`                 // For initialize
	PromptSuggestions      *bool                               `json:"promptSuggestions,omitempty"`      // For initialize
	AgentProgressSummaries *bool                               `json:"agentProgressSummaries,omitempty"` // For initialize
	ForwardSubagentText    *bool                               `json:"forwardSubagentText,omitempty"`    // For initialize
	ToolAliases            map[string]string                   `json:"toolAliases,omitempty"`            // For initialize
	SupportedDialogKinds   []string                            `json:"supportedDialogKinds,omitempty"`   // For initialize
	PerTaskStopAffordance  *bool                               `json:"perTaskStopAffordance,omitempty"`  // For initialize
	// AskWhenAutoModeCannotCheck carries Options.AskWhenAutoModeCannotCheck.
	AskWhenAutoModeCannotCheck *bool `json:"askWhenAutoModeCannotCheck,omitempty"` // For initialize
	// Plugins carries the plugin list when Options.PluginDelivery is
	// PluginDeliveryInitialize, keeping it off the command line. Read only by
	// a CLI launched with --await-initialize, which consults this request
	// during startup before any plugin work; without that flag, on a repeated
	// initialize, or over a remote session transport it loads nothing.
	Plugins   []PluginConfig         `json:"plugins,omitempty"`     // For initialize
	ToolName  string                 `json:"tool_name,omitempty"`   // For can_use_tool/hook_callback
	Input     map[string]interface{} `json:"input,omitempty"`       // For can_use_tool/hook_callback
	ToolUseID string                 `json:"tool_use_id,omitempty"` // For can_use_tool/hooks/background_tasks
	AgentID   string                 `json:"agent_id,omitempty"`    // For can_use_tool

	// Inbound can_use_tool context. These describe how the ask reached the
	// host and constrain how it may be rendered; see PermissionContext.
	RequiresUserInteraction bool                 `json:"requires_user_interaction,omitempty"`
	SuppressAlwaysAllowRule bool                 `json:"suppress_always_allow_rule,omitempty"`
	DefaultToNo             bool                 `json:"default_to_no,omitempty"`
	NonBlocking             bool                 `json:"non_blocking,omitempty"`
	AutoModeUnchecked       bool                 `json:"auto_mode_unchecked,omitempty"`
	MatchedAskRule          *MatchedAskRule      `json:"matched_ask_rule,omitempty"`
	MCPServer               *MCPServerProvenance `json:"mcp_server,omitempty"`

	CallbackID        string                   `json:"callback_id,omitempty"`         // For hook_callback
	Mode              string                   `json:"mode,omitempty"`                // For set_permission_mode
	Model             string                   `json:"model,omitempty"`               // For set_model
	MaxThinkingTokens *MaxThinkingTokensValue  `json:"max_thinking_tokens,omitempty"` // For set_max_thinking_tokens
	ThinkingDisplay   *ThinkingDisplayOverride `json:"thinking_display,omitempty"`    // For set_max_thinking_tokens
	HasSubscribers    *HasSubscribersValue     `json:"has_subscribers,omitempty"`     // For set_has_subscribers
	Directory         string                   `json:"directory,omitempty"`           // For register_repo_root
	ReloadClaudeMD    *bool                    `json:"reload_claude_md,omitempty"`    // For register_repo_root
	ReloadPlugins     *bool                    `json:"reload_plugins,omitempty"`      // For register_repo_root
	ReloadSkills      *bool                    `json:"reload_skills,omitempty"`       // For register_repo_root
	UserMessageID     string                   `json:"user_message_id,omitempty"`     // For rewind_files
	DryRun            *bool                    `json:"dry_run,omitempty"`             // For rewind_files
	CancelQueued      *bool                    `json:"cancel_queued,omitempty"`       // For interrupt (interrupt_cancel_queued_v1)
	Path              string                   `json:"path,omitempty"`                // For read_file/seed_read_state
	MaxBytes          *int                     `json:"max_bytes,omitempty"`           // For read_file
	Encoding          string                   `json:"encoding,omitempty"`            // For read_file ("utf-8"|"base64")
	MTime             *int64                   `json:"mtime,omitempty"`               // For seed_read_state
	Settings          *map[string]interface{}  `json:"settings,omitempty"`            // For apply_flag_settings/update_settings/initialize
	SettingsSource    string                   `json:"source,omitempty"`              // For update_settings/rename_session
	// RenameSessionID guards a rename_session against naming the wrong
	// conversation: when set and this process has since moved to another
	// session, the CLI refuses the request instead of renaming the new one.
	RenameSessionID   string                      `json:"session_id,omitempty"`           // For rename_session
	Description       string                      `json:"description,omitempty"`          // For submit_feedback
	Surface           string                      `json:"surface,omitempty"`              // For submit_feedback
	TaskID            string                      `json:"task_id,omitempty"`              // For stop_task/get_task_output
	ServerName        string                      `json:"server_name,omitempty"`          // For mcp_message (snake_case)
	MCPServerName     string                      `json:"serverName,omitempty"`           // For mcp_reconnect/mcp_toggle/mcp_set_servers/mcp_read_resource (camelCase)
	URI               string                      `json:"uri,omitempty"`                  // For mcp_read_resource
	Enabled           *bool                       `json:"enabled,omitempty"`              // For mcp_toggle (pointer so explicit false serializes)
	Servers           *map[string]MCPServerConfig `json:"servers,omitempty"`              // For mcp_set_servers (pointer so nil/empty round-trips as {})
	Message           map[string]interface{}      `json:"message,omitempty"`              // For mcp_message (JSONRPC)
	Detail            string                      `json:"detail,omitempty"`               // For get_context_usage ("summary"|"full")
	SkipBehaviors     bool                        `json:"skip_behaviors,omitempty"`       // For get_usage
	HoldOnCacheImpact bool                        `json:"hold_on_cache_impact,omitempty"` // For reload_plugins
	AddPlugins        []PluginConfig              `json:"add_plugins,omitempty"`          // For reload_plugins
	RefuseIfBusy      bool                        `json:"refuse_if_busy,omitempty"`       // For reload_plugins (reload_plugins_refuse_if_busy_v1)
}

// SDKHookCallbackMatcher defines hook callback matching configuration.
type SDKHookCallbackMatcher struct {
	Matcher         string   `json:"matcher,omitempty"`
	HookCallbackIDs []string `json:"hookCallbackIds"`
	Timeout         int      `json:"timeout,omitempty"` // Timeout in seconds
	// OnFailure is HookConfig.OnFailure on the wire (sdk.d.ts v0.3.319
	// L5514).
	OnFailure HookOnFailure `json:"onFailure,omitempty"`
}

// MessageType implements Message.
func (m SDKControlRequest) MessageType() string { return "control_request" }

// SDKControlResponse represents a control protocol response from CLI to SDK.
//
// Control responses correlate to requests via RequestID and contain either
// a result payload or an error.
type SDKControlResponse struct {
	Type     string                 `json:"type"`     // Always "control_response"
	Response SDKControlResponseBody `json:"response"` // Nested response payload
}

// SDKControlResponseBody contains the actual response data.
//
// PendingPermissionRequests and PendingUserDialogRequests are emitted on
// both "success" and "error" subtypes. The TS SDK attaches them to the
// `initialize` response so a client joining an already-initialized session
// learns about in-flight permission prompts and user dialogs — the
// can_use_tool and request_user_dialog requests this CLI process has issued
// and not yet resolved.
//
// As of CLI v2.1.268 both are always present (possibly empty) on a success
// initialize; an earlier CLI could omit them, so a nil slice means an older
// CLI, not "nothing pending". A prompt inherited from a previous worker of the
// same session can stay answerable without appearing here and without a
// control_cancel_request; a session_state of "requires_action" on the same
// reply signals one the CLI is holding, though not every inherited prompt is
// signaled. See sdk.d.ts v0.3.270 L306-L333.
//
// PendingElicitationRequests lists the elicitation requests MCP servers have
// raised through this CLI process and that are not yet answered or
// withdrawn. Not every session lists them yet, so nil says nothing about
// what is pending (sdk.d.ts v0.3.316 L426/L453).
//
// Client and Protocol keep only Response from the initialize reply, so none
// of the three lists reaches them today; they are visible to callers that
// run ParseMessage on the raw stream.
type SDKControlResponseBody struct {
	Subtype                    string                      `json:"subtype"`                                // "success" or "error"
	RequestID                  string                      `json:"request_id"`                             // Correlates to request
	Response                   map[string]interface{}      `json:"response,omitempty"`                     // Success response data
	Error                      string                      `json:"error,omitempty"`                        // Error message
	ErrorCode                  ControlErrorCode            `json:"error_code,omitempty"`                   // Machine-readable error code (open set)
	PendingPermissionRequests  []SDKControlRequest         `json:"pending_permission_requests,omitempty"`  // In-flight permission prompts (success+error)
	PendingUserDialogRequests  []SDKControlRequest         `json:"pending_user_dialog_requests,omitempty"` // In-flight user dialogs (success+error)
	PendingElicitationRequests []PendingElicitationRequest `json:"pending_elicitation_requests,omitempty"` // In-flight MCP elicitations (success+error)
}

// PendingElicitationRequest is an elicitation control_request as the CLI
// first sent it, replayed on a control response so a client that joins after
// an MCP server asked can still show the question. The CLI may also deliver
// the same request_id as a live or replayed control_request frame; a reader
// that renders both should key on RequestID.
//
// Upstream types the list as SDKControlRequest[]. Request stays a raw map
// here because SDKControlRequestBody.Message is the mcp_message JSON-RPC
// object, and an elicitation's message is a string: decoding one into the
// other would fail the whole control response (sdk.d.ts v0.3.316 L426).
type PendingElicitationRequest struct {
	Type      string                 `json:"type"`       // Always "control_request"
	RequestID string                 `json:"request_id"` // Correlates to the response
	Request   map[string]interface{} `json:"request"`    // The elicitation request body
}

// Elicitation returns the request as OnElicitation would receive it.
func (r PendingElicitationRequest) Elicitation() ElicitationRequest {
	return elicitationRequestFromPayload(r.Request)
}

// MessageType implements Message.
func (m SDKControlResponse) MessageType() string { return "control_response" }

// SDKControlCancelRequest cancels a pending control request.
type SDKControlCancelRequest struct {
	Type      string `json:"type"`       // Always "control_cancel_request"
	RequestID string `json:"request_id"` // Request to cancel
}

// MessageType implements Message.
func (m SDKControlCancelRequest) MessageType() string { return "control_cancel_request" }

// KeepAliveMessage is a heartbeat message.
type KeepAliveMessage struct {
	Type string `json:"type"` // Always "keep_alive"
}

// MessageType implements Message.
func (m KeepAliveMessage) MessageType() string { return "keep_alive" }

// ToolProgressMessage reports tool execution progress.
type ToolProgressMessage struct {
	Type               string  `json:"type"`                 // Always "tool_progress"
	ToolUseID          string  `json:"tool_use_id"`          // Tool invocation ID
	ToolName           string  `json:"tool_name"`            // Tool name
	ParentToolUseID    *string `json:"parent_tool_use_id"`   // Parent tool if nested
	ElapsedTimeSeconds float64 `json:"elapsed_time_seconds"` // Time elapsed
	TaskID             *string `json:"task_id,omitempty"`    // Task ID if associated with a task
	// Heartbeat is true when this frame is a liveness heartbeat rather than a
	// content-bearing progress update (sdk.d.ts v0.3.215).
	Heartbeat bool `json:"heartbeat,omitempty"`
	// SubagentType is the subagent type driving the tool, when the progress
	// originates from a Task-tool subagent (sdk.d.ts v0.3.215).
	SubagentType string `json:"subagent_type,omitempty"`
	// SubagentRetry describes an in-flight subagent retry, when the progress
	// frame marks a retry attempt. Nil otherwise (sdk.d.ts v0.3.215).
	SubagentRetry *SubagentRetry `json:"subagent_retry,omitempty"`
	// Description is the running tool's own description of what it is
	// doing, carried on Heartbeat frames when the tool gives one (sdk.d.ts
	// v0.3.337 L7200).
	Description string `json:"description,omitempty"`
	UUID        string `json:"uuid"`       // Message UUID
	SessionID   string `json:"session_id"` // Session ID
}

// SubagentRetry describes a subagent retry attempt reported on a
// ToolProgressMessage (sdk.d.ts v0.3.215).
type SubagentRetry struct {
	AgentID       string `json:"agent_id"`
	Attempt       int    `json:"attempt"`
	MaxRetries    int    `json:"max_retries"`
	RetryDelayMs  int    `json:"retry_delay_ms"`
	ErrorStatus   *int   `json:"error_status"` // null for connection errors with no HTTP response
	ErrorCategory string `json:"error_category"`
}

// MessageType implements Message.
func (m ToolProgressMessage) MessageType() string { return "tool_progress" }

// ToolUseSummaryMessage reports a summary of preceding tool uses.
type ToolUseSummaryMessage struct {
	Type                string   `json:"type"`                   // Always "tool_use_summary"
	Summary             string   `json:"summary"`                // Summary text
	PrecedingToolUseIDs []string `json:"preceding_tool_use_ids"` // Tool use IDs summarized
	UUID                string   `json:"uuid"`                   // Message UUID
	SessionID           string   `json:"session_id"`             // Session ID
}

// MessageType implements Message.
func (m ToolUseSummaryMessage) MessageType() string { return "tool_use_summary" }

// PromptSuggestionMessage contains a predicted next user prompt.
type PromptSuggestionMessage struct {
	Type       string `json:"type"`       // Always "prompt_suggestion"
	Suggestion string `json:"suggestion"` // Suggested prompt text
	UUID       string `json:"uuid"`       // Message UUID
	SessionID  string `json:"session_id"` // Session ID
}

// MessageType implements Message.
func (m PromptSuggestionMessage) MessageType() string { return "prompt_suggestion" }

// ActiveGoalMessage reports the state of the session's /goal Stop hook: it fires
// when the hook reports the goal met (Value cleared to nil) or not-yet-met
// (Value bumps Iterations and LastReason). Any surface with a goal indicator
// re-renders from it.
type ActiveGoalMessage struct {
	Type      string           `json:"type"`       // Always "active_goal"
	Value     *ActiveGoalValue `json:"value"`      // Goal state; nil when the goal is cleared
	UUID      string           `json:"uuid"`       // Unique message ID
	SessionID string           `json:"session_id"` // Session identifier
}

// ActiveGoalValue is the goal state carried by an ActiveGoalMessage.
type ActiveGoalValue struct {
	Condition     string `json:"condition"`             // Goal condition text
	Iterations    int    `json:"iterations"`            // Iterations elapsed while the goal is unmet
	SetAt         int64  `json:"set_at"`                // When the goal was set
	TokensAtStart int    `json:"tokens_at_start"`       // Token count when the goal was set
	LastReason    string `json:"last_reason,omitempty"` // Latest not-yet-met reason from the hook
}

// MessageType implements Message.
func (m ActiveGoalMessage) MessageType() string { return "active_goal" }

// ConversationResetMessage is emitted by /clear, plan-mode exit,
// fresh-session, and onboarding flows. The surface should mount a fresh
// transcript under NewConversationID and reset any cached session title.
type ConversationResetMessage struct {
	Type              string `json:"type"`                // Always "conversation_reset"
	NewConversationID string `json:"new_conversation_id"` // Conversation ID to mount the fresh transcript under
	UUID              string `json:"uuid"`                // Unique message ID
	SessionID         string `json:"session_id"`          // Session identifier
	// Trigger says what discarded the conversation. It's informational: a
	// consumer resets on every conversation_reset whatever it says, and
	// treats an empty (older CLI) or unknown value as an unspecified reset
	// (sdk.d.ts v0.3.290 L5132).
	Trigger ConversationResetTrigger `json:"trigger,omitempty"`
	// UserMessageUUID is set only for ConversationResetTriggerClear: the uuid
	// of the user message whose /clear ran (the client's own uuid when it
	// sent one). It lets a consumer match this frame to a /clear it already
	// saw and wipe once, whichever arrives first, instead of relying on
	// arrival order. Empty when that uuid is not canonical.
	UserMessageUUID string `json:"user_message_uuid,omitempty"`
	// Timestamp is when the reset happened, as an ISO 8601 UTC string from
	// the clock of the process that performed it. For display only, not for
	// ordering frames; fall back to receive time when empty.
	Timestamp string `json:"timestamp,omitempty"`
}

// ConversationResetTrigger names what discarded a conversation. Open set:
// compare against the constants, but expect values beyond them.
type ConversationResetTrigger string

const (
	// ConversationResetTriggerClear is /clear, or its /reset and /new
	// aliases.
	ConversationResetTriggerClear ConversationResetTrigger = "clear"
	// ConversationResetTriggerPlanModeExit is leaving plan mode with the
	// clear-context option.
	ConversationResetTriggerPlanModeExit ConversationResetTrigger = "plan_mode_exit"
	// ConversationResetTriggerFreshSession is a flow that starts a fresh
	// session to implement an approved plan.
	ConversationResetTriggerFreshSession ConversationResetTrigger = "fresh_session"
	// ConversationResetTriggerOnboarding is an onboarding flow re-run inside
	// an existing session.
	ConversationResetTriggerOnboarding ConversationResetTrigger = "onboarding"
)

// MessageType implements Message.
func (m ConversationResetMessage) MessageType() string { return "conversation_reset" }

// RateLimitEventMessage reports rate limit information changes.
type RateLimitEventMessage struct {
	Type          string        `json:"type"`            // Always "rate_limit_event"
	RateLimitInfo RateLimitInfo `json:"rate_limit_info"` // Rate limit details
	UUID          string        `json:"uuid"`            // Message UUID
	SessionID     string        `json:"session_id"`      // Session ID
}

// MessageType implements Message.
func (m RateLimitEventMessage) MessageType() string { return "rate_limit_event" }

// RateLimitStatus is the status of a rate limit check.
type RateLimitStatus string

const (
	RateLimitStatusAllowed        RateLimitStatus = "allowed"
	RateLimitStatusAllowedWarning RateLimitStatus = "allowed_warning"
	RateLimitStatusRejected       RateLimitStatus = "rejected"
)

// RateLimitScope names which spend limit blocked a request, when the limit
// that bit was not the member's own cap (sdk.d.ts v0.3.270 L5270).
type RateLimitScope string

const (
	// RateLimitScopeService means a service-wide spend limit blocked it.
	RateLimitScopeService RateLimitScope = "service"
	// RateLimitScopeChannel means a per-channel spend limit blocked it.
	RateLimitScopeChannel RateLimitScope = "channel"
	// RateLimitScopeGroupPool means a pooled group budget shared by the
	// member's team is used up. Without this the denial is indistinguishable
	// from the member exhausting their own monthly cap, which is the wrong
	// thing to tell the user.
	RateLimitScopeGroupPool RateLimitScope = "group_pool"
)

// TerminalReason explains why a result message reached a terminal state.
type TerminalReason string

const (
	TerminalReasonBlockingLimit      TerminalReason = "blocking_limit"
	TerminalReasonRapidRefillBreaker TerminalReason = "rapid_refill_breaker"
	TerminalReasonPromptTooLong      TerminalReason = "prompt_too_long"
	TerminalReasonImageError         TerminalReason = "image_error"
	TerminalReasonModelError         TerminalReason = "model_error"
	TerminalReasonAbortedStreaming   TerminalReason = "aborted_streaming"
	TerminalReasonAbortedTools       TerminalReason = "aborted_tools"
	TerminalReasonStopHookPrevented  TerminalReason = "stop_hook_prevented"
	TerminalReasonHookStopped        TerminalReason = "hook_stopped"
	TerminalReasonToolDeferred       TerminalReason = "tool_deferred"
	TerminalReasonMaxTurns           TerminalReason = "max_turns"
	// TerminalReasonBackgroundRequested marks a loop that yielded because the
	// turn was moved to a background task. Added in sdk.d.ts v0.3.195 L6475.
	TerminalReasonBackgroundRequested TerminalReason = "background_requested"
	TerminalReasonCompleted           TerminalReason = "completed"

	// Added in sdk.d.ts v0.3.207 L6714.
	TerminalReasonAPIError                       TerminalReason = "api_error"
	TerminalReasonMalformedToolUseExhausted      TerminalReason = "malformed_tool_use_exhausted"
	TerminalReasonBudgetExhausted                TerminalReason = "budget_exhausted"
	TerminalReasonStructuredOutputRetryExhausted TerminalReason = "structured_output_retry_exhausted"
	TerminalReasonToolDeferredUnavailable        TerminalReason = "tool_deferred_unavailable"
	TerminalReasonTurnSetupFailed                TerminalReason = "turn_setup_failed"
	// TerminalReasonFiveHourLineReached is a run stopped because the
	// person's 5-hour usage limit reached the share of it they budgeted for
	// this session (sdk.d.ts v0.3.346 L11208).
	TerminalReasonFiveHourLineReached TerminalReason = "five_hour_line_reached"
	// TerminalReasonConversationEnded (sdk.d.ts v0.3.353 L11610).
	TerminalReasonConversationEnded TerminalReason = "conversation_ended"
)

// FastModeState is the current state of Claude Code fast mode.
type FastModeState string

const (
	FastModeStateOff      FastModeState = "off"
	FastModeStateCooldown FastModeState = "cooldown"
	FastModeStateOn       FastModeState = "on"
)

// FastModeDisabledReason explains why fast mode cannot serve a request right
// now. Absent when nothing blocks it (a request may still choose standard
// speed). A paused-after-rate-limit run is not reported here; it rides
// FastModeState as "cooldown". Mirrors sdk.d.ts v0.3.220 L633.
type FastModeDisabledReason string

const (
	FastModeDisabledReasonFree               FastModeDisabledReason = "free"
	FastModeDisabledReasonPreference         FastModeDisabledReason = "preference"
	FastModeDisabledReasonExtraUsageDisabled FastModeDisabledReason = "extra_usage_disabled"
	FastModeDisabledReasonNetworkError       FastModeDisabledReason = "network_error"
	FastModeDisabledReasonUnknown            FastModeDisabledReason = "unknown"
	FastModeDisabledReasonNotFirstParty      FastModeDisabledReason = "not_first_party"
	FastModeDisabledReasonDisabledByEnv      FastModeDisabledReason = "disabled_by_env"
	FastModeDisabledReasonModelNotAllowed    FastModeDisabledReason = "model_not_allowed"
	FastModeDisabledReasonSDKOptInRequired   FastModeDisabledReason = "sdk_opt_in_required"
	FastModeDisabledReasonPending            FastModeDisabledReason = "pending"
)

// RateLimitType identifies the quota window or overage bucket.
type RateLimitType string

const (
	RateLimitTypeFiveHour       RateLimitType = "five_hour"
	RateLimitTypeSevenDay       RateLimitType = "seven_day"
	RateLimitTypeSevenDayOpus   RateLimitType = "seven_day_opus"
	RateLimitTypeSevenDaySonnet RateLimitType = "seven_day_sonnet"
	// RateLimitTypeSevenDayOverageIncluded is the seven-day window for the
	// overage-included model bucket. Added in sdk.d.ts v0.3.195 L3926.
	RateLimitTypeSevenDayOverageIncluded RateLimitType = "seven_day_overage_included"
	RateLimitTypeOverage                 RateLimitType = "overage"
)

// RateLimitOverageDisabledReason explains why overage is unavailable.
type RateLimitOverageDisabledReason string

const (
	RateLimitOverageDisabledReasonOverageNotProvisioned   RateLimitOverageDisabledReason = "overage_not_provisioned"
	RateLimitOverageDisabledReasonOrgLevelDisabled        RateLimitOverageDisabledReason = "org_level_disabled"
	RateLimitOverageDisabledReasonOrgLevelDisabledUntil   RateLimitOverageDisabledReason = "org_level_disabled_until"
	RateLimitOverageDisabledReasonOutOfCredits            RateLimitOverageDisabledReason = "out_of_credits"
	RateLimitOverageDisabledReasonSeatTierLevelDisabled   RateLimitOverageDisabledReason = "seat_tier_level_disabled"
	RateLimitOverageDisabledReasonMemberLevelDisabled     RateLimitOverageDisabledReason = "member_level_disabled"
	RateLimitOverageDisabledReasonSeatTierZeroCreditLimit RateLimitOverageDisabledReason = "seat_tier_zero_credit_limit" //nolint:gosec // G101: upstream enum literal, not a credential
	RateLimitOverageDisabledReasonGroupZeroCreditLimit    RateLimitOverageDisabledReason = "group_zero_credit_limit"     //nolint:gosec // G101: upstream enum literal, not a credential
	RateLimitOverageDisabledReasonMemberZeroCreditLimit   RateLimitOverageDisabledReason = "member_zero_credit_limit"    //nolint:gosec // G101: upstream enum literal, not a credential
	RateLimitOverageDisabledReasonOrgServiceLevelDisabled RateLimitOverageDisabledReason = "org_service_level_disabled"
	RateLimitOverageDisabledReasonNoLimitsConfigured      RateLimitOverageDisabledReason = "no_limits_configured"
	RateLimitOverageDisabledReasonFetchError              RateLimitOverageDisabledReason = "fetch_error"
	RateLimitOverageDisabledReasonUnknown                 RateLimitOverageDisabledReason = "unknown"
)

// RateLimitInfo contains rate limit details for claude.ai subscription users.
type RateLimitInfo struct {
	Status                RateLimitStatus                 `json:"status"`
	ResetsAt              *int64                          `json:"resetsAt,omitempty"`
	RateLimitType         *RateLimitType                  `json:"rateLimitType,omitempty"`
	Utilization           *float64                        `json:"utilization,omitempty"`
	OverageStatus         *RateLimitStatus                `json:"overageStatus,omitempty"`
	OverageResetsAt       *int64                          `json:"overageResetsAt,omitempty"`
	OverageDisabledReason *RateLimitOverageDisabledReason `json:"overageDisabledReason,omitempty"`
	IsUsingOverage        *bool                           `json:"isUsingOverage,omitempty"`
	OverageInUse          *bool                           `json:"overageInUse,omitempty"`
	// OverageEnabled reports whether overage is turned on for the account
	// at all, independent of whether it is in use right now (sdk.d.ts
	// v0.3.296 L5715).
	OverageEnabled     *bool    `json:"overageEnabled,omitempty"`
	SurpassedThreshold *float64 `json:"surpassedThreshold,omitempty"`
	// LimitScope names which spend limit blocked the request when it is not
	// the member's own cap. RateLimitScopeGroupPool in particular means a
	// pooled group budget shared by the member's team is used up — a denial
	// that otherwise looks identical to hitting one's own monthly cap, so a
	// host telling the user what to do about it has to branch on this.
	//
	// Empty on a plain member denial and from older CLIs (sdk.d.ts v0.3.270
	// L5270).
	LimitScope RateLimitScope `json:"limitScope,omitempty"`
	// ErrorCode signals a credit-exhaustion condition; the only defined value
	// is "credits_required". Open string for forward compatibility.
	ErrorCode string `json:"errorCode,omitempty"`
	// CanUserPurchaseCredits reports whether the user can buy credits to lift
	// the limit.
	CanUserPurchaseCredits *bool `json:"canUserPurchaseCredits,omitempty"`
	// HasChargeableSavedPaymentMethod reports whether a chargeable payment
	// method is already on file.
	HasChargeableSavedPaymentMethod *bool `json:"hasChargeableSavedPaymentMethod,omitempty"`
}

// RateLimitErrorCodeCreditsRequired is the only defined RateLimitInfo.ErrorCode
// value: the limit can be lifted by purchasing credits.
const RateLimitErrorCodeCreditsRequired = "credits_required"

// AuthStatusMessage reports authentication status.
type AuthStatusMessage struct {
	Type             string   `json:"type"`             // Always "auth_status"
	IsAuthenticating bool     `json:"isAuthenticating"` // Whether auth is in progress
	Output           []string `json:"output"`           // Auth output messages
	Error            string   `json:"error,omitempty"`  // Error if any
	UUID             string   `json:"uuid"`             // Message UUID
	SessionID        string   `json:"session_id"`       // Session ID
}

// MessageType implements Message.
func (m AuthStatusMessage) MessageType() string { return "auth_status" }

// Legacy ControlRequest/ControlResponse kept for backward compatibility.
// These may be used internally but SDKControlRequest/SDKControlResponse
// should be used for CLI communication.

// ControlRequest represents a legacy control protocol request.
type ControlRequest struct {
	Type      string                 `json:"type"`              // "control"
	Subtype   string                 `json:"subtype"`           // Request subtype
	RequestID string                 `json:"requestId"`         // Unique request ID
	Payload   map[string]interface{} `json:"payload,omitempty"` // Request data
}

// MessageType implements Message.
func (m ControlRequest) MessageType() string { return "control" }

// ControlResponse represents a legacy control protocol response.
type ControlResponse struct {
	Type      string                 `json:"type"`             // "control"
	RequestID string                 `json:"requestId"`        // Correlates to request
	Result    map[string]interface{} `json:"result,omitempty"` // Response data
	Error     *ProtocolError         `json:"error,omitempty"`  // Error details
}

// MessageType implements Message.
func (m ControlResponse) MessageType() string { return "control" }

// ProtocolError represents an error in the control protocol.
type ProtocolError struct {
	Code    string `json:"code"`    // Error code
	Message string `json:"message"` // Human-readable message
}

// Usage tracks token consumption and cost for billing.
//
// Usage data appears in assistant messages (per-message) and result messages
// (cumulative). Token counts distinguish between input (prompt) and output
// (completion) tokens.
type Usage struct {
	InputTokens  int     `json:"input_tokens"`  // Prompt tokens
	OutputTokens int     `json:"output_tokens"` // Completion tokens
	TotalTokens  int     `json:"total_tokens"`  // Sum of input + output
	Cost         float64 `json:"cost"`          // Estimated cost in USD
}

// SystemMessage represents the initialization message from Claude Code.
//
// This message is sent at the start of a session and contains information
// about available tools, MCP servers, models, and permissions.
type SystemMessage struct {
	Type           string          `json:"type"`           // Always "system"
	Subtype        string          `json:"subtype"`        // "init" or "compact_boundary"
	UUID           string          `json:"uuid"`           // Unique message ID
	SessionID      string          `json:"session_id"`     // Session identifier
	APIKeySource   string          `json:"apiKeySource"`   // Where the API key comes from
	Cwd            string          `json:"cwd"`            // Current working directory
	Tools          []string        `json:"tools"`          // Available tools
	MCPServers     []MCPServerInfo `json:"mcp_servers"`    // MCP server status
	Model          string          `json:"model"`          // Active model
	PermissionMode PermissionMode  `json:"permissionMode"` // Current permission mode
	SlashCommands  []string        `json:"slash_commands"` // Available slash commands
	// TerminalSlashCommands is the subset of SlashCommands whose UX is bound
	// to the local terminal, e.g. exit and statusline. Phone and other remote
	// UIs should hide these from command menus; desktop surfaces may keep
	// them. Set only when non-empty, so an empty slice means either an older
	// CLI or a session where no advertised command carries the tag — in both
	// cases, showing everything is the safe fallback (sdk.d.ts v0.3.233
	// L4712).
	TerminalSlashCommands []string       `json:"terminal_slash_commands,omitempty"`
	OutputStyle           string         `json:"output_style"`        // Output formatting style
	ClaudeCodeVersion     string         `json:"claude_code_version"` // Claude Code version
	Skills                []string       `json:"skills"`              // Available skills
	Plugins               []SystemPlugin `json:"plugins"`             // Available plugins
	// PluginErrors lists plugin load-time errors. A plugin that did not load
	// at all is absent from Plugins; one that loaded without some component
	// keeps its row and also gets an entry here. Absent when there are no
	// errors, but also always absent on a Remote Control worker and the
	// hosted worker, so an empty slice does not assert a clean load. A
	// plugin that managed settings enable but the loader could not load is
	// listed too, which trips a length check on every throwaway CI runner
	// that has no copy yet; CLAUDE_CODE_SYNC_PLUGIN_INSTALL=1 makes the first
	// turn wait for the install. Over a transport that may store its frames,
	// such an entry carries a fixed sentence in Message, with no path or URL
	// (sdk.d.ts v0.3.325 L6553).
	PluginErrors  []SystemPluginError `json:"plugin_errors,omitempty"`
	Agents        []string            `json:"agents,omitempty"`          // Available agents
	Betas         []string            `json:"betas,omitempty"`           // Enabled beta flags
	FastModeState *FastModeState      `json:"fast_mode_state,omitempty"` // Fast mode state
	// FastModeDisabledReason explains why fast mode could not serve, when
	// FastModeState is not "on". Absent when nothing blocks it.
	FastModeDisabledReason *FastModeDisabledReason `json:"fast_mode_disabled_reason,omitempty"`
	// Capabilities lists protocol capabilities this CLI supports, so consumers
	// can feature-detect instead of version-sniffing. Open set — ignore unknown
	// values and check each capability for exactly the behavior used.
	// "interrupt_receipt_v1" means the interrupt control response carries
	// still_queued. "interrupt_cancel_queued_v1" means the interrupt honors
	// cancel_queued:true — queued and pending-dispatch commands are cancelled
	// alongside the abort and listed on the response's cancelled field (see
	// Stream.InterruptCancelQueued). "queued_notifications" means the CLI
	// accepts inbound queued_notification stream messages and drains them via
	// the ReadNotifications tool. "ask_user_question_unanswered_v1" means an
	// AskUserQuestion answer may mark a question skipped, replied in chat or
	// dismissed; this SDK answers AskUserQuestion with a tool result and
	// does not send that marker. "reload_plugins_refuse_if_busy_v1" means
	// reload_plugins honors ReloadPluginsOptions.RefuseIfBusy. Absent on
	// older CLIs.
	Capabilities []string `json:"capabilities,omitempty"`
	// ViewMode says whether the transcript is in focus view: "focus" means
	// the model is told the user sees only its final message per turn, so a
	// client may collapse each turn to the prompt and the final response.
	// Toggled by /focus. Published on Remote Control bridge inits and on the
	// per-turn init of headless stream-json runs; empty on hosts that don't
	// publish it and on older CLIs. Re-emitted inits carry the current value,
	// so the newest frame wins (sdk.d.ts v0.3.290 L5982).
	ViewMode ViewMode `json:"view_mode,omitempty"`
	// Effort is the effort level the session will send on its next request,
	// after env overrides, session state, org caps and model-support
	// downgrades — the same value get_settings reports as applied.effort.
	//
	// Three states, all distinguishable: an unset Effort (Present false)
	// means the host does not publish the field, or the CLI predates it, so
	// the applied effort is unknown. Present with a nil Level is an explicit
	// wire null, meaning no effort parameter will be sent at all — a model
	// without effort, CLAUDE_CODE_EFFORT_LEVEL=unset, or an internal numeric
	// budget. A non-nil Level is the level itself.
	//
	// Published on Remote Control bridge init frames (terminal- and
	// Desktop/VS Code-hosted sessions). Re-emitted inits carry the current
	// value, so the newest frame wins (sdk.d.ts v0.3.241 L4816).
	Effort NullableEffortLevel `json:"effort,omitzero"`
}

// ViewMode is the transcript view the init message reports.
type ViewMode string

const (
	// ViewModeFocus means the model is told the user sees only its final
	// message per turn.
	ViewModeFocus ViewMode = "focus"
	// ViewModeDefault is the ordinary transcript view.
	ViewModeDefault ViewMode = "default"
)

// NullableEffortLevel carries a wire field where an explicit JSON null means
// something other than "absent".
//
// The field must be tagged omitzero, not omitempty: encoding/json resolves a
// null into a nil pointer without ever calling UnmarshalJSON, so a pointer
// field cannot tell an explicit null apart from an absent key.
type NullableEffortLevel struct {
	// Present is false only when the key was absent from the wire.
	Present bool
	// Level is nil when the wire carried an explicit null.
	Level *EffortLevel
}

// MarshalJSON implements json.Marshaler.
func (e NullableEffortLevel) MarshalJSON() ([]byte, error) {
	if e.Level == nil {
		return []byte("null"), nil
	}
	return json.Marshal(*e.Level)
}

// UnmarshalJSON implements json.Unmarshaler.
func (e *NullableEffortLevel) UnmarshalJSON(data []byte) error {
	e.Present = true
	if string(data) == "null" {
		e.Level = nil
		return nil
	}
	var level EffortLevel
	if err := json.Unmarshal(data, &level); err != nil {
		return err
	}
	e.Level = &level
	return nil
}

// MessageType implements Message.
func (m SystemMessage) MessageType() string { return "system" }

// MCPServerInfo contains status information about an MCP server.
type MCPServerInfo struct {
	Name   string `json:"name"`   // Server name
	Status string `json:"status"` // Connection status
	// Source is where the server definition came from, the same values
	// McpServerStatus.Source carries. Empty on CLIs that predate the field,
	// which means unknown rather than "not an SDK server" (sdk.d.ts v0.3.278
	// L5599).
	Source MCPServerSource `json:"source,omitempty"`
}

// IsSDK reports whether the server is an in-process one this SDK host
// registered. Mirrors MCPServerProvenance.IsSDK.
func (i MCPServerInfo) IsSDK() bool {
	return i.Source == MCPServerSourceSDK
}

// SystemPlugin contains metadata for an installed Claude Code plugin.
type SystemPlugin struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Version is the version the plugin's plugin.json declares, verbatim.
	// It's plugin-author-controlled, so validate before trusting it. Empty
	// when the manifest declares none.
	Version string `json:"version,omitempty"`
}

// SystemPluginError is one plugin load-time error on the init message.
type SystemPluginError struct {
	// Plugin is name@marketplace, or the positional inline[N] / synced[N]
	// tag for a directory entry that failed before it had a name.
	Plugin string `json:"plugin"`
	// Type is a category from an open set (path-not-found, generic-error,
	// manifest-validation-error, dependency-unsatisfied, hook-load-failed,
	// ...); treat a value you don't recognize as a generic failure.
	Type string `json:"type"`
	// Message is display text.
	Message string `json:"message"`
	// Path is set only when a --plugin-dir, SDK plugins or synced directory
	// entry did not load at all: that entry's path resolved against the cwd,
	// which is how a host mounting several directories pairs the error with
	// its own entry.
	Path string `json:"path,omitempty"`
	// ManagedLock is set only when a managed-settings enabledPlugins entry
	// dropped this --plugin-dir, SDK plugins, skills-directory or synced
	// copy (sdk.d.ts v0.3.325 L6563).
	ManagedLock *PluginManagedLock `json:"managed_lock,omitempty"`
}

// PluginManagedLock is the managed-settings enabledPlugins entry that kept a
// directory copy of a plugin from loading. Neither value stops an install of
// the same name from another marketplace, which can load beside this row.
type PluginManagedLock struct {
	// PluginEnabled true means the entry turns that plugin on and Claude
	// Code does not accept this copy as it; false means the entry turns it
	// off and no directory copy of the name may load.
	PluginEnabled bool `json:"plugin_enabled"`
	// Name is the entry's plugin name as the entry spells it, which can
	// differ from the copy's (case, Unicode form, an earlier name of a
	// built-in). Like Plugin it is byte-exact: control and bidi characters
	// are kept and the length is unbounded, so clean and bound it before
	// display.
	Name string `json:"name"`
	// Marketplace is the entry's marketplace, byte-exact like Name. Empty
	// where the entry names no marketplace an install could come from.
	Marketplace string `json:"marketplace,omitempty"`
}

// PartialAssistantMessage represents a streaming partial message.
//
// These messages are only emitted when IncludePartialMessages is true in Options.
// They contain raw streaming events for real-time display.
type PartialAssistantMessage struct {
	Type  string          `json:"type"`  // Always "stream_event"
	Event json.RawMessage `json:"event"` // Raw streaming event
	// ParentToolUseID is the parent tool_use ID when the partial event is
	// nested inside a subagent invocation (Task tool); nil for top-level
	// streaming. The wire key is always present (string or null).
	ParentToolUseID *string `json:"parent_tool_use_id"`
	UUID            string  `json:"uuid"`       // Unique message ID
	SessionID       string  `json:"session_id"` // Session identifier

	// TTFTMs is the time-to-first-token for this turn in milliseconds.
	TTFTMs *int64 `json:"ttft_ms,omitempty"`

	// UserMessageUUID is the client uuid of the user message that triggered
	// this turn, so a consumer can bind the reply stream to the send it
	// answers without waiting for the result.
	//
	// It marks the turn's FIRST non-ping stream event only — the frame that
	// triggers the turn's initial ack. Every later stream event of the turn
	// leaves it empty, as do synthetic and scheduled turns, turns the caller
	// sent no uuid for, and older producers (sdk.d.ts v0.3.251 L4653).
	UserMessageUUID string `json:"user_message_uuid,omitempty"`
	// UserMessageUUIDs lists the client uuids of every user message whose
	// prompt this turn has consumed so far, in consumption order — every
	// member of a batch the host merged into this turn, not just the last one
	// that UserMessageUUID names. Always contains UserMessageUUID and holds at
	// most 64 entries. Present exactly when UserMessageUUID is, on the same
	// first non-ping stream event; absent from older producers, where you fall
	// back to the singular field (sdk.d.ts v0.3.263 L4843).
	UserMessageUUIDs []string `json:"user_message_uuids,omitempty"`

	// ResumeReason says why this frame's turn is the automatic re-run of a
	// turn a worker restart interrupted. It rides the same frames as
	// UserMessageUUID. Empty on every other turn and from older producers.
	// See the ResumeReason* constants (sdk.d.ts v0.3.270 L5111).
	ResumeReason string `json:"resume_reason,omitempty"`
}

// MessageType implements Message.
func (m PartialAssistantMessage) MessageType() string { return "stream_event" }

// CompactBoundaryMessage marks a context compaction boundary.
//
// This message is emitted when context compaction occurs, either manually
// or automatically when approaching context limits.
type CompactBoundaryMessage struct {
	Type            string          `json:"type"`             // Always "system"
	Subtype         string          `json:"subtype"`          // "compact_boundary"
	UUID            string          `json:"uuid"`             // Unique message ID
	SessionID       string          `json:"session_id"`       // Session identifier
	CompactMetadata CompactMetadata `json:"compact_metadata"` // Compaction details
}

// MessageType implements Message.
func (m CompactBoundaryMessage) MessageType() string { return "system" }

// HookOutcome describes the terminal status of a hook execution.
type HookOutcome string

const (
	HookOutcomeSuccess  HookOutcome = "success"
	HookOutcomeError    HookOutcome = "error"
	HookOutcomeCanceled HookOutcome = "cancelled" //nolint:misspell // upstream wire format spelling
)

// HookStartedMessage reports that a hook has started executing.
type HookStartedMessage struct {
	Type      string `json:"type"`       // Always "system"
	Subtype   string `json:"subtype"`    // "hook_started"
	HookID    string `json:"hook_id"`    // Hook invocation ID
	HookName  string `json:"hook_name"`  // Hook name
	HookEvent string `json:"hook_event"` // Hook event name
	UUID      string `json:"uuid"`       // Unique message ID
	SessionID string `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m HookStartedMessage) MessageType() string { return "system" }

// HookProgressMessage reports intermediate hook execution output.
type HookProgressMessage struct {
	Type      string `json:"type"`       // Always "system"
	Subtype   string `json:"subtype"`    // "hook_progress"
	HookID    string `json:"hook_id"`    // Hook invocation ID
	HookName  string `json:"hook_name"`  // Hook name
	HookEvent string `json:"hook_event"` // Hook event name
	Stdout    string `json:"stdout"`     // Standard output
	Stderr    string `json:"stderr"`     // Standard error
	Output    string `json:"output"`     // Combined output
	UUID      string `json:"uuid"`       // Unique message ID
	SessionID string `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m HookProgressMessage) MessageType() string { return "system" }

// HookResponseMessage reports terminal hook execution output.
type HookResponseMessage struct {
	Type      string      `json:"type"`                // Always "system"
	Subtype   string      `json:"subtype"`             // "hook_response"
	HookID    string      `json:"hook_id"`             // Hook invocation ID
	HookName  string      `json:"hook_name"`           // Hook name
	HookEvent string      `json:"hook_event"`          // Hook event name
	Output    string      `json:"output"`              // Combined output
	Stdout    string      `json:"stdout"`              // Standard output
	Stderr    string      `json:"stderr"`              // Standard error
	ExitCode  *int        `json:"exit_code,omitempty"` // Process exit code
	Outcome   HookOutcome `json:"outcome"`             // Terminal status
	UUID      string      `json:"uuid"`                // Unique message ID
	SessionID string      `json:"session_id"`          // Session identifier
}

// MessageType implements Message.
func (m HookResponseMessage) MessageType() string { return "system" }

// TaskUsage summarizes resource consumption for a task lifecycle event.
type TaskUsage struct {
	TotalTokens int `json:"total_tokens"`
	ToolUses    int `json:"tool_uses"`
	DurationMS  int `json:"duration_ms"`
}

// TaskNotificationStatus is the terminal status reported on task_notification.
type TaskNotificationStatus string

const (
	TaskNotificationStatusCompleted TaskNotificationStatus = "completed"
	TaskNotificationStatusFailed    TaskNotificationStatus = "failed"
	TaskNotificationStatusStopped   TaskNotificationStatus = "stopped"
)

// TaskEndReason is the machine-readable cause on TaskNotificationMessage.Reason,
// set only when a resumed process closed the task.
type TaskEndReason string

const (
	// TaskEndReasonWorkerRestart means the worker process restarted and the
	// resumed process found the task orphaned; it always accompanies
	// TaskNotificationStatusStopped.
	TaskEndReasonWorkerRestart TaskEndReason = "worker_restart"

	// TaskEndReasonUnfinishedAtResume means a resumed process found, in the
	// transcript, a task with no record of its end, and closed it with
	// TaskNotificationStatusStopped or TaskNotificationStatusFailed. The
	// task may have stopped earlier with no record. Claude Code starts no
	// turn for it (sdk.d.ts v0.3.337 L7012).
	TaskEndReasonUnfinishedAtResume TaskEndReason = "unfinished_at_resume"
)

// TaskRunStatus is the running status carried in TaskUpdatePatch.Status.
//
// Distinct from TaskNotificationStatus: the notification set is a subset oriented
// around terminal outcomes; this enum covers the full run lifecycle.
type TaskRunStatus string

const (
	TaskRunStatusPending   TaskRunStatus = "pending"
	TaskRunStatusRunning   TaskRunStatus = "running"
	TaskRunStatusCompleted TaskRunStatus = "completed"
	TaskRunStatusFailed    TaskRunStatus = "failed"
	TaskRunStatusKilled    TaskRunStatus = "killed"
	TaskRunStatusPaused    TaskRunStatus = "paused"
)

// TaskStartedMessage reports that a task has started executing.
type TaskStartedMessage struct {
	Type    string `json:"type"`    // Always "system"
	Subtype string `json:"subtype"` // "task_started"
	TaskID  string `json:"task_id"` // Task identifier
	// RunID identifies one run of the task: equal on every task_* event,
	// background_tasks_changed entry and saved notification
	// (MessageOrigin.RunID) of that run. A resumed task keeps its TaskID and
	// gets a new RunID. The run ids of one task sort, by plain string
	// comparison, in the order the runs opened, so a frame naming a run that
	// sorts before the one a reader shows is late. Nothing else about the
	// format is promised. Empty for a task this process did not register and
	// on CLIs that predate the field (sdk.d.ts v0.3.296 L6129).
	RunID        string `json:"run_id,omitempty"`
	ToolUseID    string `json:"tool_use_id,omitempty"`   // Related tool use ID
	Description  string `json:"description"`             // Task description
	SubagentType string `json:"subagent_type,omitempty"` // Subagent type for Task tool subagents
	TaskType     string `json:"task_type,omitempty"`     // Task type
	WorkflowName string `json:"workflow_name,omitempty"` // Workflow script metadata name
	// Prompt is the text describing what this run was asked. Empty on a
	// subagent run Claude Code resumed with text of its own (such as a
	// background task's notice): keep the prompt an earlier task_started
	// gave. On a run continuing an interrupted turn it is the task's
	// description (sdk.d.ts v0.3.330 L6824).
	Prompt string `json:"prompt,omitempty"`
	// SkipTranscript asks consumers to hide this task from the inline
	// transcript; it may still appear in a tasks panel. See Ambient, which
	// covers every SkipTranscript task and more.
	SkipTranscript *bool `json:"skip_transcript,omitempty"`
	// Ambient marks a housekeeping task the CLI does not surface as user
	// work — every SkipTranscript task, plus auto-started live-update
	// watchers. Hosts should leave these out of activity indicators.
	//
	// It is the broader of the two markers and they are not
	// interchangeable: SkipTranscript asks a consumer to hide the task from
	// the inline transcript while still listing it in a tasks panel, whereas
	// Ambient says it is not user work at all. Nil on CLIs that predate the
	// field (sdk.d.ts v0.3.251 L5088).
	Ambient *bool `json:"ambient,omitempty"`
	// IsBackgrounded reports whether the task was registered in the
	// background (true) or in the foreground with the spawning tool call
	// blocking on it (false). A resumed subagent is usually registered in
	// the background (always, before v0.3.358). A later move to the background does not restate this field
	// — it arrives as TaskUpdatePatch.IsBackgrounded on a task_updated
	// message. Set for local_agent and local_bash tasks; nil elsewhere and on
	// CLIs that predate the field (sdk.d.ts v0.3.241 L4883).
	IsBackgrounded *bool `json:"is_backgrounded,omitempty"`
	// SpawnDepth is the nesting depth of a spawned subagent (local_agent)
	// task: 1 for a top-level spawn, N+1 when spawned from inside a depth-N
	// agent. Not set on other task types (sdk.d.ts v0.3.241 L4887).
	SpawnDepth *int `json:"spawn_depth,omitempty"`
	// ParentTaskID is the task_id of the subagent (local_agent) task whose
	// agent launched this subagent, shell, monitor or workflow task. Empty
	// when the launcher is the main thread, has no task_id of its own (a
	// teammate, an agent inside a workflow), or is no longer tracked. A
	// resumed subagent keeps its original parent. The parent may be a
	// foreground or already-ended task, so treat an unknown id as no parent
	// (sdk.d.ts v0.3.296 L6148).
	ParentTaskID string `json:"parent_task_id,omitempty"`
	UUID         string `json:"uuid"`       // Unique message ID
	SessionID    string `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m TaskStartedMessage) MessageType() string { return "system" }

// TaskProgressMessage reports intermediate task progress and usage.
type TaskProgressMessage struct {
	Type    string `json:"type"`    // Always "system"
	Subtype string `json:"subtype"` // "task_progress"
	TaskID  string `json:"task_id"` // Task identifier
	// RunID identifies one run of the task; see TaskStartedMessage.RunID
	// (sdk.d.ts v0.3.296 L6100).
	RunID        string    `json:"run_id,omitempty"`
	ToolUseID    string    `json:"tool_use_id,omitempty"`    // Related tool use ID
	Description  string    `json:"description"`              // Task description
	SubagentType string    `json:"subagent_type,omitempty"`  // Subagent type for Task tool subagents
	Usage        TaskUsage `json:"usage"`                    // Resource consumption
	LastToolName string    `json:"last_tool_name,omitempty"` // Last tool used by task
	Summary      string    `json:"summary,omitempty"`        // Task progress summary
	UUID         string    `json:"uuid"`                     // Unique message ID
	SessionID    string    `json:"session_id"`               // Session identifier
}

// MessageType implements Message.
func (m TaskProgressMessage) MessageType() string { return "system" }

// TaskUpdatePatch is the wire-safe subset of TaskState fields delivered with task_updated.
//
// All fields are optional: senders include only what changed.
type TaskUpdatePatch struct {
	Status         TaskRunStatus `json:"status,omitempty"`
	Description    string        `json:"description,omitempty"`
	EndTime        *int64        `json:"end_time,omitempty"`
	TotalPausedMS  *int64        `json:"total_paused_ms,omitempty"`
	Error          string        `json:"error,omitempty"`
	IsBackgrounded *bool         `json:"is_backgrounded,omitempty"`
}

// TaskUpdatedMessage reports changes to task state.
type TaskUpdatedMessage struct {
	Type    string `json:"type"`    // Always "system"
	Subtype string `json:"subtype"` // "task_updated"
	TaskID  string `json:"task_id"` // Task identifier
	// RunID identifies one run of the task; see TaskStartedMessage.RunID
	// (sdk.d.ts v0.3.296 L6174).
	RunID     string          `json:"run_id,omitempty"`
	Patch     TaskUpdatePatch `json:"patch"`      // Updated task fields
	UUID      string          `json:"uuid"`       // Unique message ID
	SessionID string          `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m TaskUpdatedMessage) MessageType() string { return "system" }

// TaskNotificationMessage reports terminal task output.
type TaskNotificationMessage struct {
	Type    string `json:"type"`    // Always "system"
	Subtype string `json:"subtype"` // "task_notification"
	TaskID  string `json:"task_id"` // Task identifier
	// RunID identifies one run of the task; see TaskStartedMessage.RunID
	// (sdk.d.ts v0.3.296 L6064).
	RunID     string                 `json:"run_id,omitempty"`
	ToolUseID string                 `json:"tool_use_id,omitempty"` // Related tool use ID
	Status    TaskNotificationStatus `json:"status"`                // Terminal status
	// Reason is a machine-readable cause, set only when a resumed process
	// closed the task; see the TaskEndReason constants. Absent otherwise and
	// on CLIs that predate the field (sdk.d.ts v0.3.337 L7012).
	Reason TaskEndReason `json:"reason,omitempty"`
	// TaskType is the task's type, as on TaskStartedMessage. Set only with
	// TaskEndReasonUnfinishedAtResume, where this process sent no
	// task_started: "local_agent" or "local_workflow". Absent for a shell
	// command or a Monitor (sdk.d.ts v0.3.337 L7018).
	TaskType   string     `json:"task_type,omitempty"`
	OutputFile string     `json:"output_file"`     // Output file path
	Summary    string     `json:"summary"`         // Task summary
	Usage      *TaskUsage `json:"usage,omitempty"` // Resource consumption
	// DurationMS is how long a shell task's command ran, from its launch
	// (foreground time included) until it exited or Claude Code stopped it.
	// It can leave out time the computer slept. Nil on other task types,
	// for a command that could not start, that another process started or
	// that runs on another machine, and on CLIs that predate it (sdk.d.ts
	// v0.3.337 L7034).
	DurationMS *int64 `json:"duration_ms,omitempty"`
	// ResourceLinks carries the resource_link content blocks of a
	// backgrounded MCP task's final result — the files it returned by
	// reference. A backgrounded task's tool_result is placeholder text and
	// its real result arrives here, so this is where a host learns which
	// files the call produced; join to the originating call via ToolUseID.
	//
	// Same caps as the inline tool result: at most 50 links, 64 KiB
	// serialized. Absent when the result had none or the task is not an
	// mcp_task, and never populated from the server's _meta (sdk.d.ts
	// v0.3.263 L5225).
	ResourceLinks []SDKMcpResourceLink `json:"resource_links,omitempty"`
	// SkipTranscript asks consumers to hide this task from the inline
	// transcript; it may still appear in a tasks panel. See Ambient, which
	// covers every SkipTranscript task and more.
	SkipTranscript *bool `json:"skip_transcript,omitempty"`
	// Ambient marks a housekeeping task the CLI does not surface as user
	// work — every SkipTranscript task, plus auto-started live-update
	// watchers. Hosts should leave these out of activity indicators.
	//
	// It is the broader of the two markers and they are not
	// interchangeable: SkipTranscript asks a consumer to hide the task from
	// the inline transcript while still listing it in a tasks panel, whereas
	// Ambient says it is not user work at all. Nil on CLIs that predate the
	// field (sdk.d.ts v0.3.251 L5088).
	Ambient   *bool  `json:"ambient,omitempty"`
	UUID      string `json:"uuid"`       // Unique message ID
	SessionID string `json:"session_id"` // Session identifier
}

// SDKMcpResourceLink is a file an MCP tool returned by reference rather than
// inline — the resource_link content block shape. Size is a pointer so a link
// that reports a zero-byte file is distinguishable from one that omits the
// field (sdk.d.ts v0.3.263 L4629).
type SDKMcpResourceLink struct {
	URI         string                 `json:"uri"`
	Name        string                 `json:"name"`
	Title       string                 `json:"title,omitempty"`
	Description string                 `json:"description,omitempty"`
	MimeType    string                 `json:"mimeType,omitempty"`
	Size        *int                   `json:"size,omitempty"`
	Annotations map[string]interface{} `json:"annotations,omitempty"`
}

// MessageType implements Message.
func (m TaskNotificationMessage) MessageType() string { return "system" }

// Misc system subtype messages.

// APIRetryError is the retryable assistant-message error category.
type APIRetryError string

const (
	APIRetryErrorAuthenticationFailed APIRetryError = "authentication_failed"
	APIRetryErrorBillingError         APIRetryError = "billing_error"
	APIRetryErrorRateLimit            APIRetryError = "rate_limit"
	APIRetryErrorInvalidRequest       APIRetryError = "invalid_request"
	APIRetryErrorServerError          APIRetryError = "server_error"
	APIRetryErrorUnknown              APIRetryError = "unknown"
	APIRetryErrorMaxOutputTokens      APIRetryError = "max_output_tokens"
)

// APIRetryMessage reports that a failed API request will be retried.
type APIRetryMessage struct {
	Type         string        `json:"type"`           // Always "system"
	Subtype      string        `json:"subtype"`        // "api_retry"
	Attempt      int           `json:"attempt"`        // Current retry attempt
	MaxRetries   int           `json:"max_retries"`    // Maximum retry attempts
	RetryDelayMS int           `json:"retry_delay_ms"` // Delay before retry
	ErrorStatus  *int          `json:"error_status"`   // HTTP status, nil represents JSON null (connection errors)
	Error        APIRetryError `json:"error"`          // Retryable error category
	// NoResponse is set only when the API sent no response headers inside the
	// first-byte window (CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS). Its presence
	// changes how MaxRetries reads: for this cause MaxRetries is a cap of its
	// own — normally one retry — rather than the session's retry budget, so a
	// consumer tracking attempts against a budget must not mix the two
	// (sdk.d.ts v0.3.263 L3307).
	NoResponse *APIRetryNoResponse `json:"no_response,omitempty"`
	// UsageLimit is set only while the retry waits for the account's usage
	// limit to reset. One wait lasts at most six hours, so a retry can come
	// before ResetsAt and be refused again (sdk.d.ts v0.3.353 L4275).
	UsageLimit *APIRetryUsageLimit `json:"usage_limit,omitempty"`
	UUID       string              `json:"uuid"`       // Unique message ID
	SessionID  string              `json:"session_id"` // Session identifier
}

// APIRetryUsageLimit names the usage limit an APIRetryMessage waits on.
type APIRetryUsageLimit struct {
	// RateLimitType is which limit, from the RateLimitType values; a newer
	// CLI may send others. Empty when the API didn't name one.
	RateLimitType RateLimitType `json:"rate_limit_type,omitempty"`
	// ResetsAt is when the limit resets, in unix seconds.
	ResetsAt int64 `json:"resets_at"`
}

// APIRetryNoResponse reports how long a first-byte timeout waited and how long
// its retry will wait. Carried by APIRetryMessage only for that cause.
type APIRetryNoResponse struct {
	WaitedMs    int64 `json:"waited_ms"`     // How long the failed attempt waited for headers
	RetryWaitMs int64 `json:"retry_wait_ms"` // How long the retry will wait for them
}

// MessageType implements Message.
func (m APIRetryMessage) MessageType() string { return "system" }

// ModelRefusalFallbackScope says how far a refusal fallback reached.
type ModelRefusalFallbackScope string

const (
	// ModelRefusalFallbackScopeSession means the main thread fell back and the
	// session model is swapped for good.
	ModelRefusalFallbackScopeSession ModelRefusalFallbackScope = "session"
	// ModelRefusalFallbackScopeLocal means a subagent, side question (/btw), or
	// background fork fell back: only that response came from the fallback
	// model and the session model is unchanged.
	ModelRefusalFallbackScopeLocal ModelRefusalFallbackScope = "local"
)

// ModelRefusalFallbackMessage is emitted when the primary model ends the stream
// with stop_reason "refusal" and the turn is retried once on a fallback model
// (Direction "retry"). Scope says whether the swap outlives the turn. "revert"
// and "sticky" are retained in the Direction enum for SDK-consumer compat and
// are no longer emitted.
type ModelRefusalFallbackMessage struct {
	Type      string `json:"type"`      // Always "system"
	Subtype   string `json:"subtype"`   // "model_refusal_fallback"
	Trigger   string `json:"trigger"`   // Always "refusal"
	Direction string `json:"direction"` // "retry" | "revert" | "sticky"

	// Scope distinguishes a session-wide swap from a one-off local fallback.
	// Absent from older CLIs, which only ever emitted the session-wide form —
	// treat empty as ModelRefusalFallbackScopeSession (sdk.d.ts v0.3.226
	// L4265).
	Scope ModelRefusalFallbackScope `json:"scope,omitempty"`

	OriginalModel string  `json:"original_model"` // Model that refused
	FallbackModel string  `json:"fallback_model"` // Model the turn retried on
	RequestID     *string `json:"request_id"`     // Upstream request id; nil for JSON null

	// APIRefusalCategory is the refusal category ("cyber", "bio", …):
	// stop_details.category from the refused API response (client lane), or
	// the fallback block's server-gated trigger.category (server lane). Open
	// string — new categories ship on the wire ahead of schema updates. nil
	// when neither source carried a category (normal, not an error) or when
	// emitted by an older CLI.
	APIRefusalCategory *string `json:"api_refusal_category,omitempty"`

	// APIRefusalExplanation is stop_details.explanation from the refused API
	// response (client lane only — the server-lane trigger carries no
	// explanation). Unstable human prose — display only, never parse. nil when
	// the response carried none, always nil on server-lane banners, and under
	// the same older-CLI rule as APIRefusalCategory.
	APIRefusalExplanation *string `json:"api_refusal_explanation,omitempty"`

	// RetractedMessageUUIDs lists wire UUIDs of the messages this fallback
	// retracted — the refused partial as the consumer received it plus any
	// tombstoned tool_results. Emitted AFTER the retraction: a resolution-time
	// eviction signal. Idempotent; unknown/already-removed UUIDs are a no-op.
	// Absent when emitted by an older CLI.
	RetractedMessageUUIDs []string `json:"retracted_message_uuids,omitempty"`

	// RefusedUserMessageUUID is the UUID of the user message the refused
	// request was for — the rewind target and composer prefill for
	// edit-and-retry. nil when the refused turn was not human-authored (e.g. a
	// background task notification or auto-continuation) or cannot be
	// identified; absent from older CLIs.
	RefusedUserMessageUUID *string `json:"refused_user_message_uuid,omitempty"`

	Content   string `json:"content"`    // Human-readable fallback notice
	UUID      string `json:"uuid"`       // Unique message ID
	SessionID string `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m ModelRefusalFallbackMessage) MessageType() string { return "system" }

// ModelRefusalNoFallbackMessage is emitted when the model ends the stream with
// stop_reason "refusal" and no fallback model is configured, so the turn ends
// as an error. It is the structured counterpart to detecting stop_reason
// "refusal" on the assistant error frame. Not emitted when a fallback existed
// but was declined or gate-failed — ModelRefusalFallbackMessage covers the
// retry case. Absent from older CLIs.
type ModelRefusalNoFallbackMessage struct {
	Type          string  `json:"type"`           // Always "system"
	Subtype       string  `json:"subtype"`        // "model_refusal_no_fallback"
	OriginalModel string  `json:"original_model"` // Model that refused
	RequestID     *string `json:"request_id"`     // Upstream request id; nil for JSON null

	// APIRefusalCategory is the refusal category ("cyber", "bio", …). Open
	// string — new categories ship on the wire ahead of schema updates. nil
	// when none was carried or when emitted by an older CLI.
	APIRefusalCategory *string `json:"api_refusal_category,omitempty"`

	// APIRefusalExplanation is the refusal explanation. Unstable human prose —
	// display only, never parse. nil when none was carried or on older CLIs.
	APIRefusalExplanation *string `json:"api_refusal_explanation,omitempty"`

	// RefusedUserMessageUUID is the UUID of the user message the refused
	// request was for — the rewind target and composer prefill for
	// edit-and-retry. nil when the refused turn was not human-authored or
	// cannot be identified; absent from older CLIs.
	RefusedUserMessageUUID *string `json:"refused_user_message_uuid,omitempty"`

	Content   string `json:"content"`    // Human-readable refusal notice
	UUID      string `json:"uuid"`       // Unique message ID
	SessionID string `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m ModelRefusalNoFallbackMessage) MessageType() string { return "system" }

// ElicitationCompleteMessage reports completion of a URL-mode MCP elicitation.
type ElicitationCompleteMessage struct {
	Type          string `json:"type"`            // Always "system"
	Subtype       string `json:"subtype"`         // "elicitation_complete"
	MCPServerName string `json:"mcp_server_name"` // MCP server name
	ElicitationID string `json:"elicitation_id"`  // Elicitation identifier
	UUID          string `json:"uuid"`            // Unique message ID
	SessionID     string `json:"session_id"`      // Session identifier
}

// MessageType implements Message.
func (m ElicitationCompleteMessage) MessageType() string { return "system" }

// FilesPersistedSuccess describes a successfully persisted file.
type FilesPersistedSuccess struct {
	Filename string `json:"filename"`
	FileID   string `json:"file_id"`
}

// FilesPersistedFailure describes a file that failed to persist.
type FilesPersistedFailure struct {
	Filename string `json:"filename"`
	Error    string `json:"error"`
}

// FilesPersistedEvent reports persisted files and per-file failures.
type FilesPersistedEvent struct {
	Type        string                  `json:"type"`         // Always "system"
	Subtype     string                  `json:"subtype"`      // "files_persisted"
	Files       []FilesPersistedSuccess `json:"files"`        // Persisted files
	Failed      []FilesPersistedFailure `json:"failed"`       // Failed files
	ProcessedAt string                  `json:"processed_at"` // Processing timestamp
	UUID        string                  `json:"uuid"`         // Unique message ID
	SessionID   string                  `json:"session_id"`   // Session identifier
}

// MessageType implements Message.
func (m FilesPersistedEvent) MessageType() string { return "system" }

// LocalCommandOutputMessage reports output from a local slash command.
type LocalCommandOutputMessage struct {
	Type      string `json:"type"`       // Always "system"
	Subtype   string `json:"subtype"`    // "local_command_output"
	Content   string `json:"content"`    // Command output
	UUID      string `json:"uuid"`       // Unique message ID
	SessionID string `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m LocalCommandOutputMessage) MessageType() string { return "system" }

// MemoryRecallMode describes how memories were surfaced.
type MemoryRecallMode string

const (
	MemoryRecallModeSelect     MemoryRecallMode = "select"
	MemoryRecallModeSynthesize MemoryRecallMode = "synthesize"
)

// MemoryScope identifies the source scope for a recalled memory.
type MemoryScope string

const (
	MemoryScopePersonal     MemoryScope = "personal"
	MemoryScopeTeam         MemoryScope = "team"
	MemoryScopeOrganization MemoryScope = "organization"
)

// MemoryRecallEntry describes one recalled memory or synthesis.
type MemoryRecallEntry struct {
	// Path is the absolute path to the memory file, a synthesis sentinel
	// of the form "<synthesis:DIR>" when mode is "synthesize", or an
	// https URL when scope is "organization".
	Path string `json:"path"`

	// Scope identifies the source of the memory.
	Scope MemoryScope `json:"scope"`

	// Content is the surfaced memory body. Always present for
	// "synthesize" mode and for "organization" scope (neither has an
	// on-disk path to lazy-load from); absent for file-backed "select"
	// entries.
	Content string `json:"content,omitempty"`
}

// MemoryRecallMessage reports memories surfaced into the current turn.
type MemoryRecallMessage struct {
	Type      string              `json:"type"`       // Always "system"
	Subtype   string              `json:"subtype"`    // "memory_recall"
	Mode      MemoryRecallMode    `json:"mode"`       // Recall mode
	Memories  []MemoryRecallEntry `json:"memories"`   // Recalled memories
	UUID      string              `json:"uuid"`       // Unique message ID
	SessionID string              `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m MemoryRecallMessage) MessageType() string { return "system" }

// MirrorErrorKey identifies the transcript mirror batch that failed.
type MirrorErrorKey struct {
	ProjectKey string `json:"projectKey"`
	SessionID  string `json:"sessionId"`
	Subpath    string `json:"subpath,omitempty"`
}

// MirrorErrorMessage reports a transcript mirror append failure.
type MirrorErrorMessage struct {
	Type      string         `json:"type"`       // Always "system"
	Subtype   string         `json:"subtype"`    // "mirror_error"
	Error     string         `json:"error"`      // Error text
	Key       MirrorErrorKey `json:"key"`        // Mirror batch key
	UUID      string         `json:"uuid"`       // Unique message ID
	SessionID string         `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m MirrorErrorMessage) MessageType() string { return "system" }

// NotificationPriority is the display urgency for a loop-side notification.
type NotificationPriority string

const (
	NotificationPriorityLow       NotificationPriority = "low"
	NotificationPriorityMedium    NotificationPriority = "medium"
	NotificationPriorityHigh      NotificationPriority = "high"
	NotificationPriorityImmediate NotificationPriority = "immediate"
)

// NotificationMessage reports a loop-side text notification.
type NotificationMessage struct {
	Type      string               `json:"type"`                 // Always "system"
	Subtype   string               `json:"subtype"`              // "notification"
	Key       string               `json:"key"`                  // Notification key
	Text      string               `json:"text"`                 // Notification text
	Priority  NotificationPriority `json:"priority"`             // Display urgency
	Color     string               `json:"color,omitempty"`      // Optional display color
	TimeoutMS *int                 `json:"timeout_ms,omitempty"` // Optional timeout
	UUID      string               `json:"uuid"`                 // Unique message ID
	SessionID string               `json:"session_id"`           // Session identifier
}

// MessageType implements Message.
func (m NotificationMessage) MessageType() string { return "system" }

// PermissionDeniedMessage reports a tool call denied by the permission
// machinery. The SDK emits it for every denial path (mode, rule,
// classifier, async-agent) so consumers can observe denials without
// parsing the rejection text out of the assistant turn.
type PermissionDeniedMessage struct {
	Type               string `json:"type"`                           // Always "system"
	Subtype            string `json:"subtype"`                        // "permission_denied"
	ToolName           string `json:"tool_name"`                      // Denied tool name
	ToolUseID          string `json:"tool_use_id"`                    // Denied tool_use_id
	AgentID            string `json:"agent_id,omitempty"`             // Subagent ID when denial originated in a subagent
	DecisionReasonType string `json:"decision_reason_type,omitempty"` // Discriminator from PermissionDecisionReason (e.g. "classifier", "asyncAgent", "mode", "rule")
	DecisionReason     string `json:"decision_reason,omitempty"`      // Human-readable reason from the deciding component
	Message            string `json:"message"`                        // Rejection message returned to the model in tool_result
	UUID               string `json:"uuid"`                           // Unique message ID
	SessionID          string `json:"session_id"`                     // Session identifier
}

// MessageType implements Message.
func (m PermissionDeniedMessage) MessageType() string { return "system" }

// PluginInstallStatus is the plugin installation progress state.
type PluginInstallStatus string

const (
	PluginInstallStatusStarted   PluginInstallStatus = "started"
	PluginInstallStatusInstalled PluginInstallStatus = "installed"
	PluginInstallStatusFailed    PluginInstallStatus = "failed"
	PluginInstallStatusCompleted PluginInstallStatus = "completed"
)

// PluginInstallMessage reports headless plugin installation progress.
type PluginInstallMessage struct {
	Type      string              `json:"type"`            // Always "system"
	Subtype   string              `json:"subtype"`         // "plugin_install"
	Status    PluginInstallStatus `json:"status"`          // Installation status
	Name      string              `json:"name,omitempty"`  // Marketplace or plugin name
	Error     string              `json:"error,omitempty"` // Failure text
	UUID      string              `json:"uuid"`            // Unique message ID
	SessionID string              `json:"session_id"`      // Session identifier
}

// MessageType implements Message.
func (m PluginInstallMessage) MessageType() string { return "system" }

// CommandsChangedMessage reports a full slash-command list replacement from
// sdk.d.ts L2683-L2696. Clients should replace cached command lists with this
// payload because the supportedCommands() snapshot only reflects initialize-time
// commands and does not include mid-session discoveries.
type CommandsChangedMessage struct {
	Type      string         `json:"type"`       // Always "system"
	Subtype   string         `json:"subtype"`    // "commands_changed"
	Commands  []SlashCommand `json:"commands"`   // Full replacement slash-command list
	UUID      string         `json:"uuid"`       // Unique message ID
	SessionID string         `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m CommandsChangedMessage) MessageType() string { return "system" }

// SessionState is the current session run state.
type SessionState string

const (
	SessionStateIdle           SessionState = "idle"
	SessionStateRunning        SessionState = "running"
	SessionStateRequiresAction SessionState = "requires_action"
)

// SessionStateChangedMessage reports authoritative turn-over state changes.
type SessionStateChangedMessage struct {
	Type      string       `json:"type"`       // Always "system"
	Subtype   string       `json:"subtype"`    // "session_state_changed"
	State     SessionState `json:"state"`      // Session state
	UUID      string       `json:"uuid"`       // Unique message ID
	SessionID string       `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m SessionStateChangedMessage) MessageType() string { return "system" }

// ThinkingTokensMessage reports live thinking-token estimates from
// sdk.d.ts L3795-L3807. These values are approximate progress during
// redacted thinking, not authoritative billed output_tokens.
type ThinkingTokensMessage struct {
	Type                 string `json:"type"`                   // Always "system"
	Subtype              string `json:"subtype"`                // "thinking_tokens"
	EstimatedTokens      int64  `json:"estimated_tokens"`       // Running total for the thinking block
	EstimatedTokensDelta int64  `json:"estimated_tokens_delta"` // Increment carried by this frame
	// UserMessageUUID is the client uuid of the user message that triggered
	// this turn, stamped on every thinking_tokens frame of a headless turn so
	// a consumer can attribute thinking progress to its send before any reply
	// frame arrives. Absent on synthetic and scheduled (meta) turns, on turns
	// the caller sent no uuid for, on Remote Control (interactive terminal)
	// sessions, and from older producers (sdk.d.ts v0.3.263 L5327).
	UserMessageUUID string `json:"user_message_uuid,omitempty"`
	UUID            string `json:"uuid"`       // Unique message ID
	SessionID       string `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m ThinkingTokensMessage) MessageType() string { return "system" }

// ControlRequestProgressStatus discriminates a ControlRequestProgressMessage.
type ControlRequestProgressStatus string

const (
	// ControlRequestProgressStarted means the worker accepted the request and
	// launched the work.
	ControlRequestProgressStarted ControlRequestProgressStatus = "started"
	// ControlRequestProgressAPIRetry carries the retry counters (same as
	// APIRetryMessage) and is present only for this status.
	ControlRequestProgressAPIRetry ControlRequestProgressStatus = "api_retry"
)

// ControlRequestProgressMessage reports progress for a long-running
// client-originated control_request (currently only side_question), correlated
// by RequestID. The retry counters are populated only when Status is
// ControlRequestProgressAPIRetry.
type ControlRequestProgressMessage struct {
	Type         string                       `json:"type"`                     // Always "system"
	Subtype      string                       `json:"subtype"`                  // "control_request_progress"
	RequestID    string                       `json:"request_id"`               // The in-flight control_request this progress belongs to
	Status       ControlRequestProgressStatus `json:"status"`                   // "started" or "api_retry"
	Attempt      *int                         `json:"attempt,omitempty"`        // Retry attempt (api_retry only)
	MaxRetries   *int                         `json:"max_retries,omitempty"`    // Max retries (api_retry only)
	RetryDelayMs *int                         `json:"retry_delay_ms,omitempty"` // Delay before the retry in ms (api_retry only)
	ErrorStatus  *int                         `json:"error_status,omitempty"`   // HTTP status; nil for connection errors with no response
	UUID         string                       `json:"uuid"`                     // Unique message ID
	SessionID    string                       `json:"session_id"`               // Session identifier
}

// MessageType implements Message.
func (m ControlRequestProgressMessage) MessageType() string { return "system" }

// BackgroundTasksChangedMessage carries the full set of live background tasks,
// emitted whenever membership changes (start, completion, kill, a foreground
// agent being backgrounded) or an entry's ambient flag or parent_task_id
// changes. REPLACE semantics: swap the tracked set for Tasks
// on each message. It is a level signal, not an edge, and is per-process — reset
// the set to empty whenever the CLI process restarts.
type BackgroundTasksChangedMessage struct {
	Type      string           `json:"type"`       // Always "system"
	Subtype   string           `json:"subtype"`    // "background_tasks_changed"
	Tasks     []BackgroundTask `json:"tasks"`      // Every live background task after the change
	UUID      string           `json:"uuid"`       // Unique message ID
	SessionID string           `json:"session_id"` // Session identifier
}

// BackgroundTask identifies one live background task in a
// BackgroundTasksChangedMessage.
type BackgroundTask struct {
	TaskID string `json:"task_id"`
	// RunID identifies the run of the task this entry describes; see
	// TaskStartedMessage.RunID (sdk.d.ts v0.3.296 L3742).
	RunID    string `json:"run_id,omitempty"`
	TaskType string `json:"task_type"`
	// SubagentType is the agent type of a local_agent task, such as
	// "general-purpose" or a custom agent's name; "main-session" for a
	// backgrounded main session. Empty on other tasks (sdk.d.ts v0.3.296
	// L3746).
	SubagentType string `json:"subagent_type,omitempty"`
	Description  string `json:"description"`
	// ParentTaskID is the launching subagent's task_id; see
	// TaskStartedMessage.ParentTaskID. A change to it re-emits the level
	// (sdk.d.ts v0.3.296 L3752).
	ParentTaskID string `json:"parent_task_id,omitempty"`

	// Ambient marks a housekeeping task the CLI does not surface as user
	// work — every skip_transcript task, plus auto-started live-update
	// watchers. Hosts should leave these out of activity indicators. Nil on
	// CLIs that predate the field (sdk.d.ts v0.3.251 L3283).
	Ambient *bool `json:"ambient,omitempty"`
}

// MessageType implements Message.
func (m BackgroundTasksChangedMessage) MessageType() string { return "system" }

// WorkerShuttingDownMessage is emitted by the bridge on an opt-in graceful
// worker teardown (only when the teardown caller supplied a reason), before the
// heartbeat stops, so remote clients can show why the worker went away instead
// of waiting for a heartbeat timeout.
//
// Absence is NOT a dead-host signal: handoffs (/update, /teleport, respawn),
// auto-disable, mode transitions, and internal fatal-error paths emit nothing
// by design, and a dead host (battery, OOM, kill -9) never reaches teardown.
// This event also lands in the durable per-session event stream, so a resumed
// session may carry historical instances mid-stream — treat it as a live-tail
// signal only (honored when no further activity follows), never as a one-shot
// session-lifetime fact.
type WorkerShuttingDownMessage struct {
	Type      string `json:"type"`       // Always "system"
	Subtype   string `json:"subtype"`    // "worker_shutting_down"
	Reason    string `json:"reason"`     // Short snake_case host reason, e.g. "host_exit"
	UUID      string `json:"uuid"`       // Unique message ID
	SessionID string `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m WorkerShuttingDownMessage) MessageType() string { return "system" }

// SessionWritesLostErrorCode says why SessionWritesLostMessage writes failed.
// The set is open: more codes may be added.
type SessionWritesLostErrorCode string

const (
	// SessionWritesLostENOSPC means the disk was full.
	SessionWritesLostENOSPC SessionWritesLostErrorCode = "ENOSPC"

	// SessionWritesLostEDQUOT means the disk quota was used up.
	SessionWritesLostEDQUOT SessionWritesLostErrorCode = "EDQUOT"
)

// SessionWritesLostKind names what SessionWritesLostMessage says was not
// saved. The set is open: more values may be added.
type SessionWritesLostKind string

const (
	// SessionWritesLostTranscript means lines of a session transcript were
	// lost, so resuming a session in TranscriptSessionIDs may miss part of
	// its conversation.
	SessionWritesLostTranscript SessionWritesLostKind = "transcript"

	// SessionWritesLostGlobalConfig means changes this run made to
	// ~/.claude.json were lost.
	SessionWritesLostGlobalConfig SessionWritesLostKind = "global_config"
)

// SessionWritesLostMessage reports that the CLI could not save transcript
// lines, ~/.claude.json changes, or both, because the disk was full or over
// quota. It is sent at most once, as the CLI exits with status 0, after the
// last result if there was one, so a consumer that stops reading at the
// ResultMessage never sees it. A run that exits 1 reports the loss on stderr
// only, though CLI 2.1.317 and some later releases sent this message there
// too, so it can follow an error result. Never sent under --sdk-url or a
// Claude Desktop entrypoint. The results already received stand; this is
// safe to ignore (sdk.d.ts v0.3.319 L6272).
type SessionWritesLostMessage struct {
	Type    string `json:"type"`    // Always "system"
	Subtype string `json:"subtype"` // "session_writes_lost"

	// ErrorCode says why the writes failed. When both kinds were lost for
	// different reasons, it is the transcript's.
	ErrorCode SessionWritesLostErrorCode `json:"error_code"`

	// Lost says what was not saved. Never empty.
	Lost []SessionWritesLostKind `json:"lost"`

	// TranscriptSessionIDs lists the sessions whose transcripts lost lines,
	// in the order each first lost one. Present only when Lost has
	// SessionWritesLostTranscript. Usually SessionID alone, but after a new
	// session started (as /clear does) it lists the earlier one, and lists
	// SessionID only if that session lost lines too.
	TranscriptSessionIDs []string `json:"transcript_session_ids,omitempty"`

	UUID      string `json:"uuid"`       // Unique message ID
	SessionID string `json:"session_id"` // Session the CLI is in
}

// MessageType implements Message.
func (m SessionWritesLostMessage) MessageType() string { return "system" }

// InformationalLevel is the render level of an InformationalMessage.
type InformationalLevel string

const (
	// InformationalLevelInfo shows only in transcript mode.
	InformationalLevelInfo InformationalLevel = "info"
	// InformationalLevelNotice renders in inactive gray.
	InformationalLevelNotice InformationalLevel = "notice"
	// InformationalLevelSuggestion renders more prominently than notice.
	InformationalLevelSuggestion InformationalLevel = "suggestion"
	// InformationalLevelWarning is the most prominent render level.
	InformationalLevelWarning InformationalLevel = "warning"
)

// InformationalMessage is a generic text banner emitted by the loop —
// non-error status lines, hook feedback (e.g. a UserPromptSubmit hook's block
// reason), slash-command output. Hosts render Content as plaintext at the
// given Level.
type InformationalMessage struct {
	Type    string             `json:"type"`    // Always "system"
	Subtype string             `json:"subtype"` // "informational"
	Content string             `json:"content"` // Plaintext banner content
	Level   InformationalLevel `json:"level"`   // Render level
	// ToolUseID dedupes progress messages for the same tool use.
	ToolUseID string `json:"tool_use_id,omitempty"`
	// PreventContinuation, when true, stops execution after this message
	// (e.g. a Stop hook denied continuation).
	PreventContinuation bool `json:"prevent_continuation,omitempty"`
	// Tag is an opaque feature tag on a line a host may treat specially;
	// empty on ordinary lines. Ignore values you don't know (sdk.d.ts
	// v0.3.290 L5261).
	Tag       string `json:"tag,omitempty"`
	UUID      string `json:"uuid"`       // Unique message ID
	SessionID string `json:"session_id"` // Session identifier
}

// MessageType implements Message.
func (m InformationalMessage) MessageType() string { return "system" }

// SDKStatusValue is the non-null status payload for a status message.
type SDKStatusValue string

const (
	SDKStatusCompacting SDKStatusValue = "compacting"
	SDKStatusRequesting SDKStatusValue = "requesting"
)

// CompactResult is the terminal compaction result carried by status messages.
type CompactResult string

const (
	CompactResultSuccess CompactResult = "success"
	CompactResultFailed  CompactResult = "failed"
)

// StatusMessage reports current SDK status.
type StatusMessage struct {
	Type           string          `json:"type"`                     // Always "system"
	Subtype        string          `json:"subtype"`                  // "status"
	Status         *SDKStatusValue `json:"status"`                   // Nil represents JSON null
	PermissionMode PermissionMode  `json:"permissionMode,omitempty"` // Optional permission mode
	CompactResult  CompactResult   `json:"compact_result,omitempty"` // Optional compact result
	CompactError   string          `json:"compact_error,omitempty"`  // Optional compact error
	UUID           string          `json:"uuid"`                     // Unique message ID
	SessionID      string          `json:"session_id"`               // Session identifier
}

// MessageType implements Message.
func (m StatusMessage) MessageType() string { return "system" }

// PreservedMessages identifies the ordered list of messagesToKeep UUIDs
// that survived a compaction.
//
// Supersedes preserved_segment when present.
type PreservedMessages struct {
	AnchorUUID string   `json:"anchor_uuid"` // Anchor message UUID
	UUIDs      []string `json:"uuids"`       // Ordered messagesToKeep UUIDs
}

// CompactMetadata contains details about a compaction event.
type CompactMetadata struct {
	Trigger           string             `json:"trigger"`                      // "manual" or "auto"
	PreTokens         int                `json:"pre_tokens"`                   // Token count before compaction
	PreservedMessages *PreservedMessages `json:"preserved_messages,omitempty"` // Ordered messagesToKeep UUIDs
}

// PermissionDenial tracks a denied permission request.
type PermissionDenial struct {
	ToolName  string          `json:"tool_name"`   // Tool that was denied
	ToolUseID string          `json:"tool_use_id"` // The denied tool_use block
	ToolInput json.RawMessage `json:"tool_input"`  // Input that triggered denial
	// Reason has no TS counterpart and the CLI does not send it; it stays
	// for compatibility and is always empty.
	Reason string `json:"reason"`

	// AutoModeUnchecked is set when auto mode refused the call without a
	// safety check: the call was not judged unsafe. Empty once a retry has
	// run or been judged (sdk.d.ts v0.3.337 L6351).
	AutoModeUnchecked AutoModeUnchecked `json:"auto_mode_unchecked,omitempty"`
}

// AutoModeUnchecked says why auto mode refused a call without a safety
// check. The CLI may add values; treat an unknown one as unchecked for some
// other reason.
type AutoModeUnchecked string

const (
	// AutoModeUncheckedNoCheckInSession means the safety check does not run
	// for this session.
	AutoModeUncheckedNoCheckInSession AutoModeUnchecked = "no_check_in_session"
	// AutoModeUncheckedNoVerdict means the check gave no verdict on this
	// call, as in an outage.
	AutoModeUncheckedNoVerdict AutoModeUnchecked = "no_verdict"
	// AutoModeUncheckedNobodyToAsk means that outside auto mode the call
	// needed a person's approval in place of the check, and nobody could be
	// asked.
	AutoModeUncheckedNobodyToAsk AutoModeUnchecked = "nobody_to_ask"
)

// ModelUsage tracks usage statistics per model.
type ModelUsage struct {
	InputTokens  int `json:"inputTokens"`  // Prompt tokens
	OutputTokens int `json:"outputTokens"` // Completion tokens

	// ThinkingTokens is the thinking portion of OutputTokens — already
	// counted there, so adding the two double-counts. It tallies only the
	// turns that ran on a CLI recording the field: nil when none did, which
	// is why it is a pointer rather than a zero. A session resumed across
	// CLI versions therefore carries a partial tally, so it is unsafe as a
	// denominator against OutputTokens (sdk.d.ts v0.3.263 L1313).
	ThinkingTokens *int `json:"thinkingTokens,omitempty"`

	CacheReadInputTokens     int     `json:"cacheReadInputTokens"`     // Cache read tokens
	CacheCreationInputTokens int     `json:"cacheCreationInputTokens"` // Cache creation tokens
	WebSearchRequests        int     `json:"webSearchRequests"`        // Web search count
	CostUSD                  float64 `json:"costUSD"`                  // Cost in USD
	ContextWindow            int     `json:"contextWindow"`            // Context window size
	MaxOutputTokens          int     `json:"maxOutputTokens"`          // Max output tokens for this model

	// CacheCreationEphemeral5mInputTokens and
	// CacheCreationEphemeral1hInputTokens split CacheCreationInputTokens by
	// cache lifetime; both are already counted there. They can sum to less
	// than it, since a response that does not say how long its writes live
	// adds to neither. CostUSD prices 5-minute writes at the 5-minute rate
	// and 1-hour writes at the 1-hour rate when the model's price table has
	// one, except on a response a fallback model served after a refusal; a
	// managed-settings modelPricing row prices 1-hour writes at
	// CacheWrite1h, or CacheWrite where that is unset (sdk.d.ts v0.3.337
	// L1618). Like ThinkingTokens they tally only turns that ran on a CLI
	// recording them: nil when none did, an undercount across a resume from
	// an older CLI (sdk.d.ts v0.3.316 L1493).
	CacheCreationEphemeral5mInputTokens *int `json:"cacheCreationEphemeral5mInputTokens,omitempty"`
	CacheCreationEphemeral1hInputTokens *int `json:"cacheCreationEphemeral1hInputTokens,omitempty"`

	// CanonicalModel is the model id the pricing lookup used, which can
	// differ from the raw model string this entry is keyed by — a
	// provider-specific id or an alias resolves to it (sdk.d.ts v0.3.251
	// L1318). Empty when this process has not yet priced a request for the
	// model.
	CanonicalModel string `json:"canonicalModel,omitempty"`

	// Provider is the API provider that served the model: "firstParty",
	// "bedrock", "vertex", "foundry", "anthropicAws", "mantle", or
	// "gateway" (sdk.d.ts v0.3.251 L1322).
	Provider string `json:"provider,omitempty"`

	// CostBasis says which price table produced CostUSD, so a host
	// aggregating spend does not sum figures that are not the same kind of
	// number. ModelCostBasisUnknown in particular means CostUSD is a guess at
	// the default model's rate rather than a price for this model.
	//
	// Like CanonicalModel it is overwritten per request, so differencing the
	// cumulative CostUSD across turns yields the basis for that turn. Empty
	// until this process has priced a request for the model — right after a
	// --resume, say — and on CLIs that predate the field. Treat empty as
	// ModelCostBasisList (sdk.d.ts v0.3.251 L1326).
	CostBasis ModelCostBasis `json:"costBasis,omitempty"`
}

// ModelCostBasis identifies the price table behind a ModelUsage.CostUSD.
type ModelCostBasis string

const (
	// ModelCostBasisList is Claude Code's built-in list pricing.
	ModelCostBasisList ModelCostBasis = "list"

	// ModelCostBasisManaged is the organization's managed-settings rates or
	// multiplier — Settings.ModelPricing.
	ModelCostBasisManaged ModelCostBasis = "managed"

	// ModelCostBasisUnknown means neither applied: no pricing row and no
	// built-in price matched the model id, so CostUSD carries the default
	// model's rate as a stand-in.
	ModelCostBasisUnknown ModelCostBasis = "unknown"
)

// NonNullableUsage is like Usage but all fields are guaranteed non-zero.
type NonNullableUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

// ParseMessage parses a JSON message into the appropriate Message type.
//
// This function inspects the "type" field to determine the concrete type
// and unmarshals accordingly. Unknown types return an error.
func ParseMessage(data []byte) (Message, error) {
	// First, peek at the type field
	var typeOnly struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &typeOnly); err != nil {
		return nil, err
	}

	// Unmarshal into the appropriate concrete type
	switch typeOnly.Type {
	case "user":
		var msg UserMessage
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "assistant":
		var msg AssistantMessage
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "result":
		var msg ResultMessage
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "stream_event":
		// Could be StreamEvent or PartialAssistantMessage
		var partial PartialAssistantMessage
		if err := json.Unmarshal(data, &partial); err == nil && partial.UUID != "" {
			return partial, nil
		}
		var msg StreamEvent
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "system":
		// System messages have subtypes: "init", "compact_boundary", and lifecycle events.
		var base struct {
			Subtype string `json:"subtype"`
		}
		if err := json.Unmarshal(data, &base); err != nil {
			return nil, err
		}

		switch base.Subtype {
		case "compact_boundary":
			var msg CompactBoundaryMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "commands_changed":
			var msg CommandsChangedMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "hook_started":
			var msg HookStartedMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "informational":
			var msg InformationalMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "hook_progress":
			var msg HookProgressMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "hook_response":
			var msg HookResponseMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "task_started":
			var msg TaskStartedMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "task_progress":
			var msg TaskProgressMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "task_updated":
			var msg TaskUpdatedMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "task_notification":
			var msg TaskNotificationMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "api_retry":
			var msg APIRetryMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "elicitation_complete":
			var msg ElicitationCompleteMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "files_persisted":
			var msg FilesPersistedEvent
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "local_command_output":
			var msg LocalCommandOutputMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "memory_recall":
			var msg MemoryRecallMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "model_refusal_fallback":
			var msg ModelRefusalFallbackMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "model_refusal_no_fallback":
			var msg ModelRefusalNoFallbackMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "mirror_error":
			var msg MirrorErrorMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "notification":
			var msg NotificationMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "permission_denied":
			var msg PermissionDeniedMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "plugin_install":
			var msg PluginInstallMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "session_state_changed":
			var msg SessionStateChangedMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "status":
			var msg StatusMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "thinking_tokens":
			var msg ThinkingTokensMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "control_request_progress":
			var msg ControlRequestProgressMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "background_tasks_changed":
			var msg BackgroundTasksChangedMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "worker_shutting_down":
			var msg WorkerShuttingDownMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		case "session_writes_lost":
			var msg SessionWritesLostMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		default:
			// Includes "init" and any forward-compatible unknown subtypes.
			var msg SystemMessage
			err := json.Unmarshal(data, &msg)
			return msg, err
		}

	case "todo_update":
		var msg TodoUpdateMessage
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "subagent_result":
		var msg SubagentResultMessage
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "control_request":
		var env struct {
			Type      string          `json:"type"`
			RequestID string          `json:"request_id"`
			Request   json.RawMessage `json:"request"`
		}
		if err := json.Unmarshal(data, &env); err != nil {
			return nil, err
		}
		msg := SDKControlRequest{Type: env.Type, RequestID: env.RequestID}
		if len(env.Request) == 0 {
			return msg, nil
		}
		if err := json.Unmarshal(env.Request, &msg.payload); err != nil {
			return nil, err
		}

		// The typed body is a union over the requests the SDK sends, and an
		// inbound request can reuse one of its keys with another type:
		// elicitation's message is a string, mcp_message's an object. The
		// handlers for these subtypes read only the payload, so a failed
		// typed decode must not drop the request, or the CLI waits on an
		// answer that never comes. Every other subtype is handled from the
		// typed body, and acting on a half-decoded one could answer a
		// permission check for a tool the host never saw, so those still
		// fail.
		if err := json.Unmarshal(env.Request, &msg.Request); err != nil {
			subtype, _ := msg.payload["subtype"].(string)
			if !payloadOnlyControlSubtypes[subtype] {
				return nil, err
			}
			msg.Request = SDKControlRequestBody{Subtype: subtype}
		}
		return msg, nil

	case "control_response":
		var msg SDKControlResponse
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "control_cancel_request":
		var msg SDKControlCancelRequest
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "keep_alive":
		return KeepAliveMessage{Type: "keep_alive"}, nil

	case "tool_progress":
		var msg ToolProgressMessage
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "tool_use_summary":
		var msg ToolUseSummaryMessage
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "prompt_suggestion":
		var msg PromptSuggestionMessage
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "active_goal":
		var msg ActiveGoalMessage
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "conversation_reset":
		var msg ConversationResetMessage
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "rate_limit_event":
		var msg RateLimitEventMessage
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "auth_status":
		var msg AuthStatusMessage
		err := json.Unmarshal(data, &msg)
		return msg, err

	case "control":
		// Legacy control messages - determine which by checking for requestId or result
		var base struct {
			Subtype   string          `json:"subtype,omitempty"`
			RequestID string          `json:"requestId"`
			Result    json.RawMessage `json:"result,omitempty"`
		}
		if err := json.Unmarshal(data, &base); err != nil {
			return nil, err
		}

		// If it has a subtype, it's a request
		if base.Subtype != "" {
			var msg ControlRequest
			err := json.Unmarshal(data, &msg)
			return msg, err
		}

		// Otherwise it's a response
		var msg ControlResponse
		err := json.Unmarshal(data, &msg)
		return msg, err

	default:
		return nil, &ErrUnknownMessageType{Type: typeOnly.Type}
	}
}
