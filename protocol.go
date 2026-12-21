package claudeagent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
)

// Protocol implements the control protocol for bidirectional communication
// with the Claude Code CLI.
//
// The protocol handles:
// - Initialization with hooks and permissions
// - Permission requests from the CLI
// - Hook callback invocation
// - Control request/response correlation
type Protocol struct {
	transport     Transport
	options       *Options
	requestID     atomic.Uint64
	pendingReqs   sync.Map                // requestID -> chan ControlResponse
	hookCallbacks map[string]HookCallback // hookID -> callback
	// initHooks is the initialize hooks payload, built once so a
	// Reinitialize sends the same callback IDs. A CLI that ignores a
	// repeated initialize's hooks keeps routing by the first set's IDs.
	initHooks      map[string][]SDKHookCallbackMatcher
	initHooksBuilt bool
	sdkMcpServers  map[string]*McpServer // serverName -> server (in-process MCP)
	initResponse   atomic.Pointer[SDKControlInitializeResponse]
	initialized    atomic.Bool
}

// NewProtocol creates a new protocol handler.
func NewProtocol(transport Transport, options *Options) *Protocol {
	// Copy SDK MCP servers from options.
	sdkMcpServers := make(map[string]*McpServer)
	for name, server := range options.SDKMcpServers {
		sdkMcpServers[name] = server
	}

	return &Protocol{
		transport:     transport,
		options:       options,
		hookCallbacks: make(map[string]HookCallback),
		sdkMcpServers: sdkMcpServers,
	}
}

// Initialize sends the initialization control message to the CLI.
//
// This registers hooks and configures the SDK integration. It must be called
// before any user messages are sent.
func (p *Protocol) Initialize(ctx context.Context) error {
	if p.initialized.Load() {
		return nil // Already initialized
	}
	return p.doInitialize(ctx, true)
}

// Reinitialize re-sends the initialize control request to an already-running
// CLI, bypassing the initialized guard. Unlike Initialize, it always issues a
// fresh request rather than short-circuiting, and refreshes the cached
// initialize response. Use it after a transport gap (e.g. reattaching to a
// daemon whose ring buffer evicted frames) so the CLI redelivers any
// control requests the loop is still blocked on.
func (p *Protocol) Reinitialize(ctx context.Context) (*SDKControlInitializeResponse, error) {
	if err := p.doInitialize(ctx, false); err != nil {
		return nil, err
	}
	return p.initResult(), nil
}

func (p *Protocol) doInitialize(ctx context.Context, first bool) error {
	// SupportedDialogKinds is meaningless without a dialog handler, and the
	// CLI would never route a dialog to a consumer that can't render it.
	// Mirror the TS SDK and reject the contradictory option pairing here.
	if len(p.options.SupportedDialogKinds) > 0 && p.options.OnUserDialog == nil {
		return fmt.Errorf("SupportedDialogKinds requires WithOnUserDialog")
	}

	if !p.initHooksBuilt {
		p.initHooks = p.buildInitHooks()
		p.initHooksBuilt = true
	}
	hooks := p.initHooks

	// Build list of SDK MCP server names, plus per-server config for the
	// subset that carries any. The config map stays absent when no server
	// sets a timeout or tool policy — the CLI reads a missing key and an
	// empty object the same way, and sending {} is noise.
	var sdkMcpServers []string
	var sdkMcpServerConfigs map[string]SDKMCPServerConfig
	if len(p.sdkMcpServers) > 0 {
		sdkMcpServers = make([]string, 0, len(p.sdkMcpServers))
		for name, server := range p.sdkMcpServers {
			sdkMcpServers = append(sdkMcpServers, name)

			if server == nil {
				continue
			}
			if server.Timeout() == nil && len(server.ToolPolicies()) == 0 {
				continue
			}
			if sdkMcpServerConfigs == nil {
				sdkMcpServerConfigs = make(map[string]SDKMCPServerConfig)
			}
			sdkMcpServerConfigs[name] = SDKMCPServerConfig{
				Timeout: server.Timeout(),
				Tools:   server.ToolPolicies(),
			}
		}
	}

	var excludeDynamicSections *bool
	if p.options.ExcludeDynamicSystemPromptSections {
		trueVal := true
		excludeDynamicSections = &trueVal
	}

	// Only send the list when the CLI was launched to wait for it. A CLI
	// started without --await-initialize ignores the field, so sending it
	// anyway would suggest the plugins were delivered when argv already
	// delivered them.
	var plugins []PluginConfig
	if p.options.usesInitializePluginDelivery() {
		plugins = p.options.Plugins
	}

	// Same rule for MCPServers: a CLI not told to wait never reads them, and
	// sending them anyway would copy their env and headers into a request
	// that loads nothing.
	var mcpServers map[string]MCPServerConfig
	if p.options.usesInitializeMCPServersDelivery() {
		mcpServers = p.options.MCPServers
	}

	// Same rule again for Settings, which can carry credentials in Env.
	var settings *map[string]interface{}
	if p.options.usesInitializeSettingsDelivery() {
		data, err := json.Marshal(p.options.Settings)
		if err != nil {
			return fmt.Errorf("failed to marshal settings: %w", err)
		}
		m := map[string]interface{}{}
		if err := json.Unmarshal(data, &m); err != nil {
			return fmt.Errorf("failed to marshal settings: %w", err)
		}
		settings = &m
	}

	// The preset form asks for Claude Code's own prompt plus an addition, so it
	// sends only the addition: leaving systemPrompt unset is what selects the
	// built-in prompt. Setting it to the append text instead would replace the
	// preset with a fragment.
	systemPrompt := p.options.SystemPrompt
	appendSystemPrompt := ""
	if preset := p.options.SystemPromptPreset; preset != nil {
		if systemPrompt != "" {
			return fmt.Errorf(
				"SystemPrompt and SystemPromptPreset are mutually exclusive: " +
					"a custom prompt replaces the preset, so setting both " +
					"leaves it ambiguous which one the session should use")
		}
		appendSystemPrompt = preset.Append
	}

	var agents map[string]interface{}
	if len(p.options.Agents) > 0 {
		agents = make(map[string]interface{}, len(p.options.Agents))
		for k, v := range p.options.Agents {
			agents[k] = v
		}
	}

	// Build initialization request in TypeScript SDK format.
	requestID := p.nextRequestID()
	req := SDKControlRequest{
		Type:      "control_request",
		RequestID: requestID,
		Request: SDKControlRequestBody{
			Subtype:                    "initialize",
			Hooks:                      hooks,
			SDKMCPServers:              sdkMcpServers,
			SDKMCPServerConfigs:        sdkMcpServerConfigs,
			MCPServers:                 mcpServers,
			SystemPrompt:               systemPrompt,
			AppendSystemPrompt:         appendSystemPrompt,
			SystemPromptSnapshot:       p.options.SystemPromptSnapshot,
			PlanModeInstructions:       p.options.PlanModeInstructions,
			ExcludeDynamicSections:     excludeDynamicSections,
			Agents:                     agents,
			Title:                      p.options.Title,
			Skills:                     p.options.Skills,
			PromptSuggestions:          p.options.PromptSuggestions,
			AgentProgressSummaries:     p.options.AgentProgressSummaries,
			ForwardSubagentText:        p.options.ForwardSubagentText,
			ToolAliases:                p.options.ToolAliases,
			SupportedDialogKinds:       p.options.SupportedDialogKinds,
			PerTaskStopAffordance:      p.options.PerTaskStopAffordance,
			AskWhenAutoModeCannotCheck: p.options.AskWhenAutoModeCannotCheck,
			Plugins:                    plugins,
			Settings:                   settings,
		},
	}

	// Register before writing: a CLI that answers before the entry exists
	// would have its response dropped as unmatched, and we'd wait out ctx.
	ch := make(chan SDKControlResponse, 1)
	p.pendingReqs.Store(requestID, ch)
	if err := p.transport.Write(ctx, req); err != nil {
		p.pendingReqs.Delete(requestID)
		return fmt.Errorf("failed to send initialize request: %w", err)
	}

	resp, err := p.waitForSDKResponse(ctx, requestID, ch)
	if err != nil {
		return fmt.Errorf("initialization failed: %w", err)
	}

	if resp.Response.Subtype == "error" {
		return fmt.Errorf("initialization error: %s", resp.Response.Error)
	}

	bytes, err := json.Marshal(resp.Response.Response)
	if err != nil {
		return fmt.Errorf("failed to parse initialization response: %w", err)
	}
	var initResp SDKControlInitializeResponse
	if err := json.Unmarshal(bytes, &initResp); err != nil {
		return fmt.Errorf("failed to parse initialization response: %w", err)
	}
	if err := p.checkHookBlockHonored(&initResp, first); err != nil {
		return err
	}
	// The TS SDK ends the session here too: absence means a CLI that never
	// reads the field, so it is running without the servers. A false is
	// left to the caller, as the TS SDK only warns on it.
	if mcpServers != nil && initResp.MCPServersApplied == nil {
		return &ErrMCPServersNotDelivered{
			ClaudeCodeVersion: initResp.ClaudeCodeVersion,
		}
	}
	// Unlike MCPServersApplied, a false is fatal too, as in the TS SDK: the
	// settings are the session's limits, and only true says the process
	// launched under them.
	if settings != nil &&
		(initResp.SettingsApplied == nil || !*initResp.SettingsApplied) {

		return &ErrSettingsNotDelivered{
			ClaudeCodeVersion: initResp.ClaudeCodeVersion,
			Applied:           initResp.SettingsApplied,
		}
	}
	p.initResponse.Store(&initResp)
	p.initialized.Store(true)
	return nil
}

// buildInitHooks registers every hook callback under an ID and returns the
// initialize hooks payload in TypeScript SDK format. Hook types are visited
// in sorted order so the IDs do not depend on map iteration.
func (p *Protocol) buildInitHooks() map[string][]SDKHookCallbackMatcher {
	if len(p.options.Hooks) == 0 {
		return nil
	}

	hookTypes := make([]HookType, 0, len(p.options.Hooks))
	for hookType := range p.options.Hooks {
		hookTypes = append(hookTypes, hookType)
	}
	slices.Sort(hookTypes)

	hooks := make(map[string][]SDKHookCallbackMatcher, len(hookTypes))
	hookID := 0
	for _, hookType := range hookTypes {
		hookMatchers := []SDKHookCallbackMatcher{}
		for _, cfg := range p.options.Hooks[hookType] {
			id := fmt.Sprintf("hook_%d", hookID)
			hookID++

			p.hookCallbacks[id] = cfg.Callback

			hookMatchers = append(hookMatchers, SDKHookCallbackMatcher{
				Matcher:         cfg.Matcher,
				HookCallbackIDs: []string{id},
				Timeout:         cfg.Timeout,
				OnFailure:       cfg.OnFailure,
			})
		}
		hooks[string(hookType)] = hookMatchers
	}
	return hooks
}

// checkHookBlockHonored mirrors the TS SDK's refusal to run a session whose
// block hooks would not block. Only a first initialize can read
// hooks_applied false as "joined a session someone else configured"; a
// repeated one from this process replaces the hook set.
func (p *Protocol) checkHookBlockHonored(
	resp *SDKControlInitializeResponse, first bool,
) error {
	if !p.hasHookSetToBlock() {
		return nil
	}
	if resp.HookOnFailureSupported == nil || !*resp.HookOnFailureSupported {
		return &ErrHookBlockNotHonored{}
	}
	if first && resp.HooksApplied != nil && !*resp.HooksApplied {
		return &ErrHookBlockNotHonored{HooksNotApplied: true}
	}
	return nil
}

func (p *Protocol) hasHookSetToBlock() bool {
	for _, configs := range p.options.Hooks {
		for _, cfg := range configs {
			if cfg.OnFailure != "" && cfg.OnFailure != HookOnFailureContinue {
				return true
			}
		}
	}
	return false
}

func (p *Protocol) initResult() *SDKControlInitializeResponse {
	return p.initResponse.Load()
}

// SendMessage sends a user message to the CLI.
// Note: Initialize() should be called before SendMessage().
func (p *Protocol) SendMessage(ctx context.Context, msg UserMessage) error {
	if p.options != nil && p.options.VerbatimPrompts {
		msg.ClientComposed = true
	}
	return p.transport.Write(ctx, msg)
}

// HandleControlMessage processes a control message from the CLI.
//
// This handles permission requests, hook callbacks, and other control
// protocol interactions. Returns a response to send back to the CLI.
func (p *Protocol) HandleControlMessage(ctx context.Context, msg Message) error {
	switch m := msg.(type) {
	case SDKControlRequest:
		return p.handleSDKControlRequest(ctx, m)
	case SDKControlResponse:
		return p.handleSDKControlResponse(m)
	case ControlRequest:
		return p.handleControlRequest(ctx, m)
	case ControlResponse:
		return p.handleControlResponse(m)
	default:
		return &ErrProtocolViolation{
			Message: fmt.Sprintf("unexpected control message type: %T", msg),
		}
	}
}

// handleControlRequest processes a control request from the CLI.
func (p *Protocol) handleControlRequest(ctx context.Context, req ControlRequest) error {
	var resp SDKControlResponse

	switch req.Subtype {
	// Permission request from CLI (can_use_tool).
	case "can_use_tool":
		resp = p.handlePermissionRequest(ctx, req)

	// Hook callback from CLI (hook_callback).
	case "hook_callback":
		resp = p.handleHookCallback(ctx, req)

	// Host auth token refresh from CLI.
	case "host_auth_token_refresh":
		resp = p.handleHostAuthTokenRefresh(ctx, req)

	// MCP message from CLI (mcp_message) - routes to in-process MCP server.
	case "mcp_message":
		resp = p.handleMCPMessage(ctx, req)

	// MCP elicitation request from CLI (elicitation).
	case "elicitation":
		resp = p.handleElicitationRequest(ctx, req)

	// Tool-driven blocking dialog from CLI (request_user_dialog).
	case "request_user_dialog":
		if p.options.OnUserDialog == nil {
			return nil
		}
		resp = p.handleUserDialogRequest(ctx, req)

	default:
		resp = SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     fmt.Sprintf("unknown control request subtype: %s", req.Subtype),
			},
		}
	}

	// Send response.
	return p.transport.Write(ctx, resp)
}

// parseMatchedAskRule extracts the matched_ask_rule object from a permission
// request payload. It returns nil when the field is absent or malformed.
func parseMatchedAskRule(v interface{}) *MatchedAskRule {
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil
	}
	source, _ := m["source"].(string)
	toolName, _ := m["tool_name"].(string)
	ruleContent, _ := m["rule_content"].(string)
	return &MatchedAskRule{
		Source:      source,
		ToolName:    toolName,
		RuleContent: ruleContent,
	}
}

// parseMCPServerProvenance extracts the mcp_server object from a permission or
// hook payload. It returns nil when the field is absent or malformed.
func parseMCPServerProvenance(v interface{}) *MCPServerProvenance {
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil
	}
	name, _ := m["name"].(string)
	source, _ := m["source"].(string)
	builtIn, _ := m["built_in"].(bool)
	return &MCPServerProvenance{
		Name:    name,
		Source:  MCPServerSource(source),
		BuiltIn: builtIn,
	}
}

// handlePermissionRequest processes a permission check request.
func (p *Protocol) handlePermissionRequest(ctx context.Context, req ControlRequest) SDKControlResponse {
	// Extract request details (per TypeScript SDK: tool_name, input).
	toolName, _ := req.Payload["tool_name"].(string)
	input := req.Payload["input"]
	toolUseID, _ := req.Payload["tool_use_id"].(string)
	agentID, _ := req.Payload["agent_id"].(string)
	requiresUserInteraction, _ := req.Payload["requires_user_interaction"].(bool)
	suppressAlwaysAllowRule, _ := req.Payload["suppress_always_allow_rule"].(bool)
	defaultToNo, _ := req.Payload["default_to_no"].(bool)
	nonBlocking, _ := req.Payload["non_blocking"].(bool)
	autoModeUnchecked, _ := req.Payload["auto_mode_unchecked"].(bool)
	matchedAskRule := parseMatchedAskRule(req.Payload["matched_ask_rule"])
	mcpServer := parseMCPServerProvenance(req.Payload["mcp_server"])

	// Build permission request.
	permReq := ToolPermissionRequest{
		ToolName:  toolName,
		Arguments: marshalJSON(input),
		Context: PermissionContext{
			ToolUseID:               toolUseID,
			AgentID:                 agentID,
			RequiresUserInteraction: requiresUserInteraction,
			SuppressAlwaysAllowRule: suppressAlwaysAllowRule,
			DefaultToNo:             defaultToNo,
			NonBlocking:             nonBlocking,
			AutoModeUnchecked:       autoModeUnchecked,
			MatchedAskRule:          matchedAskRule,
			MCPServer:               mcpServer,
		},
	}

	// Check permission callback.
	var result PermissionResult = PermissionAllow{}
	if p.options.CanUseTool != nil {
		result = p.options.CanUseTool(ctx, permReq)
	}

	// Build response in SDK format.
	respData := map[string]interface{}{
		"allowed": result.IsAllow(),
	}
	var classification PermissionDecisionClassification
	switch r := result.(type) {
	case PermissionAllow:
		classification = r.Classification
	case PermissionDeny:
		classification = r.Classification
		if !result.IsAllow() {
			respData["reason"] = r.Reason
		}
	}
	if classification != "" {
		respData["decisionClassification"] = string(classification)
	}

	return SDKControlResponse{
		Type: "control_response",
		Response: SDKControlResponseBody{
			Subtype:   "success",
			RequestID: req.RequestID,
			Response:  respData,
		},
	}
}

// handleHostAuthTokenRefresh services a host_auth_token_refresh control
// request by invoking the configured callback.
func (p *Protocol) handleHostAuthTokenRefresh(
	ctx context.Context, req ControlRequest,
) SDKControlResponse {
	if p.options.GetHostAuthToken == nil {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     "GetHostAuthToken callback is not provided",
			},
		}
	}
	token, err := p.options.GetHostAuthToken(ctx)
	if err != nil {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     err.Error(),
			},
		}
	}
	return SDKControlResponse{
		Type: "control_response",
		Response: SDKControlResponseBody{
			Subtype:   "success",
			RequestID: req.RequestID,
			Response:  map[string]interface{}{"authToken": token},
		},
	}
}

// elicitationRequestFromPayload maps an elicitation control_request body
// onto the ElicitationRequest handed to OnElicitation.
func elicitationRequestFromPayload(payload map[string]interface{}) ElicitationRequest {
	elReq := ElicitationRequest{}
	elReq.ServerName, _ = payload["mcp_server_name"].(string)
	elReq.Message, _ = payload["message"].(string)
	elReq.Mode, _ = payload["mode"].(string)
	elReq.URL, _ = payload["url"].(string)
	elReq.ElicitationID, _ = payload["elicitation_id"].(string)
	if rs, ok := payload["requested_schema"].(map[string]interface{}); ok {
		elReq.RequestedSchema = rs
	}
	elReq.PropertyOrder = getStringSlice(payload, "property_order")
	elReq.Title, _ = payload["title"].(string)
	elReq.DisplayName, _ = payload["display_name"].(string)
	elReq.Description, _ = payload["description"].(string)

	return elReq
}

// handleElicitationRequest processes an MCP elicitation request from the CLI.
func (p *Protocol) handleElicitationRequest(ctx context.Context, req ControlRequest) SDKControlResponse {
	elReq := elicitationRequestFromPayload(req.Payload)

	result := ElicitationResult{Action: ElicitationActionDecline}
	if p.options.OnElicitation != nil {
		callbackResult, err := p.options.OnElicitation(ctx, elReq)
		if err != nil {
			result = ElicitationResult{Action: ElicitationActionCancel}
		} else {
			result = callbackResult
		}
	}

	respData := map[string]interface{}{
		"action": result.Action,
	}
	if len(result.Content) > 0 {
		respData["content"] = result.Content
	}

	return SDKControlResponse{
		Type: "control_response",
		Response: SDKControlResponseBody{
			Subtype:   "success",
			RequestID: req.RequestID,
			Response:  respData,
		},
	}
}

// handleUserDialogRequest processes a request_user_dialog control request.
// Callers must not invoke it without an OnUserDialog callback; with none, the
// request goes unanswered.
//
// The wire payload uses snake_case keys (dialog_kind, payload, tool_use_id);
// the Go-side UserDialogRequest mirrors the camelCase TS type. When the
// callback returns an error, the SDK answers `cancelled` so the CLI applies
// the dialog's default behavior.
func (p *Protocol) handleUserDialogRequest(ctx context.Context, req ControlRequest) SDKControlResponse {
	udReq := UserDialogRequest{}
	udReq.DialogKind, _ = req.Payload["dialog_kind"].(string)
	if pl, ok := req.Payload["payload"].(map[string]interface{}); ok {
		udReq.Payload = pl
	}
	udReq.ToolUseID, _ = req.Payload["tool_use_id"].(string)

	result, err := p.options.OnUserDialog(ctx, udReq)
	if err != nil {
		result = UserDialogResult{Behavior: UserDialogBehaviorCancelled}
	}

	respData := map[string]interface{}{
		"behavior": result.Behavior,
	}
	if result.Behavior == UserDialogBehaviorCompleted {
		respData["result"] = result.Result
	}

	return SDKControlResponse{
		Type: "control_response",
		Response: SDKControlResponseBody{
			Subtype:   "success",
			RequestID: req.RequestID,
			Response:  respData,
		},
	}
}

// handleHookCallback processes a hook callback request.
func (p *Protocol) handleHookCallback(ctx context.Context, req ControlRequest) SDKControlResponse {
	// Extract hook details (per TypeScript SDK: callback_id, input).
	hookID, _ := req.Payload["callback_id"].(string)
	inputData, _ := req.Payload["input"].(map[string]interface{})
	hookType, _ := inputData["hook_event"].(string)

	// Find callback.
	callback, ok := p.hookCallbacks[hookID]
	if !ok {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     fmt.Sprintf("unknown hook ID: %s", hookID),
			},
		}
	}

	// Extract base hook input fields.
	base := BaseHookInput{
		SessionID:      getString(inputData, "session_id"),
		TranscriptPath: getString(inputData, "transcript_path"),
		Cwd:            getString(inputData, "cwd"),
		PromptID:       getString(inputData, "prompt_id"),
		PermissionMode: getString(inputData, "permission_mode"),
		AgentID:        getString(inputData, "agent_id"),
		AgentType:      getString(inputData, "agent_type"),
		Effort:         getHookEffort(inputData),
		Model:          getString(inputData, "model"),
		ContextWindow:  getHookContextWindow(inputData),
	}

	// Build hook input based on type.
	var input HookInput
	switch HookType(hookType) {
	case HookTypeConfigChange:
		input = ConfigChangeInput{
			BaseHookInput: base,
			Source:        getString(inputData, "source"),
			FilePath:      getString(inputData, "file_path"),
		}
	case HookTypeInstructionsLoaded:
		input = InstructionsLoadedInput{
			BaseHookInput:   base,
			FilePath:        getString(inputData, "file_path"),
			MemoryType:      getString(inputData, "memory_type"),
			LoadReason:      getString(inputData, "load_reason"),
			Globs:           getStringSlice(inputData, "globs"),
			TriggerFilePath: getString(inputData, "trigger_file_path"),
			ParentFilePath:  getString(inputData, "parent_file_path"),
		}
	case HookTypeMessageDisplay:
		input = MessageDisplayInput{
			BaseHookInput: base,
			TurnID:        getString(inputData, "turn_id"),
			MessageID:     getString(inputData, "message_id"),
			Index:         getInt(inputData, "index"),
			Final:         getBool(inputData, "final"),
			Delta:         getString(inputData, "delta"),
		}
	case HookTypePreSkillShellCommand:
		toolInput, _ := inputData["tool_input"].(map[string]interface{})
		input = PreSkillShellCommandInput{
			BaseHookInput: base,
			ToolName:      getString(inputData, "tool_name"),
			ToolInput: PreSkillShellCommandToolInput{
				Command: getString(toolInput, "command"),
			},
			ToolUseID:     getString(inputData, "tool_use_id"),
			CommandName:   getString(inputData, "command_name"),
			CommandSource: getString(inputData, "command_source"),
			InvokedBy:     getString(inputData, "invoked_by"),
		}
	case HookTypePreToolUse:
		input = PreToolUseInput{
			BaseHookInput: base,
			ToolName:      getString(inputData, "tool_name"),
			ToolInput:     marshalJSON(inputData["tool_input"]),
			MCPServer:     parseMCPServerProvenance(inputData["mcp_server"]),
		}
	case HookTypePostToolUse:
		input = PostToolUseInput{
			BaseHookInput: base,
			ToolName:      getString(inputData, "tool_name"),
			ToolInput:     marshalJSON(inputData["tool_input"]),
			ToolResponse:  marshalJSON(inputData["tool_response"]),
			MCPServer:     parseMCPServerProvenance(inputData["mcp_server"]),
		}
	case HookTypeUserPromptSubmit:
		input = UserPromptSubmitInput{
			BaseHookInput: base,
			Prompt:        getString(inputData, "prompt"),
			Source:        getString(inputData, "source"),
			SessionTitle:  getOptionalString(inputData, "session_title"),
			Attachments:   getUserPromptAttachments(inputData),
		}
	case HookTypeStop:
		input = StopInput{
			BaseHookInput:        base,
			StopHookActive:       getBool(inputData, "stop_hook_active"),
			LastAssistantMessage: getString(inputData, "last_assistant_message"),
			BackgroundTasks:      getBackgroundTaskSummaries(inputData, "background_tasks"),
			SessionCrons:         getSessionCronSummaries(inputData, "session_crons"),
		}
	case HookTypeSubagentStop:
		input = SubagentStopInput{
			BaseHookInput:        base,
			AgentName:            getString(inputData, "agent_name"),
			Status:               getString(inputData, "status"),
			Result:               getString(inputData, "result"),
			StopHookActive:       getBool(inputData, "stop_hook_active"),
			AgentTranscriptPath:  getString(inputData, "agent_transcript_path"),
			LastAssistantMessage: getString(inputData, "last_assistant_message"),
			BackgroundTasks:      getBackgroundTaskSummaries(inputData, "background_tasks"),
			SessionCrons:         getSessionCronSummaries(inputData, "session_crons"),
		}
	case HookTypePreCompact:
		input = PreCompactInput{
			BaseHookInput: base,
			Trigger:       getString(inputData, "trigger"),
			MessageCount:  getInt(inputData, "message_count"),
		}
	case HookTypePostCompact:
		input = PostCompactInput{
			BaseHookInput:  base,
			Trigger:        getString(inputData, "trigger"),
			CompactSummary: getString(inputData, "compact_summary"),
		}
	case HookTypePreModelSwitch:
		input = PreModelSwitchInput{
			BaseHookInput:      base,
			modelSwitchContext: getModelSwitchContext(inputData),
			Source:             ModelSwitchSource(getString(inputData, "source")),
		}
	case HookTypePostModelSwitch:
		input = PostModelSwitchInput{
			BaseHookInput:      base,
			modelSwitchContext: getModelSwitchContext(inputData),
			Source:             ModelSwitchSource(getString(inputData, "source")),
		}
	case HookTypePostToolBatch:
		input = PostToolBatchInput{
			BaseHookInput: base,
			ToolCalls:     getPostToolBatchToolCalls(inputData),
		}
	case HookTypePostToolUseFailure:
		input = PostToolUseFailureInput{
			BaseHookInput: base,
			ToolName:      getString(inputData, "tool_name"),
			ToolInput:     marshalJSON(inputData["tool_input"]),
			Error:         getString(inputData, "error"),
			IsInterrupt:   getBool(inputData, "is_interrupt"),
			MCPServer:     parseMCPServerProvenance(inputData["mcp_server"]),
		}
	case HookTypeNotification:
		input = NotificationInput{
			BaseHookInput: base,
			Message:       getString(inputData, "message"),
			Title:         getString(inputData, "title"),
		}
	case HookTypeSessionStart:
		input = SessionStartInput{
			BaseHookInput:            base,
			Source:                   getString(inputData, "source"),
			SessionTitle:             getOptionalString(inputData, "session_title"),
			Model:                    getOptionalString(inputData, "model"),
			SecondsSinceLastResponse: getOptionalFloat(inputData, "seconds_since_last_response"),
			ContextTokens:            getOptionalInt(inputData, "context_tokens"),
			PromptCacheLikelyExpired: getOptionalBool(inputData, "prompt_cache_likely_expired"),
			EstimatedCacheWriteUSD:   getOptionalFloat(inputData, "estimated_cache_write_usd"),
		}
	case HookTypeSessionEnd:
		input = SessionEndInput{
			BaseHookInput: base,
			Reason:        getString(inputData, "reason"),
		}
	case HookTypeSubagentStart:
		input = SubagentStartInput{
			BaseHookInput: base,
			AgentID:       getString(inputData, "agent_id"),
			AgentType:     getString(inputData, "agent_type"),
		}
	case HookTypePermissionRequest:
		input = PermissionRequestInput{
			BaseHookInput: base,
			ToolName:      getString(inputData, "tool_name"),
			ToolInput:     marshalJSON(inputData["tool_input"]),
			MCPServer:     parseMCPServerProvenance(inputData["mcp_server"]),
		}
	case HookTypePermissionDenied:
		input = PermissionDeniedInput{
			BaseHookInput: base,
			ToolName:      getString(inputData, "tool_name"),
			ToolInput:     marshalJSON(inputData["tool_input"]),
			ToolUseID:     getString(inputData, "tool_use_id"),
			Reason:        getString(inputData, "reason"),
			MCPServer:     parseMCPServerProvenance(inputData["mcp_server"]),
		}
	case HookTypeCwdChanged:
		input = CwdChangedInput{
			BaseHookInput: base,
			OldCwd:        getString(inputData, "old_cwd"),
			NewCwd:        getString(inputData, "new_cwd"),
		}
	case HookTypeDirectoryAdded:
		input = DirectoryAddedInput{
			BaseHookInput: base,
			Directory:     getString(inputData, "directory"),
			Source:        getString(inputData, "source"),
		}
	case HookTypeFileChanged:
		input = FileChangedInput{
			BaseHookInput: base,
			FilePath:      getString(inputData, "file_path"),
			Event:         getString(inputData, "event"),
		}
	case HookTypeElicitation:
		requestedSchema, _ := inputData["requested_schema"].(map[string]interface{})
		input = ElicitationInput{
			BaseHookInput:   base,
			MCPServerName:   getString(inputData, "mcp_server_name"),
			Message:         getString(inputData, "message"),
			Mode:            getString(inputData, "mode"),
			URL:             getString(inputData, "url"),
			ElicitationID:   getString(inputData, "elicitation_id"),
			RequestedSchema: requestedSchema,
		}
	case HookTypeElicitationResult:
		content, _ := inputData["content"].(map[string]interface{})
		input = ElicitationResultInput{
			BaseHookInput: base,
			MCPServerName: getString(inputData, "mcp_server_name"),
			ElicitationID: getString(inputData, "elicitation_id"),
			Mode:          getString(inputData, "mode"),
			Action:        getString(inputData, "action"),
			Content:       content,
		}
	case HookTypeSetup:
		input = SetupInput{
			BaseHookInput: base,
			Trigger:       getString(inputData, "trigger"),
		}
	case HookTypeInterrupt:
		input = InterruptInput{
			BaseHookInput: base,
			Source:        InterruptSource(getString(inputData, "source")),
			Reason:        InterruptReason(getString(inputData, "reason")),
			Via:           InterruptVia(getString(inputData, "via")),
		}
	case HookTypeStopFailure:
		input = StopFailureInput{
			BaseHookInput:        base,
			Error:                AssistantMessageError(getString(inputData, "error")),
			ErrorDetails:         getString(inputData, "error_details"),
			LastAssistantMessage: getString(inputData, "last_assistant_message"),
		}
	case HookTypeTaskCompleted:
		input = TaskCompletedInput{
			BaseHookInput:   base,
			TaskID:          getString(inputData, "task_id"),
			TaskSubject:     getString(inputData, "task_subject"),
			TaskDescription: getString(inputData, "task_description"),
			TeammateName:    getString(inputData, "teammate_name"),
			TeamName:        getString(inputData, "team_name"),
		}
	case HookTypeTaskCreated:
		input = TaskCreatedInput{
			BaseHookInput:   base,
			TaskID:          getString(inputData, "task_id"),
			TaskSubject:     getString(inputData, "task_subject"),
			TaskDescription: getString(inputData, "task_description"),
			TeammateName:    getString(inputData, "teammate_name"),
			TeamName:        getString(inputData, "team_name"),
		}
	case HookTypeTeammateIdle:
		input = TeammateIdleInput{
			BaseHookInput: base,
			TeammateName:  getString(inputData, "teammate_name"),
			TeamName:      getString(inputData, "team_name"),
		}
	case HookTypeUserPromptExpansion:
		input = UserPromptExpansionInput{
			BaseHookInput: base,
			ExpansionType: getString(inputData, "expansion_type"),
			CommandName:   getString(inputData, "command_name"),
			CommandArgs:   getString(inputData, "command_args"),
			CommandSource: getString(inputData, "command_source"),
			Prompt:        getString(inputData, "prompt"),
		}
	case HookTypeWorktreeCreate:
		input = WorktreeCreateInput{
			BaseHookInput: base,
			Name:          getString(inputData, "name"),
		}
	case HookTypeWorktreeRemove:
		input = WorktreeRemoveInput{
			BaseHookInput: base,
			WorktreePath:  getString(inputData, "worktree_path"),
		}
	default:
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     fmt.Sprintf("unknown hook type: %s", hookType),
			},
		}
	}

	// Invoke callback.
	result, err := callback(ctx, input)
	if err != nil {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     err.Error(),
			},
		}
	}

	// Build response in SDK format.
	respData := buildHookResponse(hookType, result)

	return SDKControlResponse{
		Type: "control_response",
		Response: SDKControlResponseBody{
			Subtype:   "success",
			RequestID: req.RequestID,
			Response:  respData,
		},
	}
}

// handleMCPMessage processes an MCP message from the CLI.
//
// The CLI sends mcp_message control requests when Claude invokes a tool
// on an in-process MCP server. This handler routes the tool call to the
// appropriate server and returns the result.
func (p *Protocol) handleMCPMessage(ctx context.Context, req ControlRequest) SDKControlResponse {
	// Extract payload fields.
	serverName, _ := req.Payload["server_name"].(string)
	messageID, _ := req.Payload["message_id"].(string)
	message, _ := req.Payload["message"].(map[string]interface{})

	// Find the server.
	server, ok := p.sdkMcpServers[serverName]
	if !ok {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     fmt.Sprintf("unknown MCP server: %s", serverName),
			},
		}
	}

	// Extract method and params from message.
	method, _ := message["method"].(string)
	params, _ := message["params"].(map[string]interface{})

	var responseData map[string]interface{}

	switch method {
	case "tools/call":
		// Handle tool call.
		toolName, _ := params["name"].(string)
		arguments := params["arguments"]

		// Marshal arguments to JSON.
		argsJSON, err := json.Marshal(arguments)
		if err != nil {
			return SDKControlResponse{
				Type: "control_response",
				Response: SDKControlResponseBody{
					Subtype:   "error",
					RequestID: req.RequestID,
					Error:     fmt.Sprintf("failed to marshal arguments: %v", err),
				},
			}
		}

		// Call the tool.
		result, err := server.CallTool(ctx, toolName, argsJSON)
		if err != nil {
			return SDKControlResponse{
				Type: "control_response",
				Response: SDKControlResponseBody{
					Subtype:   "error",
					RequestID: req.RequestID,
					Error:     err.Error(),
				},
			}
		}

		// Build MCP response.
		responseData = map[string]interface{}{
			"message_id": messageID,
			"result": map[string]interface{}{
				"content": result.Content,
				"isError": result.IsError,
			},
		}

	case "tools/list":
		// Handle tools list request.
		tools := make([]map[string]interface{}, 0, len(server.ToolNames()))
		for _, def := range server.ToolDefs() {
			tool := map[string]interface{}{
				"name":        def.Name,
				"description": def.Description,
			}
			if def.InputSchema != nil {
				tool["inputSchema"] = def.InputSchema
			} else {
				tool["inputSchema"] = openObjectSchema()
			}
			tools = append(tools, tool)
		}

		responseData = map[string]interface{}{
			"message_id": messageID,
			"result": map[string]interface{}{
				"tools": tools,
			},
		}

	default:
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     fmt.Sprintf("unknown MCP method: %s", method),
			},
		}
	}

	return SDKControlResponse{
		Type: "control_response",
		Response: SDKControlResponseBody{
			Subtype:   "success",
			RequestID: req.RequestID,
			Response:  responseData,
		},
	}
}

// handleControlResponse routes a control response to the waiting request.
func (p *Protocol) handleControlResponse(resp ControlResponse) error {
	// Find pending request.
	val, ok := p.pendingReqs.LoadAndDelete(resp.RequestID)
	if !ok {
		return &ErrProtocolViolation{
			Message: fmt.Sprintf("unexpected control response for request: %s", resp.RequestID),
		}
	}

	ch, ok := val.(chan ControlResponse)
	if !ok {
		return &ErrProtocolViolation{
			Message: fmt.Sprintf("wrong channel type for request: %s", resp.RequestID),
		}
	}
	select {
	case ch <- resp:
	default:
		// Channel closed or full (shouldn't happen).
	}

	return nil
}

// handleSDKControlRequest processes an SDK control request from the CLI (TypeScript SDK format).
func (p *Protocol) handleSDKControlRequest(ctx context.Context, req SDKControlRequest) error {
	var resp SDKControlResponse

	switch req.Request.Subtype {
	case "can_use_tool":
		resp = p.handleSDKPermissionRequest(ctx, req)

	case "hook_callback":
		resp = p.handleSDKHookCallback(ctx, req)

	case "mcp_message":
		resp = p.handleSDKMCPMessage(ctx, req)

	case "host_auth_token_refresh":
		resp = p.handleHostAuthTokenRefresh(ctx, req.asLegacy())

	case "elicitation":
		resp = p.handleElicitationRequest(ctx, req.asLegacy())

	case "request_user_dialog":
		// With no handler we stay silent, as sdk.mjs does. Answering
		// cancelled would settle a dialog that another attached client, or
		// the worker's own deadline, should settle (#198).
		if p.options.OnUserDialog == nil {
			return nil
		}
		resp = p.handleUserDialogRequest(ctx, req.asLegacy())

	default:
		resp = SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     fmt.Sprintf("unknown control request subtype: %s", req.Request.Subtype),
			},
		}
	}

	// Send response.
	return p.transport.Write(ctx, resp)
}

// handleSDKPermissionRequest processes a permission check request (TypeScript SDK format).
func (p *Protocol) handleSDKPermissionRequest(ctx context.Context, req SDKControlRequest) SDKControlResponse {
	// Extract request details.
	toolName := req.Request.ToolName
	arguments := req.Request.Input

	// Build permission request. The context fields were only ever populated
	// on the legacy control_request path; this is the shape the TS SDK
	// documents as SDKControlPermissionRequest, so a host on this path was
	// getting an empty context.
	permReq := ToolPermissionRequest{
		ToolName:  toolName,
		Arguments: marshalJSON(arguments),
		Context: PermissionContext{
			ToolUseID:               req.Request.ToolUseID,
			AgentID:                 req.Request.AgentID,
			RequiresUserInteraction: req.Request.RequiresUserInteraction,
			SuppressAlwaysAllowRule: req.Request.SuppressAlwaysAllowRule,
			DefaultToNo:             req.Request.DefaultToNo,
			NonBlocking:             req.Request.NonBlocking,
			AutoModeUnchecked:       req.Request.AutoModeUnchecked,
			MatchedAskRule:          req.Request.MatchedAskRule,
			MCPServer:               req.Request.MCPServer,
		},
	}

	// Check permission callback.
	var result PermissionResult = PermissionAllow{}
	if p.options.CanUseTool != nil {
		result = p.options.CanUseTool(ctx, permReq)
	}

	// Build response. The CLI expects:
	//   allow: {"behavior": "allow", "updatedInput": <original input>}
	//   deny:  {"behavior": "deny", "message": "<reason>"}
	// The updatedInput field is required for allow responses — it
	// contains the (possibly modified) tool input. For a simple
	// allow, pass the original input through unchanged.
	responseData := map[string]interface{}{
		"behavior": "allow",
	}
	var classification PermissionDecisionClassification
	if result.IsAllow() {
		// Pass the original tool input through unchanged.
		responseData["updatedInput"] = arguments
		if allow, ok := result.(PermissionAllow); ok {
			classification = allow.Classification
		}
	} else {
		responseData["behavior"] = "deny"
		if deny, ok := result.(PermissionDeny); ok {
			responseData["message"] = deny.Reason
			classification = deny.Classification
		}
	}
	if classification != "" {
		responseData["decisionClassification"] = string(classification)
	}
	responseData["toolUseID"] = req.Request.ToolUseID

	return SDKControlResponse{
		Type: "control_response",
		Response: SDKControlResponseBody{
			Subtype:   "success",
			RequestID: req.RequestID,
			Response:  responseData,
		},
	}
}

// handleSDKHookCallback processes a hook callback request (TypeScript SDK format).
func (p *Protocol) handleSDKHookCallback(ctx context.Context, req SDKControlRequest) SDKControlResponse {
	// Extract hook details.
	callbackID := req.Request.CallbackID
	hookInput := req.Request.Input

	// Find callback.
	callback, ok := p.hookCallbacks[callbackID]
	if !ok {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     fmt.Sprintf("unknown hook callback ID: %s", callbackID),
			},
		}
	}

	// Extract base hook input fields.
	base := BaseHookInput{
		SessionID:      getString(hookInput, "session_id"),
		TranscriptPath: getString(hookInput, "transcript_path"),
		Cwd:            getString(hookInput, "cwd"),
		PromptID:       getString(hookInput, "prompt_id"),
		PermissionMode: getString(hookInput, "permission_mode"),
		AgentID:        getString(hookInput, "agent_id"),
		AgentType:      getString(hookInput, "agent_type"),
		Effort:         getHookEffort(hookInput),
		Model:          getString(hookInput, "model"),
		ContextWindow:  getHookContextWindow(hookInput),
	}

	// Build hook input based on hook_event_name.
	hookEventName := getString(hookInput, "hook_event_name")
	var input HookInput

	switch hookEventName {
	case "ConfigChange":
		input = ConfigChangeInput{
			BaseHookInput: base,
			Source:        getString(hookInput, "source"),
			FilePath:      getString(hookInput, "file_path"),
		}
	case "InstructionsLoaded":
		input = InstructionsLoadedInput{
			BaseHookInput:   base,
			FilePath:        getString(hookInput, "file_path"),
			MemoryType:      getString(hookInput, "memory_type"),
			LoadReason:      getString(hookInput, "load_reason"),
			Globs:           getStringSlice(hookInput, "globs"),
			TriggerFilePath: getString(hookInput, "trigger_file_path"),
			ParentFilePath:  getString(hookInput, "parent_file_path"),
		}
	case "MessageDisplay":
		input = MessageDisplayInput{
			BaseHookInput: base,
			TurnID:        getString(hookInput, "turn_id"),
			MessageID:     getString(hookInput, "message_id"),
			Index:         getInt(hookInput, "index"),
			Final:         getBool(hookInput, "final"),
			Delta:         getString(hookInput, "delta"),
		}
	case "PreSkillShellCommand":
		toolInput, _ := hookInput["tool_input"].(map[string]interface{})
		input = PreSkillShellCommandInput{
			BaseHookInput: base,
			ToolName:      getString(hookInput, "tool_name"),
			ToolInput: PreSkillShellCommandToolInput{
				Command: getString(toolInput, "command"),
			},
			ToolUseID:     getString(hookInput, "tool_use_id"),
			CommandName:   getString(hookInput, "command_name"),
			CommandSource: getString(hookInput, "command_source"),
			InvokedBy:     getString(hookInput, "invoked_by"),
		}
	case "PreToolUse":
		input = PreToolUseInput{
			BaseHookInput: base,
			ToolName:      getString(hookInput, "tool_name"),
			ToolInput:     marshalJSON(hookInput["tool_input"]),
			MCPServer:     parseMCPServerProvenance(hookInput["mcp_server"]),
		}
	case "PostToolUse":
		input = PostToolUseInput{
			BaseHookInput: base,
			ToolName:      getString(hookInput, "tool_name"),
			ToolInput:     marshalJSON(hookInput["tool_input"]),
			ToolResponse:  marshalJSON(hookInput["tool_response"]),
			MCPServer:     parseMCPServerProvenance(hookInput["mcp_server"]),
		}
	case "UserPromptSubmit":
		input = UserPromptSubmitInput{
			BaseHookInput: base,
			Prompt:        getString(hookInput, "prompt"),
			Source:        getString(hookInput, "source"),
			SessionTitle:  getOptionalString(hookInput, "session_title"),
			Attachments:   getUserPromptAttachments(hookInput),
		}
	case "Stop":
		input = StopInput{
			BaseHookInput:        base,
			StopHookActive:       getBool(hookInput, "stop_hook_active"),
			LastAssistantMessage: getString(hookInput, "last_assistant_message"),
			BackgroundTasks:      getBackgroundTaskSummaries(hookInput, "background_tasks"),
			SessionCrons:         getSessionCronSummaries(hookInput, "session_crons"),
		}
	case "SubagentStop":
		input = SubagentStopInput{
			BaseHookInput:        base,
			AgentName:            getString(hookInput, "agent_name"),
			Status:               getString(hookInput, "status"),
			Result:               getString(hookInput, "result"),
			StopHookActive:       getBool(hookInput, "stop_hook_active"),
			AgentTranscriptPath:  getString(hookInput, "agent_transcript_path"),
			LastAssistantMessage: getString(hookInput, "last_assistant_message"),
			BackgroundTasks:      getBackgroundTaskSummaries(hookInput, "background_tasks"),
			SessionCrons:         getSessionCronSummaries(hookInput, "session_crons"),
		}
	case "PreCompact":
		input = PreCompactInput{
			BaseHookInput: base,
			Trigger:       getString(hookInput, "trigger"),
			MessageCount:  getInt(hookInput, "message_count"),
		}
	case "PostCompact":
		input = PostCompactInput{
			BaseHookInput:  base,
			Trigger:        getString(hookInput, "trigger"),
			CompactSummary: getString(hookInput, "compact_summary"),
		}
	case "PreModelSwitch":
		input = PreModelSwitchInput{
			BaseHookInput:      base,
			modelSwitchContext: getModelSwitchContext(hookInput),
			Source:             ModelSwitchSource(getString(hookInput, "source")),
		}
	case "PostModelSwitch":
		input = PostModelSwitchInput{
			BaseHookInput:      base,
			modelSwitchContext: getModelSwitchContext(hookInput),
			Source:             ModelSwitchSource(getString(hookInput, "source")),
		}
	case "PostToolBatch":
		input = PostToolBatchInput{
			BaseHookInput: base,
			ToolCalls:     getPostToolBatchToolCalls(hookInput),
		}
	case "PostToolUseFailure":
		input = PostToolUseFailureInput{
			BaseHookInput: base,
			ToolName:      getString(hookInput, "tool_name"),
			ToolInput:     marshalJSON(hookInput["tool_input"]),
			Error:         getString(hookInput, "error"),
			IsInterrupt:   getBool(hookInput, "is_interrupt"),
			MCPServer:     parseMCPServerProvenance(hookInput["mcp_server"]),
		}
	case "Notification":
		input = NotificationInput{
			BaseHookInput: base,
			Message:       getString(hookInput, "message"),
			Title:         getString(hookInput, "title"),
		}
	case "SessionStart":
		input = SessionStartInput{
			BaseHookInput:            base,
			Source:                   getString(hookInput, "source"),
			SessionTitle:             getOptionalString(hookInput, "session_title"),
			Model:                    getOptionalString(hookInput, "model"),
			SecondsSinceLastResponse: getOptionalFloat(hookInput, "seconds_since_last_response"),
			ContextTokens:            getOptionalInt(hookInput, "context_tokens"),
			PromptCacheLikelyExpired: getOptionalBool(hookInput, "prompt_cache_likely_expired"),
			EstimatedCacheWriteUSD:   getOptionalFloat(hookInput, "estimated_cache_write_usd"),
		}
	case "SessionEnd":
		input = SessionEndInput{
			BaseHookInput: base,
			Reason:        getString(hookInput, "reason"),
		}
	case "SubagentStart":
		input = SubagentStartInput{
			BaseHookInput: base,
			AgentID:       getString(hookInput, "agent_id"),
			AgentType:     getString(hookInput, "agent_type"),
		}
	case "PermissionRequest":
		input = PermissionRequestInput{
			BaseHookInput: base,
			ToolName:      getString(hookInput, "tool_name"),
			ToolInput:     marshalJSON(hookInput["tool_input"]),
			MCPServer:     parseMCPServerProvenance(hookInput["mcp_server"]),
		}
	case "PermissionDenied":
		input = PermissionDeniedInput{
			BaseHookInput: base,
			ToolName:      getString(hookInput, "tool_name"),
			ToolInput:     marshalJSON(hookInput["tool_input"]),
			ToolUseID:     getString(hookInput, "tool_use_id"),
			Reason:        getString(hookInput, "reason"),
			MCPServer:     parseMCPServerProvenance(hookInput["mcp_server"]),
		}
	case "CwdChanged":
		input = CwdChangedInput{
			BaseHookInput: base,
			OldCwd:        getString(hookInput, "old_cwd"),
			NewCwd:        getString(hookInput, "new_cwd"),
		}
	case "DirectoryAdded":
		input = DirectoryAddedInput{
			BaseHookInput: base,
			Directory:     getString(hookInput, "directory"),
			Source:        getString(hookInput, "source"),
		}
	case "FileChanged":
		input = FileChangedInput{
			BaseHookInput: base,
			FilePath:      getString(hookInput, "file_path"),
			Event:         getString(hookInput, "event"),
		}
	case "Elicitation":
		requestedSchema, _ := hookInput["requested_schema"].(map[string]interface{})
		input = ElicitationInput{
			BaseHookInput:   base,
			MCPServerName:   getString(hookInput, "mcp_server_name"),
			Message:         getString(hookInput, "message"),
			Mode:            getString(hookInput, "mode"),
			URL:             getString(hookInput, "url"),
			ElicitationID:   getString(hookInput, "elicitation_id"),
			RequestedSchema: requestedSchema,
		}
	case "ElicitationResult":
		content, _ := hookInput["content"].(map[string]interface{})
		input = ElicitationResultInput{
			BaseHookInput: base,
			MCPServerName: getString(hookInput, "mcp_server_name"),
			ElicitationID: getString(hookInput, "elicitation_id"),
			Mode:          getString(hookInput, "mode"),
			Action:        getString(hookInput, "action"),
			Content:       content,
		}
	case "Setup":
		input = SetupInput{
			BaseHookInput: base,
			Trigger:       getString(hookInput, "trigger"),
		}
	case "Interrupt":
		input = InterruptInput{
			BaseHookInput: base,
			Source:        InterruptSource(getString(hookInput, "source")),
			Reason:        InterruptReason(getString(hookInput, "reason")),
			Via:           InterruptVia(getString(hookInput, "via")),
		}
	case "StopFailure":
		input = StopFailureInput{
			BaseHookInput:        base,
			Error:                AssistantMessageError(getString(hookInput, "error")),
			ErrorDetails:         getString(hookInput, "error_details"),
			LastAssistantMessage: getString(hookInput, "last_assistant_message"),
		}
	case "TaskCompleted":
		input = TaskCompletedInput{
			BaseHookInput:   base,
			TaskID:          getString(hookInput, "task_id"),
			TaskSubject:     getString(hookInput, "task_subject"),
			TaskDescription: getString(hookInput, "task_description"),
			TeammateName:    getString(hookInput, "teammate_name"),
			TeamName:        getString(hookInput, "team_name"),
		}
	case "TaskCreated":
		input = TaskCreatedInput{
			BaseHookInput:   base,
			TaskID:          getString(hookInput, "task_id"),
			TaskSubject:     getString(hookInput, "task_subject"),
			TaskDescription: getString(hookInput, "task_description"),
			TeammateName:    getString(hookInput, "teammate_name"),
			TeamName:        getString(hookInput, "team_name"),
		}
	case "TeammateIdle":
		input = TeammateIdleInput{
			BaseHookInput: base,
			TeammateName:  getString(hookInput, "teammate_name"),
			TeamName:      getString(hookInput, "team_name"),
		}
	case "UserPromptExpansion":
		input = UserPromptExpansionInput{
			BaseHookInput: base,
			ExpansionType: getString(hookInput, "expansion_type"),
			CommandName:   getString(hookInput, "command_name"),
			CommandArgs:   getString(hookInput, "command_args"),
			CommandSource: getString(hookInput, "command_source"),
			Prompt:        getString(hookInput, "prompt"),
		}
	case "WorktreeCreate":
		input = WorktreeCreateInput{
			BaseHookInput: base,
			Name:          getString(hookInput, "name"),
		}
	case "WorktreeRemove":
		input = WorktreeRemoveInput{
			BaseHookInput: base,
			WorktreePath:  getString(hookInput, "worktree_path"),
		}
	default:
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     fmt.Sprintf("unknown hook event name: %s", hookEventName),
			},
		}
	}

	// Invoke callback.
	result, err := callback(ctx, input)
	if err != nil {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     err.Error(),
			},
		}
	}

	// Build response.
	responseData := buildHookResponse(hookEventName, result)

	return SDKControlResponse{
		Type: "control_response",
		Response: SDKControlResponseBody{
			Subtype:   "success",
			RequestID: req.RequestID,
			Response:  responseData,
		},
	}
}

// handleSDKMCPMessage processes an MCP message from the CLI (TypeScript SDK format).
//
// The CLI sends mcp_message control requests when Claude invokes a tool
// on an in-process MCP server. This handler routes the tool call to the
// appropriate server and returns the result.
func (p *Protocol) handleSDKMCPMessage(ctx context.Context, req SDKControlRequest) SDKControlResponse {
	serverName := req.Request.ServerName
	message := req.Request.Message

	// Find the server.
	server, ok := p.sdkMcpServers[serverName]
	if !ok {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     fmt.Sprintf("unknown MCP server: %s", serverName),
			},
		}
	}

	// Extract method and params from message.
	method, _ := message["method"].(string)
	params, _ := message["params"].(map[string]interface{})

	// Extract message ID for response correlation.
	messageID := message["id"]

	var responseData map[string]interface{}

	switch method {
	case "initialize":
		// MCP protocol handshake - respond with server info and capabilities.
		// Return the full JSONRPC response envelope.
		result := map[string]interface{}{
			"protocolVersion": "2025-11-25",
			"capabilities": map[string]interface{}{
				"tools": map[string]interface{}{
					"listChanged": false,
				},
			},
			"serverInfo": map[string]interface{}{
				"name":    server.Name(),
				"version": server.Version(),
			},
		}
		if instr := server.Instructions(); instr != "" {
			result["instructions"] = instr
		}
		responseData = map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      messageID,
			"result":  result,
		}

	case "notifications/initialized", "notifications/cancelled": //nolint:misspell // MCP protocol uses British spelling
		// Notifications don't require responses, but we send empty success.
		responseData = map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      messageID,
			"result":  map[string]interface{}{},
		}

	case "tools/call":
		// Handle tool call.
		toolName, _ := params["name"].(string)
		arguments := params["arguments"]

		// Marshal arguments to JSON.
		argsJSON, err := json.Marshal(arguments)
		if err != nil {
			return SDKControlResponse{
				Type: "control_response",
				Response: SDKControlResponseBody{
					Subtype:   "error",
					RequestID: req.RequestID,
					Error:     fmt.Sprintf("failed to marshal arguments: %v", err),
				},
			}
		}

		// Call the tool.
		result, err := server.CallTool(ctx, toolName, argsJSON)
		if err != nil {
			return SDKControlResponse{
				Type: "control_response",
				Response: SDKControlResponseBody{
					Subtype:   "error",
					RequestID: req.RequestID,
					Error:     err.Error(),
				},
			}
		}

		// Build MCP response (JSONRPC format).
		responseData = map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      messageID,
			"result": map[string]interface{}{
				"content": result.Content,
				"isError": result.IsError,
			},
		}

	case "tools/list":
		// Handle tools list request.
		tools := make([]map[string]interface{}, 0, len(server.ToolNames()))
		for _, def := range server.ToolDefs() {
			tool := map[string]interface{}{
				"name":        def.Name,
				"description": def.Description,
			}
			if def.InputSchema != nil {
				tool["inputSchema"] = def.InputSchema
			} else {
				tool["inputSchema"] = openObjectSchema()
			}
			tools = append(tools, tool)
		}

		responseData = map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      messageID,
			"result": map[string]interface{}{
				"tools": tools,
			},
		}

	default:
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "error",
				RequestID: req.RequestID,
				Error:     fmt.Sprintf("unknown MCP method: %s", method),
			},
		}
	}

	// Wrap the JSONRPC response in mcp_response field.
	return SDKControlResponse{
		Type: "control_response",
		Response: SDKControlResponseBody{
			Subtype:   "success",
			RequestID: req.RequestID,
			Response: map[string]interface{}{
				"mcp_response": responseData,
			},
		},
	}
}

// handleSDKControlResponse routes an SDK control response to the waiting request.
func (p *Protocol) handleSDKControlResponse(resp SDKControlResponse) error {
	requestID := resp.Response.RequestID
	// Find pending request.
	val, ok := p.pendingReqs.LoadAndDelete(requestID)
	if !ok {
		return &ErrProtocolViolation{
			Message: fmt.Sprintf("unexpected SDK control response for request: %s", requestID),
		}
	}

	// Route based on channel type.
	switch ch := val.(type) {
	case chan SDKControlResponse:
		select {
		case ch <- resp:
		default:
		}
	case chan ControlResponse:
		// Convert to legacy format for backward compatibility.
		legacy := ControlResponse{
			Type:      "control",
			RequestID: requestID,
			Result:    resp.Response.Response,
		}
		if resp.Response.Subtype == "error" {
			legacy.Error = &ProtocolError{
				Code:    "error",
				Message: resp.Response.Error,
			}
		}
		select {
		case ch <- legacy:
		default:
		}
	}

	return nil
}

// waitForSDKResponse waits for the SDK control response to requestID on ch,
// which the caller must have registered in pendingReqs before writing the
// request.
func (p *Protocol) waitForSDKResponse(
	ctx context.Context, requestID string, ch chan SDKControlResponse,
) (SDKControlResponse, error) {
	select {
	case <-ctx.Done():
		p.pendingReqs.Delete(requestID)
		return SDKControlResponse{}, ctx.Err()
	case resp := <-ch:
		return resp, nil
	}
}

// nextRequestID generates a unique request ID.
func (p *Protocol) nextRequestID() string {
	id := p.requestID.Add(1)
	return fmt.Sprintf("req_%d", id)
}

// sendRequest sends a legacy-shape control request and returns a channel for
// the response. Currently no callers remain after the v0.2.119 catchup moved
// stream introspection to the cached-init / SDKControlRequest paths; kept so
// a follow-up cleanup PR can remove this and the legacy ControlResponse type
// in one focused diff.
//
//nolint:unused // see comment above; scheduled removal in follow-up
func (p *Protocol) sendRequest(ctx context.Context, subtype string, payload map[string]interface{}) <-chan ControlResponse {
	respCh := make(chan ControlResponse, 1)

	req := ControlRequest{
		Type:      "control",
		Subtype:   subtype,
		RequestID: p.nextRequestID(),
		Payload:   payload,
	}

	// Register pending request before sending to avoid race
	p.pendingReqs.Store(req.RequestID, respCh)

	// Send request asynchronously
	go func() {
		if err := p.transport.Write(ctx, req); err != nil {
			// Clean up and send error response
			p.pendingReqs.Delete(req.RequestID)
			respCh <- ControlResponse{
				Type:      "control",
				RequestID: req.RequestID,
				Error: &ProtocolError{
					Code:    "send_error",
					Message: err.Error(),
				},
			}
		}
	}()

	return respCh
}

// Helper functions for extracting typed values from maps

func getString(m map[string]interface{}, key string) string {
	v, ok := m[key].(string)
	if !ok {
		return ""
	}
	return v
}

func getOptionalString(m map[string]interface{}, key string) *string {
	v, ok := m[key].(string)
	if !ok {
		return nil
	}
	return &v
}

func getInt(m map[string]interface{}, key string) int {
	v, ok := m[key].(float64) // JSON numbers are float64
	if !ok {
		return 0
	}
	return int(v)
}

func getBool(m map[string]interface{}, key string) bool {
	v, ok := m[key].(bool)
	if !ok {
		return false
	}
	return v
}

func getFloat(m map[string]interface{}, key string) float64 {
	v, ok := m[key].(float64)
	if !ok {
		return 0
	}
	return v
}

func getOptionalFloat(m map[string]interface{}, key string) *float64 {
	v, ok := m[key].(float64)
	if !ok {
		return nil
	}
	return &v
}

func getOptionalInt(m map[string]interface{}, key string) *int {
	v, ok := m[key].(float64) // JSON numbers are float64
	if !ok {
		return nil
	}
	i := int(v)
	return &i
}

func getOptionalBool(m map[string]interface{}, key string) *bool {
	v, ok := m[key].(bool)
	if !ok {
		return nil
	}
	return &v
}

func getModelSwitchContext(m map[string]interface{}) modelSwitchContext {
	return modelSwitchContext{
		FromModel:              getString(m, "from_model"),
		ToModel:                getString(m, "to_model"),
		RequestedModel:         getOptionalString(m, "requested_model"),
		ContextTokens:          getInt(m, "context_tokens"),
		PromptCacheWarm:        getBool(m, "prompt_cache_warm"),
		CacheTTL:               CacheTTL(getString(m, "cache_ttl")),
		EstimatedCacheWriteUSD: getFloat(m, "estimated_cache_write_usd"),
		Pricing:                ModelPricingBasis(getString(m, "pricing")),
	}
}

func getHookEffort(m map[string]interface{}) *HookEffort {
	effort, ok := m["effort"].(map[string]interface{})
	if !ok {
		return nil
	}

	level := getString(effort, "level")
	if level == "" {
		return nil
	}

	return &HookEffort{Level: EffortLevel(level)}
}

func getHookContextWindow(m map[string]interface{}) *HookContextWindow {
	window, ok := m["context_window"].(map[string]interface{})
	if !ok {
		return nil
	}

	size, ok := window["context_window_size"].(float64)
	if !ok {
		return nil
	}

	return &HookContextWindow{ContextWindowSize: int(size)}
}

func marshalJSON(v interface{}) []byte {
	// This is a simplified version - in production, handle errors
	if v == nil {
		return []byte("null")
	}
	data, _ := json.Marshal(v)
	return data
}

func getStringSlice(m map[string]interface{}, key string) []string {
	raw, ok := m[key].([]interface{})
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func getPostToolBatchToolCalls(m map[string]interface{}) []PostToolBatchToolCall {
	raw, ok := m["tool_calls"].([]interface{})
	if !ok {
		return nil
	}
	out := make([]PostToolBatchToolCall, 0, len(raw))
	for _, v := range raw {
		entry, ok := v.(map[string]interface{})
		if !ok {
			continue
		}
		call := PostToolBatchToolCall{
			ToolName:  getString(entry, "tool_name"),
			ToolInput: marshalJSON(entry["tool_input"]),
			ToolUseID: getString(entry, "tool_use_id"),
		}
		// Preserve the absent-vs-null distinction: TS `tool_response?: unknown`
		// allows an explicit null payload, which must round-trip as "null" rather
		// than be conflated with the key being missing.
		if resp, ok := entry["tool_response"]; ok {
			call.ToolResponse = marshalJSON(resp)
		}
		out = append(out, call)
	}
	return out
}

func getBackgroundTaskSummaries(m map[string]interface{}, key string) []BackgroundTaskSummary {
	raw, ok := m[key].([]interface{})
	if !ok {
		return nil
	}
	out := make([]BackgroundTaskSummary, 0, len(raw))
	for _, v := range raw {
		entry, ok := v.(map[string]interface{})
		if !ok {
			continue
		}
		out = append(out, BackgroundTaskSummary{
			ID:          getString(entry, "id"),
			Type:        getString(entry, "type"),
			Status:      getString(entry, "status"),
			Description: getString(entry, "description"),
			Command:     getString(entry, "command"),
			AgentType:   getString(entry, "agent_type"),
			Server:      getString(entry, "server"),
			Tool:        getString(entry, "tool"),
			Name:        getString(entry, "name"),
		})
	}
	return out
}

func getSessionCronSummaries(m map[string]interface{}, key string) []SessionCronSummary {
	raw, ok := m[key].([]interface{})
	if !ok {
		return nil
	}
	out := make([]SessionCronSummary, 0, len(raw))
	for _, v := range raw {
		entry, ok := v.(map[string]interface{})
		if !ok {
			continue
		}
		out = append(out, SessionCronSummary{
			ID:        getString(entry, "id"),
			Schedule:  getString(entry, "schedule"),
			Recurring: getBool(entry, "recurring"),
			Prompt:    getString(entry, "prompt"),
		})
	}
	return out
}

func getUserPromptAttachments(m map[string]interface{}) []UserPromptAttachment {
	raw, ok := m["attachments"].([]interface{})
	if !ok {
		return nil
	}
	out := make([]UserPromptAttachment, 0, len(raw))
	for _, v := range raw {
		entry, ok := v.(map[string]interface{})
		if !ok {
			continue
		}
		out = append(out, UserPromptAttachment{
			Type:      getString(entry, "type"),
			MediaType: getString(entry, "media_type"),
			FilePath:  getString(entry, "file_path"),
		})
	}
	return out
}

// buildHookResponse constructs the response data map for hook callbacks.
//
// The hookType parameter identifies the hook event being responded to,
// which determines how tool input modifications are serialized. For
// PreToolUse hooks, the CLI expects modifications via
// hookSpecificOutput.updatedInput rather than a top-level modify field.
//
// For Stop hooks, the Decision/Reason/SystemMessage fields enable the
// Ralph Wiggum pattern where a hook can block session exit and reinject
// a new prompt.
//
// When the Decision field is set (Stop/SubagentStop hooks), the continue
// field is omitted to match the format that shell-based hooks produce.
// Shell hooks output {"decision":"block","reason":"..."} without a
// continue field. Including "continue":false alongside "decision":"block"
// causes the CLI to short-circuit and terminate the session before
// honoring the block decision.
func buildHookResponse(hookType string, result HookResult) map[string]interface{} {
	resp := make(map[string]interface{})

	// Stop hook path: decision/reason/systemMessage only, no continue.
	if result.Decision != "" {
		resp["decision"] = result.Decision

		if result.Reason != "" {
			resp["reason"] = result.Reason
		}
		if result.SystemMessage != "" {
			resp["systemMessage"] = result.SystemMessage
		}
	} else {
		// For non-Stop hooks (PreToolUse, PostToolUse, etc.),
		// emit the continue field as before.
		resp["continue"] = result.Continue
	}

	if result.TerminalSequence != "" {
		resp["terminalSequence"] = result.TerminalSequence
	}

	// If HookSpecificOutput is set explicitly, use it directly.
	// This gives callbacks full control over the hookSpecificOutput
	// envelope when auto-translation of Modify is insufficient.
	if result.HookSpecificOutput != nil {
		hookSpecificOutput := make(map[string]interface{}, len(result.HookSpecificOutput))
		for key, value := range result.HookSpecificOutput {
			hookSpecificOutput[key] = value
		}
		resp["hookSpecificOutput"] = hookSpecificOutput
	} else if result.UpdatedToolOutput != nil {
		resp["hookSpecificOutput"] = map[string]interface{}{
			"hookEventName":     "PostToolUse",
			"updatedToolOutput": result.UpdatedToolOutput,
		}
	} else if len(result.Modify) > 0 {
		// Auto-translate Modify into the hookSpecificOutput format
		// expected by the CLI. PreToolUse and PermissionRequest hooks
		// use hookSpecificOutput.updatedInput for tool input
		// modifications. Other hook types fall back to the legacy
		// modify field.
		switch hookType {
		case "PreToolUse":
			resp["hookSpecificOutput"] = map[string]interface{}{
				"hookEventName":      "PreToolUse",
				"permissionDecision": "allow",
				"updatedInput":       result.Modify,
			}

		case "PermissionRequest":
			resp["hookSpecificOutput"] = map[string]interface{}{
				"hookEventName": "PermissionRequest",
				"decision": map[string]interface{}{
					"behavior":     "allow",
					"updatedInput": result.Modify,
				},
			}

		default:
			resp["modify"] = result.Modify
		}
	}

	if len(result.WatchPaths) > 0 && isWatchPathsHook(hookType) {
		hookSpecificOutput, _ := resp["hookSpecificOutput"].(map[string]interface{})
		if hookSpecificOutput == nil {
			hookSpecificOutput = map[string]interface{}{
				"hookEventName": hookType,
			}
		}
		hookSpecificOutput["watchPaths"] = result.WatchPaths
		resp["hookSpecificOutput"] = hookSpecificOutput
	}

	if result.PermissionDecision != "" && isPermissionDecisionHook(hookType) {
		hookSpecificOutput, _ := resp["hookSpecificOutput"].(map[string]interface{})
		if hookSpecificOutput == nil {
			hookSpecificOutput = map[string]interface{}{
				"hookEventName": hookType,
			}
		}
		hookSpecificOutput["permissionDecision"] = string(result.PermissionDecision)
		if result.PermissionDecisionReason != "" {
			hookSpecificOutput["permissionDecisionReason"] = result.PermissionDecisionReason
		}
		resp["hookSpecificOutput"] = hookSpecificOutput
	}

	if result.AdditionalContext != "" && isAdditionalContextHook(hookType) {
		hookSpecificOutput, _ := resp["hookSpecificOutput"].(map[string]interface{})
		if hookSpecificOutput == nil {
			hookSpecificOutput = map[string]interface{}{
				"hookEventName": hookType,
			}
		}
		hookSpecificOutput["additionalContext"] = result.AdditionalContext
		resp["hookSpecificOutput"] = hookSpecificOutput
	}

	if result.ClassifierContext != "" && hookType == string(HookTypePostToolUse) {
		hookSpecificOutput, _ := resp["hookSpecificOutput"].(map[string]interface{})
		if hookSpecificOutput == nil {
			hookSpecificOutput = map[string]interface{}{
				"hookEventName": string(HookTypePostToolUse),
			}
		}
		hookSpecificOutput["classifierContext"] = result.ClassifierContext
		resp["hookSpecificOutput"] = hookSpecificOutput
	}

	if result.SuppressOriginalPrompt != nil && isSuppressOriginalPromptHook(hookType) {
		hookSpecificOutput, _ := resp["hookSpecificOutput"].(map[string]interface{})
		if hookSpecificOutput == nil {
			hookSpecificOutput = map[string]interface{}{
				"hookEventName": hookType,
			}
		}
		hookSpecificOutput["suppressOriginalPrompt"] = *result.SuppressOriginalPrompt
		resp["hookSpecificOutput"] = hookSpecificOutput
	}

	if result.ReloadSkills != nil && hookType == string(HookTypeSessionStart) {
		hookSpecificOutput, _ := resp["hookSpecificOutput"].(map[string]interface{})
		if hookSpecificOutput == nil {
			hookSpecificOutput = map[string]interface{}{
				"hookEventName": string(HookTypeSessionStart),
			}
		}
		hookSpecificOutput["reloadSkills"] = *result.ReloadSkills
		resp["hookSpecificOutput"] = hookSpecificOutput
	}

	if result.DisplayContent != nil && hookType == string(HookTypeMessageDisplay) {
		hookSpecificOutput, _ := resp["hookSpecificOutput"].(map[string]interface{})
		if hookSpecificOutput == nil {
			hookSpecificOutput = map[string]interface{}{
				"hookEventName": string(HookTypeMessageDisplay),
			}
		}
		hookSpecificOutput["displayContent"] = *result.DisplayContent
		resp["hookSpecificOutput"] = hookSpecificOutput
	}

	return resp
}

// isSuppressOriginalPromptHook returns true for hook events whose
// hookSpecificOutput accepts suppressOriginalPrompt per sdk.d.ts v0.3.241.
func isSuppressOriginalPromptHook(hookType string) bool {
	switch hookType {
	case string(HookTypeUserPromptSubmit),
		string(HookTypeUserPromptExpansion):
		return true
	default:
		return false
	}
}

// isAdditionalContextHook returns true for hook events whose
// hookSpecificOutput accepts additionalContext per sdk.d.ts v0.3.168.
func isAdditionalContextHook(hookType string) bool {
	switch hookType {
	case string(HookTypeNotification),
		string(HookTypePostToolBatch),
		string(HookTypePostToolUseFailure),
		string(HookTypePostToolUse),
		string(HookTypePreToolUse),
		string(HookTypePostModelSwitch),
		string(HookTypeSessionStart),
		string(HookTypeSetup),
		string(HookTypeStop),
		string(HookTypeSubagentStart),
		string(HookTypeSubagentStop),
		string(HookTypeUserPromptExpansion),
		string(HookTypeUserPromptSubmit):
		return true
	default:
		return false
	}
}

// isPermissionDecisionHook returns true for hook events whose
// hookSpecificOutput accepts permissionDecision: PreToolUse (sdk.d.ts
// v0.3.251 L2500), PreModelSwitch (L2487) and PreSkillShellCommand
// (v0.3.332 L2986).
func isPermissionDecisionHook(hookType string) bool {
	switch hookType {
	case string(HookTypePreToolUse), string(HookTypePreModelSwitch),
		string(HookTypePreSkillShellCommand):
		return true
	default:
		return false
	}
}

// isWatchPathsHook returns true for hook events whose
// hookSpecificOutput accepts the optional watchPaths field per
// sdk.d.ts v0.2.119: CwdChanged (L435-L438), FileChanged (L555-L558),
// and SessionStart (L3515-L3520). WorktreeCreate's specific output is
// {hookEventName, worktreePath} (L5423-L5426) and does not accept
// watchPaths.
func isWatchPathsHook(hookType string) bool {
	switch hookType {
	case string(HookTypeSessionStart),
		string(HookTypeCwdChanged),
		string(HookTypeFileChanged):
		return true
	default:
		return false
	}
}
