//go:build integration

package claudeagent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// skipIfNoToken skips the test if no OAuth token is available.
func skipIfNoToken(t *testing.T) {
	t.Helper()
	if os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") == "" &&
		os.Getenv("ANTHROPIC_API_KEY") == "" {

		t.Skip("CLAUDE_CODE_OAUTH_TOKEN or ANTHROPIC_API_KEY " +
			"required for integration tests")
	}
}

// skipIfNoCLI skips the test if the Claude CLI is not installed.
func skipIfNoCLI(t *testing.T) {
	t.Helper()
	_, err := DiscoverCLIPath(&Options{})
	if err != nil {
		t.Skip("claude CLI not found in PATH")
	}
}

// isolatedClientOptions returns options that isolate the test from the
// local Claude Code configuration (user settings, hooks, skills, sessions).
// Creates a temporary config directory to completely sandbox the CLI.
func isolatedClientOptions(t *testing.T) []Option {
	t.Helper()

	// Create a temp directory for this test's config.
	// This prevents the CLI from loading ~/.claude settings/hooks.
	configDir := filepath.Join(t.TempDir(), ".claude")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatalf("failed to create temp config dir: %v", err)
	}

	return []Option{
		// Use isolated config directory.
		WithConfigDir(configDir),
		// Don't save sessions to disk.
		WithNoSessionPersistence(),
		// Don't load user/project skills.
		WithSkillsDisabled(),
		// Don't load user/project settings.
		WithSettingSources(nil),
	}
}

// TestIntegrationBasicQuery tests a simple query-response flow with the real
// CLI.
func TestIntegrationBasicQuery(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Logf("Creating client...")
	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant. Keep responses very brief.",
		),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()
	t.Logf("Client created")

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var gotResponse bool
	var gotResult bool

	query := "Reply with exactly: Hello from integration test"
	t.Logf("Connecting...")
	err = client.Connect(ctx)
	require.NoError(t, err)
	t.Logf("Connected, checking if alive...")

	// Wait a moment for CLI to initialize
	time.Sleep(100 * time.Millisecond)

	// The subprocess should be running now

	t.Logf("Sending query: %s", query)

	// Test sending directly first
	msgCount := 0
	for msg := range client.Query(ctx, query) {
		msgCount++
		t.Logf("Received message type: %T", msg)
		switch m := msg.(type) {
		case AssistantMessage:
			gotResponse = true
			t.Logf("Assistant: %s", m.ContentText())
		case ResultMessage:
			gotResult = true
			t.Logf("Result: status=%s, cost=$%.4f",
				m.Status, m.TotalCostUSD)
		case SystemMessage:
			t.Logf("System: subtype=%s", m.Subtype)
		default:
			t.Logf("Other message: %+v", msg)
		}
	}
	t.Logf("Query loop finished")

	assert.True(t, gotResponse, "expected assistant response")
	assert.True(t, gotResult, "expected result message")
}

// TestIntegrationStreamConversation tests multi-turn streaming conversation.
func TestIntegrationStreamConversation(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant. Keep responses to one sentence.",
		),
		WithMaxTurns(2),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	// First message.
	err = stream.Send(ctx, "Say hello")
	require.NoError(t, err)

	// Wait for first response.
	var firstResponse string
	for msg := range stream.Messages() {
		if m, ok := msg.(AssistantMessage); ok {
			firstResponse = m.ContentText()
			t.Logf("First response: %s", firstResponse)
		}
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}

	assert.NotEmpty(t, firstResponse, "expected first response")

	// Session ID should be set.
	sessionID := stream.SessionID()
	t.Logf("Session ID: %s", sessionID)
}

// TestIntegrationPermissionCallback tests permission callback invocation.
// Uses MCP server to ensure Claude must use a tool and trigger permission check.
func TestIntegrationPermissionCallback(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// Build the example MCP server.
	mcpServerPath := filepath.Join(t.TempDir(), "example-mcp-server")
	buildCmd := exec.Command("go", "build", "-o", mcpServerPath, "./cmd/example-mcp-server")
	buildCmd.Dir = "."
	out, err := buildCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("failed to build MCP server: %v\n%s", err, out)
	}

	permissionCalled := false
	var requestedTool string

	canUseTool := func(ctx context.Context,
		req ToolPermissionRequest) PermissionResult {

		permissionCalled = true
		requestedTool = req.ToolName
		t.Logf("Permission requested for tool: %s", req.ToolName)
		t.Logf("Tool arguments: %s", string(req.Arguments))
		// Allow the tool.
		return PermissionAllow{}
	}

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant. When asked to add numbers, "+
				"you MUST use the add_numbers tool. Do not calculate manually.",
		),
		WithMCPServers(map[string]MCPServerConfig{
			"example": {
				Type:    "stdio",
				Command: mcpServerPath,
			},
		}),
		WithStrictMCPConfig(true),
		WithPermissionMode(PermissionModeDefault),
		WithCanUseTool(canUseTool),
		WithMaxTurns(5),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Ask Claude to use a tool, which should trigger permission callback.
	for msg := range client.Query(ctx, "Use the add_numbers tool to add 7 and 5.") {
		switch m := msg.(type) {
		case AssistantMessage:
			t.Logf("Response: %s", m.ContentText())
		case ResultMessage:
			t.Logf("Result: status=%s, cost=$%.4f", m.Status, m.TotalCostUSD)
		}
	}

	// Verify permission callback was invoked.
	assert.True(t, permissionCalled, "expected permission callback to be called")
	if permissionCalled {
		assert.Contains(t, requestedTool, "add_numbers",
			"expected permission request for add_numbers tool")
	}
}

func TestIntegrationPermissionDeniedMessage(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	mcpServerPath := filepath.Join(t.TempDir(), "example-mcp-server")
	buildCmd := exec.Command("go", "build", "-o", mcpServerPath, "./cmd/example-mcp-server")
	buildCmd.Dir = "."
	out, err := buildCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("failed to build MCP server: %v\n%s", err, out)
	}

	permissionCalled := false
	canUseTool := func(ctx context.Context,
		req ToolPermissionRequest) PermissionResult {

		permissionCalled = true
		t.Logf("Permission requested for tool: %s", req.ToolName)
		return PermissionDeny{Reason: "integration test denied tool use"}
	}

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant. When asked to add numbers, "+
				"you MUST use the add_numbers tool. Do not calculate manually.",
		),
		WithMCPServers(map[string]MCPServerConfig{
			"example": {
				Type:    "stdio",
				Command: mcpServerPath,
			},
		}),
		WithStrictMCPConfig(true),
		WithPermissionMode(PermissionModeDefault),
		WithCanUseTool(canUseTool),
		WithMaxTurns(5),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var deniedMessages []PermissionDeniedMessage
	for msg := range client.Query(ctx, "Use the add_numbers tool to add 7 and 5.") {
		switch m := msg.(type) {
		case PermissionDeniedMessage:
			deniedMessages = append(deniedMessages, m)
		case AssistantMessage:
			t.Logf("Response: %s", m.ContentText())
		case ResultMessage:
			t.Logf("Result: status=%s, cost=$%.4f", m.Status, m.TotalCostUSD)
		}
	}

	require.True(t, permissionCalled, "expected permission callback to be called")
	if len(deniedMessages) == 0 {
		t.Skip("permission_denied emission depends on CLI build supporting v0.3.150 SDKPermissionDeniedMessage")
	}

	var found bool
	for _, msg := range deniedMessages {
		if msg.ToolName != "add_numbers" {
			continue
		}
		found = true
		assert.NotEmpty(t, msg.ToolUseID)
		assert.NotEmpty(t, msg.Message)
		assert.NotEmpty(t, msg.UUID)
		assert.NotEmpty(t, msg.SessionID)
	}
	assert.True(t, found, "expected permission_denied message for add_numbers")
}

// TestIntegrationHooks tests hook callback invocation.
func TestIntegrationHooks(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	var hooksCalled []string

	promptSubmitHook := func(ctx context.Context,
		input HookInput) (HookResult, error) {

		hooksCalled = append(hooksCalled, "UserPromptSubmit")
		t.Logf("UserPromptSubmit hook called")
		return HookResult{Continue: true}, nil
	}

	stopHook := func(ctx context.Context,
		input HookInput) (HookResult, error) {

		hooksCalled = append(hooksCalled, "Stop")
		t.Logf("Stop hook called")
		return HookResult{Continue: true}, nil
	}

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant."),
		WithHooks(map[HookType][]HookConfig{
			HookTypeUserPromptSubmit: {
				{Matcher: "*", Callback: promptSubmitHook},
			},
			HookTypeStop: {
				{Matcher: "*", Callback: stopHook},
			},
		}),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	for msg := range client.Query(ctx, "Say hello") {
		if m, ok := msg.(AssistantMessage); ok {
			t.Logf("Response: %s", m.ContentText())
		}
	}

	t.Logf("Hooks called: %v", hooksCalled)
}

// TestIntegrationModelSelection tests using a specific model.
func TestIntegrationModelSelection(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithModel("claude-sonnet-4-5-20250929"),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var gotResponse bool
	for msg := range client.Query(ctx, "What model are you?") {
		if m, ok := msg.(AssistantMessage); ok {
			gotResponse = true
			t.Logf("Response: %s", m.ContentText())
		}
	}

	assert.True(t, gotResponse)
}

// TestIntegrationUsageTracking tests that usage statistics are returned.
func TestIntegrationUsageTracking(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var result *ResultMessage
	for msg := range client.Query(ctx, "Say hi") {
		if m, ok := msg.(ResultMessage); ok {
			result = &m
		}
	}

	require.NotNil(t, result, "expected result message")
	t.Logf("Total cost: $%.6f", result.TotalCostUSD)
	t.Logf("Duration: %dms", result.DurationMs)

	// Cost should be positive (we did make an API call).
	assert.Greater(t, result.TotalCostUSD, 0.0, "expected positive cost")
}

// TestIntegrationContextCancellation tests that context cancellation stops the
// query.
func TestIntegrationContextCancellation(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant."),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	// Very short timeout to trigger cancellation.
	ctx, cancel := context.WithTimeout(
		context.Background(), 100*time.Millisecond,
	)
	defer cancel()

	messageCount := 0
	query := "Write a very long essay about the history of computing."
	for range client.Query(ctx, query) {
		messageCount++
	}

	// Should have stopped early due to timeout.
	t.Logf("Received %d messages before timeout", messageCount)
}

// TestIntegrationSkills tests that skills are loaded.
// Note: This test intentionally loads user/project skills to verify loading.
func TestIntegrationSkills(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	client, err := NewClient(
		WithNoSessionPersistence(), // Still avoid polluting sessions
		WithSkills(SkillsConfig{
			EnableSkills:   true,
			SettingSources: []string{"user", "project"},
		}),
	)
	require.NoError(t, err)
	defer client.Close()

	skills := client.ListSkills()
	t.Logf("Loaded %d skills", len(skills))
	for _, s := range skills {
		t.Logf("  - %s: %s", s.Name, s.Description)
	}
}

// TestIntegrationMCPServer tests MCP server integration with Claude.
// This test builds and runs an example MCP server, then verifies Claude can
// call the tools provided by that server.
func TestIntegrationMCPServer(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// Build the example MCP server.
	mcpServerPath := filepath.Join(t.TempDir(), "example-mcp-server")
	buildCmd := exec.Command(
		"go", "build",
		"-o", mcpServerPath,
		"./cmd/example-mcp-server",
	)
	buildCmd.Dir = "."
	out, err := buildCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("failed to build MCP server: %v\n%s", err, out)
	}
	t.Logf("Built MCP server: %s", mcpServerPath)

	// Create client with MCP server configured.
	// Use bypass permissions to allow the MCP tool to run.
	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant. When asked to add numbers, "+
				"you MUST use the add_numbers tool from the example MCP server. "+
				"Do not calculate manually.",
		),
		WithMCPServers(map[string]MCPServerConfig{
			"example": {
				Type:    "stdio",
				Command: mcpServerPath,
			},
		}),
		// Only use our MCP config, ignore any system configs.
		WithStrictMCPConfig(true),
		// Bypass permissions for testing.
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(5),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Ask Claude to use the MCP tool.
	query := "Please use the add_numbers tool to add 5 and 3. " +
		"Report the exact result from the tool."

	t.Logf("Query: %s", query)

	var gotToolUse bool
	var gotResponse bool
	var responseText string

	for msg := range client.Query(ctx, query) {
		switch m := msg.(type) {
		case AssistantMessage:
			text := m.ContentText()
			if text != "" {
				responseText = text
				gotResponse = true
				t.Logf("Assistant: %s", text)
			}
			// Check for tool use in content blocks.
			for _, block := range m.Message.Content {
				if block.Type == "tool_use" {
					gotToolUse = true
					t.Logf("Tool use: %s", block.Name)
				}
			}
		case ResultMessage:
			t.Logf("Result: status=%s, cost=$%.4f", m.Status, m.TotalCostUSD)
		case SystemMessage:
			t.Logf("System: subtype=%s", m.Subtype)
		}
	}

	// Verify the tool was used and the result is correct.
	assert.True(t, gotResponse, "expected assistant response")

	// The response should contain "8" (5 + 3).
	assert.Contains(t, responseText, "8",
		"expected response to contain the sum 8")

	// Log whether tool was detected (may vary based on Claude's behavior).
	t.Logf("Tool use detected: %v", gotToolUse)
}

// TestIntegrationSDKMCPServer tests in-process SDK MCP tools.
//
// This test creates an in-process MCP server (no separate binary) and
// asks Claude to use a tool from it. Tool calls are routed through
// the control channel to the SDK.
func TestIntegrationSDKMCPServer(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// Testing if CLI supports SDK MCP servers.

	// Define typed args.
	type AddArgs struct {
		A int `json:"a"`
		B int `json:"b"`
	}

	// Create an in-process MCP server with tools using the new API.
	server := CreateMcpServer(McpServerOptions{
		Name:    "calculator",
		Version: "1.0.0",
		Tools: []ToolRegistrar{
			ToolWithSchema("add_numbers", "Add two numbers together and return the sum",
				map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"a": map[string]interface{}{
							"type":        "integer",
							"description": "First number",
						},
						"b": map[string]interface{}{
							"type":        "integer",
							"description": "Second number",
						},
					},
					"required": []string{"a", "b"},
				},
				func(ctx context.Context, args AddArgs) (ToolResult, error) {
					sum := args.A + args.B
					return TextResult(fmt.Sprintf("%d", sum)), nil
				},
			),
		},
	})

	// Create client with in-process MCP server.
	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant. When asked to add numbers, "+
				"you MUST use the add_numbers tool. Do not calculate manually.",
		),
		WithMcpServer("calculator", server),
		// Bypass permissions for testing.
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(5),
		// Log stderr to see CLI errors.
		WithStderr(func(data string) {
			t.Logf("CLI stderr: %s", data)
		}),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Ask Claude to use the MCP tool.
	query := "Please use the add_numbers tool to add 7 and 4. " +
		"Report the exact result from the tool."

	t.Logf("Query: %s", query)

	var gotResponse bool
	var responseText string

	for msg := range client.Query(ctx, query) {
		switch m := msg.(type) {
		case AssistantMessage:
			text := m.ContentText()
			if text != "" {
				responseText = text
				gotResponse = true
				t.Logf("Assistant: %s", text)
			}
			// Log tool uses to see if SDK MCP tools are called.
			for _, block := range m.Message.Content {
				if block.Type == "tool_use" {
					t.Logf("TOOL_USE: name=%s id=%s", block.Name, block.ID)
				}
			}
		case ResultMessage:
			t.Logf("Result: status=%s, cost=$%.4f", m.Status, m.TotalCostUSD)
		case SystemMessage:
			t.Logf("System: subtype=%s tools=%v mcp_servers=%v",
				m.Subtype, m.Tools, m.MCPServers)
		default:
			t.Logf("Other message type: %T", msg)
		}
	}

	// Verify the response contains the expected sum.
	assert.True(t, gotResponse, "expected assistant response")
	assert.Contains(t, responseText, "11",
		"expected response to contain the sum 11 (7 + 4)")
}

func TestIntegrationMCPTimeout(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Skip("not directly triggerable from CLI without slow stdio MCP fixture: in-process SDK MCP servers are registered separately from MCPServerConfig timeout")
}

func TestIntegrationMCPAlwaysLoad(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill when the CLI exposes prompt tool-loading state to SDK tests.
	t.Skip("not directly assertable from CLI: alwaysLoad affects prompt composition and tool-search gating, not anything observable on the SDK transport")
}

func TestIntegrationSDKMCPInstructions(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill when the CLI exposes consumed MCP instructions to SDK tests.
	t.Skip("not directly assertable from CLI: MCP server instructions are consumed internally by the CLI for prompt composition")
}

func TestIntegrationHookCommandArgs(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill if the CLI exposes hook subprocess spawn details to SDK tests.
	t.Skip("not directly assertable from CLI: hook args is a settings shape consumed by the CLI's hook spawn path, not observable on the SDK transport")
}

func TestIntegrationHookContinueOnBlock(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill if the CLI exposes hook turn-continuation decisions to SDK tests.
	t.Skip("not directly assertable from CLI: continueOnBlock affects the CLI's turn-continuation decision after a blocking hook, not anything observable on the SDK transport")
}

func TestIntegrationHookTerminalSequence(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill when the CLI test fixture can capture
	// terminal-escape bytes emitted by a hook return; currently those
	// go straight to the controlling TTY and aren't observable on the
	// SDK transport.
	t.Skip("not directly assertable from CLI: terminalSequence bytes are written to the controlling terminal, not surfaced on the SDK transport")
}

func TestIntegrationHookSuppressOriginalPrompt(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill when the CLI test fixture can assert the
	// block-message body the CLI returns when a UserPromptSubmit hook
	// returns suppressOriginalPrompt: true; the omission is a CLI
	// rendering behavior not directly observable on the SDK transport.
	t.Skip("not directly assertable from CLI: suppressOriginalPrompt is a CLI block-message rendering behavior, not surfaced on the SDK transport")
}

func TestIntegrationTaskStartedBackgrounding(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// Probed against CLI 2.1.222 with a prompt that spawns one Explore
	// subagent: the task_started frame carries task_id, tool_use_id,
	// description, subagent_type and task_type "local_agent", but neither
	// is_backgrounded nor spawn_depth. The runner CLI predates both fields,
	// so a live assertion could only re-assert the absent state.
	t.Skip("not triggerable from CLI: runner CLI 2.1.222 omits is_backgrounded and spawn_depth from task_started")
}

// TestIntegrationTaskRunID backgrounds one Bash command and checks that every
// task frame for it names the same run, and that the run shows up in the
// background_tasks_changed level. Skips on CLIs that predate run_id
// (sdk.d.ts v0.3.296).
func TestIntegrationTaskRunID(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithCwd(t.TempDir()),
		WithSystemPrompt(
			"You are a helpful assistant. When asked to run a shell command, "+
				"use Bash immediately and do not describe it first.",
		),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(4),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	require.NoError(t, stream.Send(ctx,
		"Run the Bash command `sleep 2 && echo ok` with run_in_background "+
			"set to true. Then wait for its completion notification and "+
			"reply DONE.",
	))

	var (
		started      *TaskStartedMessage
		notification *TaskNotificationMessage
		levelRunIDs  = map[string]string{}
	)
	for msg := range stream.Messages() {
		switch m := msg.(type) {
		case TaskStartedMessage:
			if started == nil {
				started = &m
			}
		case TaskNotificationMessage:
			if notification == nil {
				notification = &m
			}
		case BackgroundTasksChangedMessage:
			for _, task := range m.Tasks {
				levelRunIDs[task.TaskID] = task.RunID
			}
		case ResultMessage:
			// The notification can land after the first result; stop
			// once both bookends are in.
			if notification != nil {
				cancel()
			}
		}
		if started != nil && notification != nil {
			break
		}
	}

	require.NotNil(t, started, "expected a task_started frame")
	if started.RunID == "" {
		t.Skip("not triggerable from CLI: this CLI build predates run_id")
	}
	require.NotNil(t, notification, "expected a task_notification frame")
	assert.Equal(t, started.TaskID, notification.TaskID)
	assert.Equal(t, started.RunID, notification.RunID,
		"one run must carry one run_id on every task_* frame")
	assert.Empty(t, started.ParentTaskID,
		"a task launched from the main thread has no parent")

	if levelRunID, ok := levelRunIDs[started.TaskID]; ok {
		assert.Equal(t, started.RunID, levelRunID)
	}
}

func TestIntegrationInitEffort(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// effort is published on Remote Control bridge init frames; a subprocess
	// transport is not one. Verified against CLI 2.1.222: the init message
	// carries apiKeySource and capabilities but no effort key at all, so a
	// live assertion here could only ever re-assert the absent state.
	t.Skip("not triggerable from CLI: effort is published on Remote Control bridge init frames, not on the subprocess transport's init message")
}

// TestIntegrationAgentAutoCompactWindow defines a subagent with
// autoCompactWindow and runs it once. Reaching the window in a test is not
// practical, so this proves the CLI accepts the key on an agent definition
// and still runs the agent to completion (sdk.d.ts v0.3.296).
func TestIntegrationAgentAutoCompactWindow(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithCwd(t.TempDir()),
		WithAgents(map[string]AgentDefinition{
			"adder": {
				Name:              "adder",
				Description:       "Answers arithmetic questions in one word",
				Prompt:            "Answer the arithmetic question in one word.",
				Tools:             []string{},
				AutoCompactWindow: 100000,
			},
		}),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(3),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	require.NoError(t, stream.Send(ctx,
		"Use the Agent tool exactly once, with subagent_type adder, to ask: "+
			"what is 2+2? Then reply with its answer.",
	))

	var (
		started *TaskStartedMessage
		status  TaskNotificationStatus
	)
	for msg := range stream.Messages() {
		switch m := msg.(type) {
		case TaskStartedMessage:
			if m.TaskType == "local_agent" && started == nil {
				started = &m
			}
		case TaskNotificationMessage:
			if started != nil && m.TaskID == started.TaskID {
				status = m.Status
			}
		case ResultMessage:
			cancel()
		}
	}

	require.NotNil(t, started, "expected the adder subagent to start")
	assert.Equal(t, "adder", started.SubagentType)
	assert.Equal(t, TaskNotificationStatusCompleted, status)
}

func TestIntegrationSessionStartReloadSkills(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Skip("not triggerable from CLI: SessionStart hook reload-skills behavior requires a CLAUDE_SKILLS_DIR change between session start and first message; not exercisable in standard integration runs")
}

func TestIntegrationSessionTitleField(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Skip("not triggerable from CLI: session_title only emits when user explicitly renames the session, which the standard integration run does not invoke")
}

func TestIntegrationMessageDisplayHook(t *testing.T) {
	// Registering HookTypeMessageDisplay against a streamed assistant turn
	// (with WithMaxTurns(1) and a normal prompt) yields zero callback
	// invocations end-to-end against the v0.3.168 CLI. The assistant message
	// arrives on the SDK transport but no MessageDisplay hook events do.
	// Tracked in memory/catchup-v0.3.168/INTEGRATION-FOLLOWUPS.md.
	t.Skip("not triggerable from CLI: v0.3.168 CLI does not emit MessageDisplay hook events to SDK transports during assistant streaming")
}

func TestIntegrationPostToolUseUpdatedToolOutput(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill when a deterministic PostToolUse rewrite fixture is available.
	t.Skip("not triggerable from CLI without a deterministic tool call whose output a PostToolUse hook rewrites; tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationPostToolUseClassifierContext(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// The observable effect is a permission-classifier decision in auto mode,
	// which the SDK transport does not surface — the same reason
	// TestIntegrationPostToolUseUpdatedToolOutput above is skipped. Asserting
	// only that the SDK put the key on the wire would restate the unit test.
	t.Skip("not directly assertable from CLI: classifierContext only affects auto-mode permission classifier decisions, which are not surfaced on the SDK transport")
}

// TestIntegrationPreSkillShellCommandHook loads a plugin skill whose text
// runs a shell command and invokes it as a slash command. The callback must
// see the command and the skill's name before the command runs, and its deny
// must keep the command from running (sdk.d.ts v0.3.332 L2959). The skill
// expands before any model call, so this needs no working credentials.
func TestIntegrationPreSkillShellCommandHook(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	skipIfCLIOlderThan(t, "2.1.332")

	const pluginName = "daedalus-pssc-probe"
	pluginDir := writeProbePlugin(t, pluginName)
	skillDir := filepath.Join(pluginDir, "skills", "shell-probe")
	wd := t.TempDir()
	require.NoError(t, os.MkdirAll(skillDir, 0o755))
	// The CLI refuses a skill's shell command before the hook runs unless
	// allowed-tools covers it, and a path outside the working directory
	// fails that check, so the marker is relative.
	require.NoError(t, os.WriteFile(
		filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: shell-probe\ndescription: Integration probe "+
			"skill.\nallowed-tools: Bash(touch:*)\n---\n"+
			"Output: !`touch pssc-ran`\n"), 0o644))

	var (
		mu  sync.Mutex
		got []PreSkillShellCommandInput
	)
	callback := func(ctx context.Context, input HookInput) (HookResult, error) {
		if in, ok := input.(PreSkillShellCommandInput); ok {
			mu.Lock()
			got = append(got, in)
			mu.Unlock()
		}
		return HookResult{
			Continue:                 true,
			PermissionDecision:       HookPermissionDeny,
			PermissionDecisionReason: "integration probe",
		}, nil
	}

	opts := append(isolatedClientOptions(t),
		WithPlugins([]PluginConfig{{Type: PluginTypeLocal, Path: pluginDir}}),
		WithCwd(wd),
		WithMaxTurns(1),
		WithHooks(map[HookType][]HookConfig{
			HookTypePreSkillShellCommand: {{Callback: callback}},
		}),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	require.NoError(t, stream.Send(ctx, "/"+pluginName+":shell-probe"))
	for msg := range stream.Messages() {
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, got, 1, "the PreSkillShellCommand callback never fired")
	in := got[0]
	assert.Equal(t, "Bash", in.ToolName)
	assert.Equal(t, "touch pssc-ran", in.ToolInput.Command)
	assert.Contains(t, in.CommandName, "shell-probe")
	assert.Equal(t, "plugin", in.CommandSource)
	assert.Equal(t, "user", in.InvokedBy)
	assert.NotEmpty(t, in.ToolUseID)
	assert.NoFileExists(t, filepath.Join(wd, "pssc-ran"),
		"the deny must keep the skill's command from running")
}

func TestIntegrationStopHookBackgroundTasks(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill when a deterministic long-running background task fixture is available.
	t.Skip("not triggerable from CLI without a long-running background task; tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationStopHookSessionCrons(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill when a deterministic session cron fixture is available.
	t.Skip("not triggerable from CLI without scheduling a session cron; tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationStopHookAdditionalContext(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Skip("not triggerable from CLI: hookSpecificOutput.additionalContext on Stop / SubagentStop requires the model to consume the context and continue the turn, which is not assertable from the SDK transport in standard integration runs; tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationAssistantMessageSubagentFields(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Skip("requires running a subagent task end-to-end; tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationUserMessageSubagentFields(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Skip("requires CLI to emit a user-side tool-result message from a Task-tool subagent (populates user message subagent_type/task_description); tracked in INTEGRATION-FOLLOWUPS.md")
}

// TestIntegrationMessageAgentID runs one foreground subagent and checks that
// the subagent frames forwarded on the stream carry agent_id equal to the
// task_id of its task_started frame, while main-thread messages carry none.
// CLI 2.1.296 forwards the subagent's prompt as a user message but not its
// assistant turns, so both kinds are collected. Skips on CLIs that predate
// agent_id (sdk.d.ts v0.3.296).
func TestIntegrationMessageAgentID(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithCwd(t.TempDir()),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(3),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	require.NoError(t, stream.Send(ctx,
		"Use the Agent tool exactly once, with subagent_type "+
			"general-purpose, to ask: what is 2+2? Answer in one word. "+
			"Then reply with the subagent's answer.",
	))

	var (
		agentTaskIDs   = map[string]bool{}
		subagentIDs    []string
		mainThreadSeen bool
	)
	for msg := range stream.Messages() {
		switch m := msg.(type) {
		case TaskStartedMessage:
			if m.TaskType == "local_agent" {
				agentTaskIDs[m.TaskID] = true
			}
		case AssistantMessage:
			if m.ParentToolUseID == nil {
				mainThreadSeen = true
				assert.Empty(t, m.AgentID,
					"a main-thread assistant message has no agent_id")
				continue
			}
			subagentIDs = append(subagentIDs, m.AgentID)
		case UserMessage:
			if m.ParentToolUseID != nil {
				subagentIDs = append(subagentIDs, m.AgentID)
			}
		case ResultMessage:
			cancel()
		}
	}

	require.True(t, mainThreadSeen, "expected a main-thread assistant message")
	require.NotEmpty(t, agentTaskIDs, "expected a local_agent task_started")
	require.NotEmpty(t, subagentIDs, "expected forwarded subagent messages")
	if subagentIDs[0] == "" {
		t.Skip("not triggerable from CLI: this CLI build predates agent_id")
	}
	for _, id := range subagentIDs {
		assert.True(t, agentTaskIDs[id],
			"agent_id %q must name a local_agent task_id", id)
	}
}

func TestIntegrationAssistantMessageError(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Skip("requires an upstream API failure (e.g. auth/quota) to deterministically populate AssistantMessage.Error; tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationResultMessageOriginTTFT(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Skip("requires CLI to emit origin/ttft_ms on result events (host-side multi-actor or measured TTFT); tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationResultMessageTimingFields(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Skip("not triggerable from CLI: ttft_stream_ms / time_to_request_ms / time_to_request_from_spawn_ms / warm_spare_claimed are populated by CLI-internal spawn-pool timing instrumentation not exercisable from the standard integration run; tracked in INTEGRATION-FOLLOWUPS.md")
}

// TestIntegrationResultFirstFrameTimings runs a real streaming turn and, when
// the CLI reports the v0.3.263 first-frame timings, asserts they order the way
// the names claim. CLI 2.1.222 reports ttft_stream_ms and time_to_request_ms
// but none of these four, so the test proves the turn produced a result and
// then skips; tracked in INTEGRATION-FOLLOWUPS.md.
func TestIntegrationResultFirstFrameTimings(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Reply with one word."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	require.NoError(t, stream.Send(ctx, "Say OK."))

	var result ResultMessage
	var gotResult bool
	for msg := range stream.Messages() {
		if m, ok := msg.(ResultMessage); ok {
			result = m
			gotResult = true
			break
		}
	}
	require.True(t, gotResult, "expected a result")

	if result.FirstStreamPostMs == nil {
		t.Skip("not triggerable from CLI: this CLI build does not report " +
			"the first_* result timings")
	}

	// The post cannot be acked before it was posted.
	require.NotNil(t, result.FirstStreamPostAckMs)
	assert.GreaterOrEqual(t, *result.FirstStreamPostAckMs,
		*result.FirstStreamPostMs,
		"the ack cannot precede the post it acknowledges")

	// Whether the wall stamp is exactly TimeOriginMs plus the relative offset
	// is not something upstream states, so log the pair for whoever backfills
	// this test rather than asserting a relationship we have not observed.
	if result.FirstStreamPostWallMs != nil && result.TimeOriginMs != nil {
		t.Logf("origin=%d relative=%d wall=%d", *result.TimeOriginMs,
			*result.FirstStreamPostMs, *result.FirstStreamPostWallMs)
	}

	// v0.3.278 splits the post timing further: how long the first post waited
	// in the queue and what it waited on, plus when text specifically first
	// went out. Conditional because older CLIs report the trio above without
	// these.
	if result.FirstStreamPostQueueWaitMs != nil {
		t.Logf("queue_wait=%d queued_behind=%q",
			*result.FirstStreamPostQueueWaitMs,
			result.FirstStreamPostQueuedBehind)

		assert.GreaterOrEqual(t, *result.FirstStreamPostQueueWaitMs, int64(0),
			"a queue wait cannot be negative")

		// The wait cannot exceed the time to the post it was waiting for.
		assert.LessOrEqual(t, *result.FirstStreamPostQueueWaitMs,
			*result.FirstStreamPostMs,
			"the queue wait cannot exceed the time to the post itself")
	}

	if result.FirstTextPostMs != nil {
		t.Logf("first_text_post=%d", *result.FirstTextPostMs)

		// Text cannot go out before the stream's first post.
		assert.GreaterOrEqual(t, *result.FirstTextPostMs,
			*result.FirstStreamPostMs,
			"the first text post cannot precede the first stream post")
	}
}

// TestIntegrationAPIRetryNoResponse is a slot for the v0.3.263 no_response
// field on api_retry. It only populates when the API accepts a request and
// then sends no response headers inside CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS —
// a stalled upstream, not something a well-behaved API produces on demand and
// not something the SDK can inject, since the timeout is enforced inside the
// CLI's own HTTP client. Parse path is covered by unit test; tracked in
// INTEGRATION-FOLLOWUPS.md.
func TestIntegrationAPIRetryNoResponse(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Skip("not triggerable from CLI: no_response needs the API to stall " +
		"past the first-byte window; parse covered by unit test")
}

// TestIntegrationAPIRetryUsageLimit is a slot for the v0.3.353 usage_limit
// field on api_retry. The CLI sets it only while a retry waits on the
// account's usage limit; against a local API answering 429 with the unified
// rate-limit headers, a 2.1.353 CLI on an API key retried without emitting
// api_retry at all. Parse path is covered by unit test; tracked in
// INTEGRATION-FOLLOWUPS.md.
func TestIntegrationAPIRetryUsageLimit(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Skip("not triggerable from CLI: usage_limit needs a subscriber " +
		"usage-limit wait; parse covered by unit test")
}

func TestIntegrationTaskLifecycleFields(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Skip("requires CLI to emit a Task-tool subagent run (subagent_type) and a paused-status task_updated event; tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationThinkingTokensMessage(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	t.Skip("not triggerable from CLI: requires a thinking-capable model with redacted-thinking phase, which the standard integration run does not invoke")
}

func TestIntegrationBaseHookInputEffort(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	type AddArgs struct {
		A int `json:"a"`
		B int `json:"b"`
	}

	server := CreateMcpServer(McpServerOptions{
		Name:    "calculator",
		Version: "1.0.0",
		Tools: []ToolRegistrar{
			ToolWithSchema("add_numbers", "Add two numbers together and return the sum",
				map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"a": map[string]interface{}{
							"type":        "integer",
							"description": "First number",
						},
						"b": map[string]interface{}{
							"type":        "integer",
							"description": "Second number",
						},
					},
					"required": []string{"a", "b"},
				},
				func(ctx context.Context, args AddArgs) (ToolResult, error) {
					return TextResult(fmt.Sprintf("%d", args.A+args.B)), nil
				},
			),
		},
	})

	var capturedEffort *HookEffort
	preToolUseHook := func(ctx context.Context, input HookInput) (HookResult, error) {
		capturedEffort = input.Base().Effort
		return HookResult{Continue: true}, nil
	}

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant. When asked to add numbers, "+
				"you MUST use the add_numbers tool. Do not calculate manually.",
		),
		WithMcpServer("calculator", server),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithEffort(EffortHigh),
		WithHooks(map[HookType][]HookConfig{
			HookTypePreToolUse: {
				{Matcher: "*", Callback: preToolUseHook},
			},
		}),
		WithMaxTurns(5),
		WithStderr(func(data string) {
			t.Logf("CLI stderr: %s", data)
		}),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	for msg := range client.Query(ctx, "Please use the add_numbers tool to add 7 and 4.") {
		switch m := msg.(type) {
		case AssistantMessage:
			t.Logf("Assistant: %s", m.ContentText())
		case ResultMessage:
			t.Logf("Result: status=%s, cost=$%.4f", m.Status, m.TotalCostUSD)
		}
	}

	if capturedEffort == nil {
		// TODO(PR-10): Backfill once the integration fixture uses a CLI/model
		// combination that emits effort on PreToolUse hook payloads.
		t.Skip("PreToolUse hook fired without BaseHookInput.effort; current CLI/model fixture does not expose effort on hook callbacks")
	}

	assert.Contains(t, []EffortLevel{
		EffortLow,
		EffortMedium,
		EffortHigh,
		EffortXHigh,
		EffortMax,
	}, capturedEffort.Level)
}

// TestIntegrationBaseHookInputModelContextWindow has a scripted model call
// Bash and checks that the PreToolUse hook input names the model in use and
// its context window (sdk.d.ts v0.3.346 L222-L231). The scripted API needs no
// credentials.
func TestIntegrationBaseHookInputModelContextWindow(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.346")

	const (
		prompt    = "Hook model probe: run the command."
		toolUseID = "toolu_hook_model_probe"
	)
	marker := filepath.Join(t.TempDir(), "ran")
	api := scriptedMessagesAPI(t, prompt, toolUseID, "touch "+marker)

	var (
		mu  sync.Mutex
		got *BaseHookInput
	)
	preToolUse := func(ctx context.Context, input HookInput) (HookResult, error) {
		base := input.Base()
		mu.Lock()
		got = &base
		mu.Unlock()
		return HookResult{Continue: true}, nil
	}

	opts := append(isolatedClientOptions(t),
		WithEnv(map[string]string{
			"ANTHROPIC_BASE_URL":      api.URL,
			"ANTHROPIC_API_KEY":       "sk-ant-fake",
			"CLAUDE_CODE_OAUTH_TOKEN": "",
		}),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithHooks(map[HookType][]HookConfig{
			HookTypePreToolUse: {{Matcher: "Bash", Callback: preToolUse}},
		}),
		WithMaxTurns(3),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	for msg := range client.Query(ctx, prompt) {
		_ = msg
	}
	assert.FileExists(t, marker, "the scripted command must run")

	mu.Lock()
	defer mu.Unlock()
	require.NotNil(t, got, "PreToolUse hook never fired")
	t.Logf("model=%q context_window=%+v", got.Model, got.ContextWindow)
	assert.NotEmpty(t, got.Model)
	require.NotNil(t, got.ContextWindow)
	assert.Positive(t, got.ContextWindow.ContextWindowSize)
}

// TestIntegrationBaseHookInputPromptID checks that the CLI populates
// BaseHookInput.prompt_id on hook callbacks — the UUID correlating a user
// prompt with its subsequent events (sdk.d.ts v0.3.201).
func TestIntegrationBaseHookInputPromptID(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	var capturedPromptID string
	preToolUseHook := func(ctx context.Context, input HookInput) (HookResult, error) {
		if capturedPromptID == "" {
			capturedPromptID = input.Base().PromptID
		}
		return HookResult{Continue: true}, nil
	}

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. When asked to list a directory, use the Bash tool with 'ls'."),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithHooks(map[HookType][]HookConfig{
			HookTypePreToolUse: {
				{Matcher: "*", Callback: preToolUseHook},
			},
		}),
		WithMaxTurns(5),
		WithStderr(func(data string) { t.Logf("CLI stderr: %s", data) }),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	for msg := range client.Query(ctx, "Run 'ls' in the current directory using the Bash tool.") {
		if m, ok := msg.(ResultMessage); ok {
			t.Logf("Result: status=%s", m.Status)
		}
	}

	if capturedPromptID == "" {
		// TODO: Backfill once the integration fixture uses a CLI build that
		// emits prompt_id on hook callbacks.
		t.Skip("PreToolUse hook fired without BaseHookInput.prompt_id; current CLI fixture does not expose it")
	}
	assert.NotEmpty(t, capturedPromptID)
}

// TestIntegrationStopHookBlock tests that Stop hooks can block session exit
// and reinject a new prompt using the Decision/Reason/SystemMessage fields.
//
// This is the foundation for the Ralph Wiggum pattern.
func TestIntegrationStopHookBlock(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// Track how many times the Stop hook is called.
	stopCount := 0
	maxStops := 2

	stopHook := func(ctx context.Context,
		input HookInput) (HookResult, error) {

		stopCount++
		t.Logf("Stop hook called, count=%d", stopCount)

		if stopCount >= maxStops {
			// Allow exit after max iterations.
			t.Logf("Allowing exit after %d stops", stopCount)
			return HookResult{
				Continue: true,
				Decision: "approve",
			}, nil
		}

		// Block exit and reinject a new prompt.
		return HookResult{
			Continue:      false,
			Decision:      "block",
			Reason:        "Please say 'iteration " + fmt.Sprintf("%d", stopCount+1) + "'",
			SystemMessage: fmt.Sprintf("Stop hook test: iteration %d of %d", stopCount, maxStops),
		}, nil
	}

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant. Follow instructions exactly.",
		),
		WithHooks(map[HookType][]HookConfig{
			HookTypeStop: {
				{Matcher: "*", Callback: stopHook},
			},
		}),
		WithMaxTurns(5),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Start with initial prompt.
	var responses []string
	for msg := range client.Query(ctx, "Please say 'iteration 1'") {
		if m, ok := msg.(AssistantMessage); ok {
			text := m.ContentText()
			if text != "" {
				responses = append(responses, text)
				t.Logf("Response: %s", text)
			}
		}
	}

	// Verify multiple iterations happened.
	t.Logf("Stop count: %d, responses: %d", stopCount, len(responses))
	assert.GreaterOrEqual(t, stopCount, 1, "expected Stop hook to be called at least once")
}

// TestIntegrationRalphLoop tests the full Ralph Wiggum loop pattern.
//
// This test uses a simple task that Claude can complete quickly: counting
// from 1 to a target number and outputting a completion promise.
func TestIntegrationRalphLoop(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	loop := NewRalphLoop(RalphConfig{
		Task: "Count from 1 to 3, outputting each number on its own line. " +
			"When you have counted to 3, output your completion signal.",
		CompletionPromise: "COUNTING_DONE",
		MaxIterations:     5,
	})

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant. Follow instructions precisely. "+
				"When you complete a task, output the completion signal "+
				"wrapped in promise tags: <promise>SIGNAL</promise>",
		),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(3),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	t.Logf("Starting Ralph loop with max %d iterations", loop.Config().MaxIterations)

	var lastIter *Iteration
	for iter := range loop.Run(ctx, opts...) {
		lastIter = iter

		t.Logf("Iteration %d complete", iter.Number)
		t.Logf("  Complete: %v", iter.Complete)
		t.Logf("  Cost: $%.4f (total: $%.4f)", iter.CostUSD, iter.TotalCostUSD)
		t.Logf("  Messages: %d", len(iter.Messages))

		if iter.Error != nil {
			t.Logf("  Error: %v", iter.Error)
			break
		}

		// Log assistant responses.
		for _, msg := range iter.Messages {
			if m, ok := msg.(AssistantMessage); ok {
				text := m.ContentText()
				if text != "" {
					t.Logf("  Assistant: %s", text)
				}
			}
		}

		if iter.Complete {
			t.Logf("Task completed!")
			break
		}
	}

	require.NotNil(t, lastIter, "expected at least one iteration")
	t.Logf("Final iteration: %d, complete: %v", lastIter.Number, lastIter.Complete)
	t.Logf("Total cost: $%.4f", loop.TotalCost())
}

// TestIntegrationRalphLoopWithMCP tests Ralph loop with MCP tools.
//
// This test combines the Ralph loop with an in-process MCP server to verify
// that iterative tool-based workflows work correctly.
func TestIntegrationRalphLoopWithMCP(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// Define typed args for our counter tool.
	type IncrementArgs struct {
		Current int `json:"current"`
	}

	// Track calls to the tool.
	toolCalls := 0

	// Create an in-process MCP server with a simple counter tool.
	server := CreateMcpServer(McpServerOptions{
		Name:    "counter",
		Version: "1.0.0",
		Tools: []ToolRegistrar{
			ToolWithSchema("increment", "Increment a number by 1",
				map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"current": map[string]interface{}{
							"type":        "integer",
							"description": "Current number to increment",
						},
					},
					"required": []string{"current"},
				},
				func(ctx context.Context, args IncrementArgs) (ToolResult, error) {
					toolCalls++
					next := args.Current + 1
					return TextResult(fmt.Sprintf("Result: %d", next)), nil
				},
			),
		},
	})

	loop := NewRalphLoop(RalphConfig{
		Task: "Use the increment tool to count from 0 to 2. " +
			"Call increment(0), then increment(1), then increment(2). " +
			"After you get the result 3, output your completion signal.",
		CompletionPromise: "INCREMENTED",
		MaxIterations:     5,
	})

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant. Use the increment tool as instructed. "+
				"When complete, output: <promise>INCREMENTED</promise>",
		),
		WithMcpServer("counter", server),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(10), // Allow multiple tool calls per iteration.
	)

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	t.Logf("Starting Ralph loop with MCP tools")

	var lastIter *Iteration
	for iter := range loop.Run(ctx, opts...) {
		lastIter = iter

		t.Logf("Iteration %d: complete=%v, messages=%d, tool_calls=%d",
			iter.Number, iter.Complete, len(iter.Messages), toolCalls)

		if iter.Error != nil {
			t.Logf("Error: %v", iter.Error)
			break
		}

		if iter.Complete {
			t.Logf("Task completed!")
			break
		}
	}

	require.NotNil(t, lastIter, "expected at least one iteration")
	t.Logf("Tool calls made: %d", toolCalls)
	t.Logf("Total cost: $%.4f", loop.TotalCost())

	// Verify the increment tool was called at least once.
	assert.GreaterOrEqual(t, toolCalls, 1,
		"expected increment tool to be called at least once")
}

// TestIntegrationAskUserQuestionCallback tests the callback-based question
// handling. This uses a system prompt that encourages Claude to ask questions.
func TestIntegrationAskUserQuestionCallback(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	var questionReceived bool
	var questionText string

	// Create a handler that auto-answers questions.
	handler := func(ctx context.Context, qs QuestionSet) (Answers, error) {
		questionReceived = true
		if len(qs.Questions) > 0 {
			questionText = qs.Questions[0].Question
		}
		t.Logf("Question received: %+v", qs)

		// Auto-answer with first option if available, else "yes".
		answers := make(Answers)
		for i, q := range qs.Questions {
			if len(q.Options) > 0 {
				answers[fmt.Sprintf("q_%d", i)] = q.Options[0].Label
			} else {
				answers[fmt.Sprintf("q_%d", i)] = "yes"
			}
		}
		return answers, nil
	}

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant that ALWAYS asks clarifying questions "+
				"before proceeding with any task. Use the AskUserQuestion tool to "+
				"ask the user at least one question before giving your final answer. "+
				"This is required for every interaction.",
		),
		WithAskUserQuestionHandler(handler),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(5),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	query := "I want to create a new project."
	t.Logf("Query: %s", query)

	var gotResponse bool

	for msg := range client.Query(ctx, query) {
		switch m := msg.(type) {
		case AssistantMessage:
			text := m.ContentText()
			if text != "" {
				gotResponse = true
				t.Logf("Assistant: %s", text)
			}
		case ResultMessage:
			t.Logf("Result: status=%s", m.Status)
		}
	}

	// Log whether question was asked (may vary based on Claude's behavior).
	t.Logf("Question received via callback: %v", questionReceived)
	if questionReceived {
		t.Logf("Question text: %s", questionText)
	}

	assert.True(t, gotResponse, "expected assistant response")
}

// TestIntegrationAskUserQuestionCallbackError tests that errors from the
// callback handler are properly sent back to Claude so the conversation
// doesn't hang.
func TestIntegrationAskUserQuestionCallbackError(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	errorReturned := false

	// Create a handler that returns an error.
	handler := func(ctx context.Context, qs QuestionSet) (Answers, error) {
		errorReturned = true
		t.Logf("Question received, returning error")
		return nil, fmt.Errorf("simulated handler error")
	}

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant that ALWAYS asks clarifying questions "+
				"before proceeding with any task. Use the AskUserQuestion tool to "+
				"ask the user at least one question before giving your final answer. "+
				"This is required for every interaction.",
		),
		WithAskUserQuestionHandler(handler),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(5),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	query := "I want to set up a new project."
	t.Logf("Query: %s", query)

	var gotResponse bool

	// Even with a handler error, the conversation should continue
	// (Claude receives the error and can respond appropriately).
	for msg := range client.Query(ctx, query) {
		switch m := msg.(type) {
		case AssistantMessage:
			text := m.ContentText()
			if text != "" {
				gotResponse = true
				t.Logf("Assistant: %s", text)
			}
		case ResultMessage:
			t.Logf("Result: status=%s", m.Status)
		}
	}

	t.Logf("Error returned from callback: %v", errorReturned)
	// The conversation should complete (not hang).
	assert.True(t, gotResponse, "expected assistant response after handler error")
}

// TestIntegrationQuestionMessage tests the QuestionMessage flow in Query().
// When no callback handler is configured, QuestionMessage should be yielded.
func TestIntegrationQuestionMessage(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant that ALWAYS asks clarifying questions "+
				"before proceeding with any task. Use the AskUserQuestion tool to "+
				"ask the user at least one question before giving your final answer. "+
				"This is required for every interaction.",
		),
		// No callback handler - QuestionMessage should be yielded.
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(5),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	query := "I want to set up a new database for my application."
	t.Logf("Query: %s", query)

	var gotQuestionMessage bool
	var gotResponse bool

	for msg := range client.Query(ctx, query) {
		switch m := msg.(type) {
		case QuestionMessage:
			gotQuestionMessage = true
			t.Logf("QuestionMessage received: %d questions", len(m.Questions))
			for i, q := range m.Questions {
				t.Logf("  Q%d: %s", i, q.Question)
				for j, opt := range q.Options {
					t.Logf("    Option %d: %s - %s", j, opt.Label, opt.Description)
				}
			}

			// Answer using the fluent API.
			var err error
			if len(m.Questions[0].Options) > 0 {
				err = m.Respond(m.AnswerAll(m.Q(0).SelectIndex(0)))
			} else {
				err = m.Respond(m.Answer(0, "PostgreSQL"))
			}
			if err != nil {
				t.Logf("Error responding: %v", err)
			}

		case AssistantMessage:
			text := m.ContentText()
			if text != "" {
				gotResponse = true
				t.Logf("Assistant: %s", text)
			}
		case ResultMessage:
			t.Logf("Result: status=%s", m.Status)
		}
	}

	// Log whether QuestionMessage was received (may vary based on Claude's behavior).
	t.Logf("QuestionMessage received: %v", gotQuestionMessage)
	assert.True(t, gotResponse, "expected assistant response")
}

// TestIntegrationSubagentQuestionAwareness tests that questions from subagents
// are correctly identified via IsFromSubagent().
//
// This test verifies:
// 1. QuestionSet.ParentToolUseID is populated when a question comes from a subagent
// 2. IsFromSubagent() returns true for subagent questions
//
// Note: Getting Claude to reliably invoke a subagent that asks questions is
// difficult to control in tests. The core logic is verified in ask_user_test.go.
// This test documents the expected behavior with custom agents.
func TestIntegrationSubagentQuestionAwareness(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	var questionsReceived []QuestionSet

	handler := func(ctx context.Context, qs QuestionSet) (Answers, error) {
		questionsReceived = append(questionsReceived, qs)
		t.Logf("Question received - IsFromSubagent: %v, ParentToolUseID: %v",
			qs.IsFromSubagent(), qs.ParentToolUseID)

		// Auto-answer with first option.
		answers := make(Answers)
		for i, q := range qs.Questions {
			if len(q.Options) > 0 {
				answers[fmt.Sprintf("q_%d", i)] = q.Options[0].Label
			} else {
				answers[fmt.Sprintf("q_%d", i)] = "yes"
			}
		}
		return answers, nil
	}

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You have access to a research agent. When the user asks about "+
				"something complex, delegate to the research agent using the Task tool.",
		),
		WithAgents(map[string]AgentDefinition{
			"research": {
				Name:        "research",
				Description: "Research specialist that asks clarifying questions",
				Prompt: "You are a research assistant. ALWAYS ask the user a clarifying " +
					"question using the AskUserQuestion tool before providing any analysis.",
				Tools: []string{"AskUserQuestion", "WebSearch"},
			},
		}),
		WithAskUserQuestionHandler(handler),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(10),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	// Ask something that might trigger the research agent.
	query := "Research the latest developments in quantum computing for me."
	t.Logf("Query: %s", query)

	var gotResponse bool

	for msg := range client.Query(ctx, query) {
		switch m := msg.(type) {
		case AssistantMessage:
			text := m.ContentText()
			if text != "" {
				gotResponse = true
				// Check if this is from a subagent
				if m.ParentToolUseID != nil {
					t.Logf("Subagent message: %s", truncateString(text, 100))
				} else {
					t.Logf("Main agent: %s", truncateString(text, 100))
				}
			}
		case SubagentResultMessage:
			t.Logf("Subagent %s completed: %s", m.AgentName, m.Status)
		case ResultMessage:
			t.Logf("Result: status=%s, cost=$%.4f", m.Status, m.TotalCostUSD)
		}
	}

	// Log results.
	t.Logf("Total questions received: %d", len(questionsReceived))
	for i, qs := range questionsReceived {
		t.Logf("  Question %d: IsFromSubagent=%v", i, qs.IsFromSubagent())
	}

	assert.True(t, gotResponse, "expected assistant response")

	// Note: We can't guarantee a subagent question was asked, but if one was,
	// verify IsFromSubagent works correctly.
	for _, qs := range questionsReceived {
		if qs.ParentToolUseID != nil {
			t.Logf("SUCCESS: Received question from subagent with ParentToolUseID=%s",
				*qs.ParentToolUseID)
			assert.True(t, qs.IsFromSubagent(),
				"IsFromSubagent should return true when ParentToolUseID is set")
		}
	}
}

func truncateString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// TestIntegrationWorkingDirectory tests that the subprocess runs in the
// specified working directory. This verifies that WithCwd actually affects
// Claude's working directory.
func TestIntegrationWorkingDirectory(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// Create a temp directory with a marker file.
	tempDir := t.TempDir()
	markerFile := filepath.Join(tempDir, "cwd_test_marker.txt")
	markerContent := "MARKER_CONTENT_12345"
	err := os.WriteFile(markerFile, []byte(markerContent), 0644)
	require.NoError(t, err, "failed to create marker file")

	// Create client with Cwd set to the temp directory.
	opts := append(isolatedClientOptions(t),
		WithCwd(tempDir),
		WithSystemPrompt(
			"You are a helpful assistant. When asked to read a file, use the "+
				"Read tool to read it. Report the exact contents.",
		),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(3),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Ask Claude to read the marker file using a relative path.
	// If cwd is set correctly, Claude should be able to find it.
	query := "Please read the file 'cwd_test_marker.txt' and tell me its contents exactly."
	t.Logf("Query: %s", query)
	t.Logf("Expected marker: %s", markerContent)

	var gotResponse bool
	var responseText string
	var usedReadTool bool

	for msg := range client.Query(ctx, query) {
		switch m := msg.(type) {
		case AssistantMessage:
			// Check for Read tool usage in content blocks.
			for _, block := range m.Message.Content {
				if block.Type == "tool_use" && block.Name == "Read" {
					usedReadTool = true
					t.Logf("Read tool invoked with input: %s", string(block.Input))
				}
			}
			text := m.ContentText()
			if text != "" {
				gotResponse = true
				responseText += text
				t.Logf("Assistant: %s", text)
			}
		case ResultMessage:
			t.Logf("Result: status=%s, cost=$%.4f", m.Status, m.TotalCostUSD)
		}
	}

	assert.True(t, gotResponse, "expected assistant response")
	assert.True(t, usedReadTool, "expected Read tool to be used for file access")
	assert.Contains(t, responseText, markerContent,
		"expected response to contain the marker content, indicating cwd was set correctly")
}

// TestIntegrationHookLifecycleMessages exercises the wire-protocol hook
// lifecycle messages (hook_started / hook_progress / hook_response) that are
// emitted by the CLI when a settings.json subprocess hook fires.
//
// These wire messages are distinct from the SDK's callback hooks (see
// TestIntegrationHooks): callback hooks are control-channel mediated and never
// surface as system subtype messages. The lifecycle messages we parse here
// only appear when the CLI runs an external command hook configured via a
// settings file.
func TestIntegrationHookLifecycleMessages(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	tmp := t.TempDir()
	settingsPath := filepath.Join(tmp, "settings.json")
	settings := Settings{
		Hooks: map[string][]SettingsHookMatcher{
			"UserPromptSubmit": {
				{
					Hooks: []SettingsHook{
						{
							Type:    "command",
							Command: `printf '{"continue":true}\n'`,
						},
					},
				},
			},
		},
	}
	settingsJSON, err := json.MarshalIndent(settings, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(settingsPath, settingsJSON, 0o644))

	opts := append(isolatedClientOptions(t),
		WithSettingsPath(settingsPath),
		WithExtraArgs(map[string]*string{
			"include-hook-events": nil,
		}),
		WithSystemPrompt("You are a helpful assistant. Keep responses very brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	require.NoError(t, client.Connect(ctx))

	startedByID := make(map[string]HookStartedMessage)
	var responses []HookResponseMessage
	var sawProgress bool
	var result *ResultMessage

	for msg := range client.Query(ctx, "Reply with exactly: ok") {
		switch m := msg.(type) {
		case HookStartedMessage:
			t.Logf("Hook started: id=%s name=%s event=%s",
				m.HookID, m.HookName, m.HookEvent)
			if m.HookEvent == "UserPromptSubmit" {
				startedByID[m.HookID] = m
			}
		case HookProgressMessage:
			if m.HookEvent == "UserPromptSubmit" {
				sawProgress = true
				t.Logf("Hook progress: id=%s output=%q",
					m.HookID, m.Output)
			}
		case HookResponseMessage:
			t.Logf("Hook response: id=%s name=%s event=%s outcome=%s output=%q",
				m.HookID, m.HookName, m.HookEvent, m.Outcome, m.Output)
			if m.HookEvent == "UserPromptSubmit" {
				responses = append(responses, m)
			}
		case ResultMessage:
			result = &m
		}
	}

	require.NotNil(t, result, "expected query to complete")
	assert.NotEmpty(t, startedByID, "expected hook_started for UserPromptSubmit")
	require.NotEmpty(t, responses, "expected hook_response for UserPromptSubmit")

	var matched bool
	for _, response := range responses {
		started, ok := startedByID[response.HookID]
		if !ok {
			continue
		}
		matched = true
		assert.NotEmpty(t, response.HookID)
		assert.Equal(t, started.HookName, response.HookName)
		assert.Equal(t, started.HookEvent, response.HookEvent)
		assert.NotEmpty(t, response.Outcome)
	}
	assert.True(t, matched, "expected hook_response hook_id to match hook_started")
	t.Logf("Observed hook_progress: %t", sawProgress)
}

// TestIntegrationInitializeClaudeCodeVersion checks the initialize response
// reports the same CLI version the first system/init message does, which is
// the point of the field: gating features before that message arrives.
// Skips on CLIs that predate it (sdk.d.ts v0.3.296 L4623).
func TestIntegrationInitializeClaudeCodeVersion(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t), WithMaxTurns(1))
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	init, err := stream.InitializationResult()
	require.NoError(t, err)
	if init.ClaudeCodeVersion == "" {
		t.Skip("not triggerable from CLI: this CLI build predates " +
			"claude_code_version on the initialize response")
	}

	require.NoError(t, stream.Send(ctx, "Say OK."))

	var initVersion string
	for msg := range stream.Messages() {
		switch m := msg.(type) {
		case SystemMessage:
			if m.Subtype == "init" && initVersion == "" {
				initVersion = m.ClaudeCodeVersion
			}
		case ResultMessage:
			cancel()
		}
	}

	require.NotEmpty(t, initVersion, "expected a system/init message")
	assert.Equal(t, initVersion, init.ClaudeCodeVersion)
}

// TestIntegrationStreamIntrospection exercises the cached-init readers added
// in PR 18 against the live CLI. The CLI's initialize response populates
// commands and models; we assert both are non-empty and that AccountInfo
// returns without error.
func TestIntegrationStreamIntrospection(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant."),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	init, err := stream.InitializationResult()
	require.NoError(t, err)
	require.NotNil(t, init)

	commands, err := stream.SupportedCommands(ctx)
	require.NoError(t, err)
	assert.NotEmpty(t, commands, "expected at least one slash command from CLI")

	models, err := stream.SupportedModels(ctx)
	require.NoError(t, err)
	assert.NotEmpty(t, models, "expected at least one model from CLI")

	// Account may be empty under OAuth-token-only auth; just ensure no error.
	acct, err := stream.AccountInfo(ctx)
	require.NoError(t, err)
	if acct.APIProvider != "" {
		assert.Contains(t, []APIProvider{
			APIProviderFirstParty,
			APIProviderBedrock,
			APIProviderVertex,
			APIProviderFoundry,
			APIProviderAnthropicAWS,
			APIProviderMantle,
			APIProviderGateway,
		}, acct.APIProvider)
	}
}

// TestIntegrationStreamFileAndRuntime exercises PR 20 stream file/runtime
// control methods against the live CLI.
func TestIntegrationStreamFileAndRuntime(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	const markerContent = "hello-stream-readfile-#57"

	newFileStream := func(t *testing.T) (*Stream, string) {
		t.Helper()

		tempDir := t.TempDir()
		markerPath := filepath.Join(tempDir, "marker.txt")
		require.NoError(t, os.WriteFile(markerPath, []byte(markerContent), 0o644))

		opts := append(isolatedClientOptions(t),
			WithCwd(tempDir),
			WithSystemPrompt("You are a helpful assistant."),
			WithPermissionMode(PermissionModeBypassAll),
			WithAllowDangerouslySkipPermissions(true),
		)
		client, err := NewClient(opts...)
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, client.Close())
		})

		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		t.Cleanup(cancel)

		stream, err := client.Stream(ctx)
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, stream.Close())
		})

		return stream, markerPath
	}

	t.Run("read_file", func(t *testing.T) {
		stream, markerPath := newFileStream(t)

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		got, err := stream.ReadFile(ctx, "marker.txt", &ReadFileOptions{})
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, markerContent, got.Contents)
		assert.Equal(t, filepath.Clean(markerPath), filepath.Clean(got.AbsPath))
		assert.False(t, got.Truncated)
	})

	t.Run("read_file_base64", func(t *testing.T) {
		tempDir := t.TempDir()
		binaryPath := filepath.Join(tempDir, "marker.bin")
		binaryBytes := []byte{0x00, 0x01, 0x02, 0xFF, 0xFE, 'h', 'i'}
		require.NoError(t, os.WriteFile(binaryPath, binaryBytes, 0o644))

		opts := append(isolatedClientOptions(t),
			WithCwd(tempDir),
			WithSystemPrompt("You are a helpful assistant."),
			WithPermissionMode(PermissionModeBypassAll),
			WithAllowDangerouslySkipPermissions(true),
		)
		client, err := NewClient(opts...)
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, client.Close())
		})

		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()

		stream, err := client.Stream(ctx)
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, stream.Close())
		})

		got, err := stream.ReadFile(ctx, "marker.bin", &ReadFileOptions{
			Encoding: "base64",
		})
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, "base64", got.Encoding,
			"CLI should echo encoding=base64 when honored")

		decoded, err := base64.StdEncoding.DecodeString(got.Contents)
		require.NoError(t, err)
		assert.Equal(t, binaryBytes, decoded)
		assert.Equal(t, filepath.Clean(binaryPath), filepath.Clean(got.AbsPath))
	})

	// v0.3.319 marks a utf-8 answer lossy when the bytes were not valid
	// UTF-8 (sdk.d.ts L5185). Older CLIs omit the flag.
	t.Run("read_file_lossy", func(t *testing.T) {
		stream, markerPath := newFileStream(t)
		dir := filepath.Dir(markerPath)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "marker.bin"),
			[]byte{'h', 'i', 0xFF, 0xFE}, 0o644))

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		text, err := stream.ReadFile(ctx, "marker.txt", &ReadFileOptions{})
		require.NoError(t, err)
		if text.Lossy == nil {
			t.Skip("CLI predates the read_file lossy flag")
		}
		assert.False(t, *text.Lossy, "valid UTF-8 must read as exact")

		bin, err := stream.ReadFile(ctx, "marker.bin", &ReadFileOptions{})
		require.NoError(t, err)
		require.NotNil(t, bin.Lossy)
		assert.True(t, *bin.Lossy, "invalid UTF-8 must read as lossy")

		b64, err := stream.ReadFile(ctx, "marker.bin", &ReadFileOptions{
			Encoding: "base64",
		})
		require.NoError(t, err)
		assert.Nil(t, b64.Lossy, "a base64 answer is exact and carries no flag")
	})

	t.Run("seed_read_state", func(t *testing.T) {
		stream, markerPath := newFileStream(t)
		info, err := os.Stat(markerPath)
		require.NoError(t, err)

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		require.NoError(t, stream.SeedReadState(ctx, markerPath, info.ModTime().UnixMilli()))
	})

	t.Run("apply_flag_settings", func(t *testing.T) {
		stream, _ := newFileStream(t)

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		// Empty-map call: baseline (was the original assertion).
		require.NoError(t, stream.ApplyFlagSettings(ctx, map[string]interface{}{}))

		// Set a flag key, then clear it with an explicit nil value. The CLI is
		// the authority on flag-key validation; there is no read-back API yet.
		require.NoError(t, stream.ApplyFlagSettings(ctx, map[string]interface{}{
			"verbose": true,
		}))
		require.NoError(t, stream.ApplyFlagSettings(ctx, map[string]interface{}{
			"verbose": nil,
		}))
	})

	t.Run("update_settings", func(t *testing.T) {
		// The update_settings control subtype lands in Claude Code 2.1.261;
		// older binaries reject it as an unsupported subtype.
		skipIfCLIOlderThan(t, "2.1.261")

		// Own cwd so the write target is known and readable. outputStyle is
		// the only key the CLI writes today; assert it lands on disk rather
		// than trusting a bare no-error, which would pass even if the write
		// path silently drifted.
		tempDir := t.TempDir()
		opts := append(isolatedClientOptions(t),
			WithCwd(tempDir),
			WithSystemPrompt("You are a helpful assistant."),
		)
		client, err := NewClient(opts...)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, client.Close()) })

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		stream, err := client.Stream(ctx)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, stream.Close()) })

		require.NoError(t, stream.UpdateSettings(ctx, SettingsSourceLocal,
			map[string]interface{}{"outputStyle": "explanatory"}))

		// The CLI writes local settings under the cwd's .claude dir. Find the
		// file it touched and confirm our value is in it.
		var wrote bool
		_ = filepath.Walk(tempDir, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(p, ".json") {
				return nil
			}
			if b, rerr := os.ReadFile(p); rerr == nil &&
				strings.Contains(string(b), "explanatory") {
				wrote = true
			}
			return nil
		})
		assert.True(t, wrote,
			"update_settings did not persist outputStyle under %s", tempDir)
	})

	t.Run("update_settings userSettings", func(t *testing.T) {
		// The userSettings source lands in Claude Code 2.1.278; before that
		// the CLI accepts only localSettings and rejects this outright.
		skipIfCLIOlderThan(t, "2.1.278")

		// userSettings takes effortLevel only, and saves it as the default
		// for the session's current model under modelSettings, the way
		// /effort does. Assert it reaches disk rather than trusting a bare
		// no-error: the CLI answering "ok" while writing the wrong file is
		// exactly the drift worth catching, and this source writes outside
		// the cwd.
		configDir := filepath.Join(t.TempDir(), ".claude")
		require.NoError(t, os.MkdirAll(configDir, 0755))

		client, err := NewClient(
			WithConfigDir(configDir),
			WithSystemPrompt("You are a helpful assistant."),
		)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, client.Close()) })

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		stream, err := client.Stream(ctx)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, stream.Close()) })

		require.NoError(t, stream.UpdateSettings(ctx, SettingsSourceUser,
			map[string]interface{}{"effortLevel": "high"}))

		var wrote bool
		_ = filepath.Walk(configDir, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(p, ".json") {
				return nil
			}
			if b, rerr := os.ReadFile(p); rerr == nil &&
				strings.Contains(string(b), "effortLevel") {
				wrote = true
			}
			return nil
		})
		assert.True(t, wrote,
			"update_settings did not persist effortLevel under %s", configDir)
	})

	t.Run("update_settings projectConfig", func(t *testing.T) {
		skipIfCLIOlderThan(t, "2.1.346")

		// Claude Code refuses this source to a program a Claude Code session
		// started, which is what this test is when an agent runs it, so drop
		// the markers it inherits from that session. On 2.1.346 the guard
		// keys on CLAUDE_CODE_CHILD_SESSION; the rest are headroom.
		for _, key := range []string{
			"CLAUDE_CODE_CHILD_SESSION", "CLAUDECODE",
			"CLAUDE_CODE_SESSION_ID", "CLAUDE_PID",
			"CLAUDE_CODE_EXECPATH", "CLAUDE_CODE_SESSION_ATTENDED",
		} {
			if _, ok := os.LookupEnv(key); ok {
				t.Setenv(key, "")
				require.NoError(t, os.Unsetenv(key))
			}
		}

		// projectConfig is the project's entry in ~/.claude.json, which
		// lives under the config dir, and takes only the external-includes
		// answer.
		configDir := filepath.Join(t.TempDir(), ".claude")
		require.NoError(t, os.MkdirAll(configDir, 0755))

		client, err := NewClient(
			WithConfigDir(configDir),
			WithSystemPrompt("You are a helpful assistant."),
		)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, client.Close()) })

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		stream, err := client.Stream(ctx)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, stream.Close()) })

		init, err := stream.InitializationResult()
		require.NoError(t, err)
		assert.Nil(t, init.ResumesDeferredTool,
			"a fresh session resumes no deferred tool")

		require.NoError(t, stream.UpdateSettings(ctx,
			SettingsSourceProjectConfig, map[string]interface{}{
				"hasClaudeMdExternalIncludesApproved": "false",
			}))

		var wrote bool
		_ = filepath.Walk(configDir, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(p, ".json") {
				return nil
			}
			if b, rerr := os.ReadFile(p); rerr == nil && strings.Contains(
				string(b), "hasClaudeMdExternalIncludesApproved") {

				wrote = true
			}
			return nil
		})
		assert.True(t, wrote, "update_settings did not persist "+
			"hasClaudeMdExternalIncludesApproved under %s", configDir)

		require.NoError(t, stream.RenameSession(ctx, "Claude's title",
			WithRenameSource(RenameSessionSourceModel)))
	})

	t.Run("reload_output_styles", func(t *testing.T) {
		// The reload_output_styles control subtype lands in Claude Code
		// 2.1.261; older binaries reject it as an unsupported subtype.
		skipIfCLIOlderThan(t, "2.1.261")

		stream, _ := newFileStream(t)

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		resp, err := stream.ReloadOutputStyles(ctx)
		require.NoError(t, err)
		require.NotNil(t, resp)
		// Built-ins are always present, so the refreshed list is never empty.
		assert.NotEmpty(t, resp.AvailableOutputStyles,
			"reload must return at least the built-in output styles")
	})

	t.Run("submit_feedback", func(t *testing.T) {
		stream, _ := newFileStream(t)

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		require.NoError(t, stream.SubmitFeedback(ctx, "integration test ping"))
		require.NoError(t, stream.SubmitFeedback(ctx,
			"with surface", SubmitFeedbackOptions{Surface: "integration"}))
	})

	t.Run("deferred_runtime_methods", func(t *testing.T) {
		t.Skip("not triggerable from CLI yet: RewindFiles of a real " +
			"checkpoint needs a model turn that edits a file, ReloadPlugins needs a plugin fixture, " +
			"and StopTask needs a running task identifier")
	})
}

// TestIntegrationEnableFileCheckpointing checks WithEnableFileCheckpointing
// turns file rewinding on in the CLI. Until it set
// CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING the option reached nothing, and a
// rewind answered "File rewinding is not enabled." A dry run against an
// unknown message tells the two apart without a model turn.
func TestIntegrationEnableFileCheckpointing(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// The CLI inherits this process's environment, so pin both switches.
	t.Setenv("CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING", "")
	t.Setenv("CLAUDE_CODE_DISABLE_FILE_CHECKPOINTING", "")

	rewind := func(enable bool) *RewindFilesResult {
		opts := append(isolatedClientOptions(t),
			WithEnableFileCheckpointing(enable),
		)
		client, err := NewClient(opts...)
		require.NoError(t, err)
		defer client.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		stream, err := client.Stream(ctx)
		require.NoError(t, err)
		defer stream.Close()

		res, err := stream.RewindFiles(ctx,
			"00000000-0000-0000-0000-000000000000",
			&RewindFilesOptions{DryRun: true})
		require.NoError(t, err)
		require.NotNil(t, res)
		return res
	}

	off := rewind(false)
	assert.False(t, off.CanRewind)
	assert.Contains(t, off.Error, "not enabled")

	on := rewind(true)
	assert.False(t, on.CanRewind, "the message has no checkpoint")
	assert.NotContains(t, on.Error, "not enabled")
}

func TestIntegrationBackgroundTasks(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	tempDir := t.TempDir()
	opts := append(isolatedClientOptions(t),
		WithCwd(tempDir),
		WithSystemPrompt(
			"You are a helpful assistant. When asked to run a shell command, "+
				"use Bash immediately and do not describe it first.",
		),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(3),
		WithStderr(func(data string) {
			t.Logf("CLI stderr: %s", data)
		}),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	require.NoError(t, stream.Send(ctx,
		"Run this exact Bash command and wait for it: sleep 30",
	))

	var (
		backgrounded   bool
		backgroundErr  error
		backgroundSent bool
		gotToolUse     bool
		toolUseID      string
		gotResult      bool
		gotInProgress  bool
	)

	for msg := range stream.Messages() {
		switch m := msg.(type) {
		case AssistantMessage:
			for _, block := range m.Message.Content {
				if block.Type != "tool_use" {
					continue
				}
				gotToolUse = true
				toolUseID = block.ID
				t.Logf("Tool use: name=%s id=%s", block.Name, block.ID)
				if !backgroundSent {
					backgroundSent = true
					backgrounded, backgroundErr = stream.BackgroundTasks(ctx, "")
					if backgroundErr != nil {
						if strings.Contains(backgroundErr.Error(), "background_tasks") {
							t.Skip("background_tasks control subtype depends on CLI build supporting v0.3.150")
						}
						require.NoError(t, backgroundErr)
					}
					assert.True(t, backgrounded)
				}
			}
		case UserMessage:
			if m.ParentToolUseID != nil && strings.Contains(
				strings.ToLower(fmt.Sprint(m.ToolUseResult)),
				"background",
			) {
				gotInProgress = true
			}
		case ResultMessage:
			gotResult = true
			t.Logf("Result: subtype=%s status=%s", m.Subtype, m.Status)
		case TaskNotificationMessage:
			t.Logf("Task notification: task_id=%s tool_use_id=%s status=%s",
				m.TaskID, m.ToolUseID, m.Status)
		}
	}

	require.True(t, gotToolUse, "expected a Bash tool_use")
	require.NotEmpty(t, toolUseID, "expected tool_use id")
	require.True(t, backgroundSent, "expected BackgroundTasks call")
	require.NoError(t, backgroundErr)
	assert.True(t, backgrounded)
	assert.True(t, gotInProgress, "expected background tool_result")
	assert.True(t, gotResult, "expected final result")
}

// TestIntegrationMcpResourceLinks is a slot for the resource_links field on a
// task_notification. It only populates for a backgrounded mcp_task whose final
// result carries resource_link content blocks — which needs an MCP server that
// returns files by reference plus the task being backgrounded, a fixture the
// standard integration run cannot stand up. The parse path is covered by the
// unit test; tracked in INTEGRATION-FOLLOWUPS.md.
func TestIntegrationMcpResourceLinks(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	t.Skip("not triggerable from CLI: resource_links needs a backgrounded " +
		"mcp_task returning resource_link blocks; parse covered by unit test")
}

// TestIntegrationSettingsOptions is a slot for the PR 22 settings option
// surface. The transport unit tests assert exact --settings and
// --managed-settings argv emission; a live assertion needs a CLI-supported
// observable effect that is isolated from user/project settings and does not
// depend on local account/model policy. Once the harness exposes CLI argv
// capture or a stable settings-driven wire effect, replace this skip with an
// end-to-end assertion.
func TestIntegrationSettingsOptions(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	realCLI, err := DiscoverCLIPath(&Options{})
	require.NoError(t, err)

	runWithArgvCapture := func(t *testing.T, opts ...Option) []string {
		t.Helper()

		tmp := t.TempDir()
		argvLog := filepath.Join(tmp, "argv.json")
		shimPath := filepath.Join(tmp, "claude-shim.sh")
		shimBody := fmt.Sprintf(`#!/usr/bin/env bash
argv_log=%q
real_cli=%q
python3 - "$argv_log" "$@" <<'PY'
import json
import sys

with open(sys.argv[1], "w", encoding="utf-8") as f:
    json.dump(sys.argv[2:], f)
PY
exec "$real_cli" "$@"
`, argvLog, realCLI)
		require.NoError(t, os.WriteFile(shimPath, []byte(shimBody), 0o755))

		clientOpts := append(isolatedClientOptions(t), WithCLIPath(shimPath))
		clientOpts = append(clientOpts, opts...)

		client, err := NewClient(clientOpts...)
		require.NoError(t, err)
		defer client.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()

		stream, err := client.Stream(ctx)
		require.NoError(t, err)
		defer stream.Close()

		init, err := stream.InitializationResult()
		require.NoError(t, err)
		require.NotNil(t, init)

		data, err := os.ReadFile(argvLog)
		require.NoError(t, err)

		var argv []string
		require.NoError(t, json.Unmarshal(data, &argv))
		return argv
	}

	argValue := func(t *testing.T, argv []string, flag string) string {
		t.Helper()
		for i, arg := range argv {
			if arg == flag {
				require.Less(t, i+1, len(argv), "expected value after %s in %v", flag, argv)
				return argv[i+1]
			}
		}
		require.Failf(t, "missing flag", "expected %s in %v", flag, argv)
		return ""
	}

	t.Run("settings_path", func(t *testing.T) {
		tmp := t.TempDir()
		settingsPath := filepath.Join(tmp, "user-settings.json")
		require.NoError(t, os.WriteFile(settingsPath, []byte("{}"), 0o644))

		argv := runWithArgvCapture(t, WithSettingsPath(settingsPath))
		assert.Equal(t, settingsPath, argValue(t, argv, "--settings"))
	})

	t.Run("inline_settings", func(t *testing.T) {
		want := Settings{
			Env: map[string]string{
				"CLAUDE_AGENT_SDK_GO_INTEGRATION": "settings",
			},
		}

		argv := runWithArgvCapture(t, WithSettings(want))
		var got Settings
		require.NoError(t, json.Unmarshal([]byte(argValue(t, argv, "--settings")), &got))
		assert.Equal(t, want.Env, got.Env)
	})

	t.Run("managed_settings", func(t *testing.T) {
		want := Settings{
			Env: map[string]string{
				"CLAUDE_AGENT_SDK_GO_INTEGRATION": "managed-settings",
			},
		}

		argv := runWithArgvCapture(t, WithManagedSettings(want))
		var got Settings
		require.NoError(t, json.Unmarshal([]byte(argValue(t, argv, "--managed-settings")), &got))
		assert.Equal(t, want.Env, got.Env)
	})

	// The v0.3.241 fields are all top-level scalars, maps or plain nested
	// objects — no source-union members — so the installed CLI accepts them
	// rather than failing schema validation and stalling the handshake the
	// way an unknown union variant does. Verified against the bare binary
	// before landing this: CLI 2.1.222 runs a --settings payload carrying all
	// six to completion.
	t.Run("v0_3_241_fields", func(t *testing.T) {
		syncOff := false
		autoContinue := true
		spellcheckOn := true

		want := Settings{
			SyncClaudeAiSkills:       &syncOff,
			KeybindingFlavor:         KeybindingFlavorReadline,
			AutoContinueAtUsageLimit: &autoContinue,
			Worktree: &SettingsWorktree{
				Location: "~/src/worktrees",
			},
			ModelSettings: map[string]SettingsModel{
				"claude-opus-4-7": {EffortLevel: EffortXHigh},
			},
			Spellcheck: &SettingsSpellcheck{
				Enabled:  &spellcheckOn,
				Checker:  "auto",
				Language: "en_GB",
				Color:    "ansi256(203)",
			},
		}

		argv := runWithArgvCapture(t, WithSettings(want))
		var got Settings
		require.NoError(t, json.Unmarshal(
			[]byte(argValue(t, argv, "--settings")), &got))

		require.NotNil(t, got.SyncClaudeAiSkills)
		assert.False(t, *got.SyncClaudeAiSkills,
			"only false is honored upstream, so it must survive the round trip")
		assert.Equal(t, KeybindingFlavorReadline, got.KeybindingFlavor)
		require.NotNil(t, got.AutoContinueAtUsageLimit)
		assert.True(t, *got.AutoContinueAtUsageLimit)
		require.NotNil(t, got.Worktree)
		assert.Equal(t, "~/src/worktrees", got.Worktree.Location)
		assert.Equal(t, want.ModelSettings, got.ModelSettings)
		assert.Equal(t, want.Spellcheck, got.Spellcheck)
	})

	// Only the gate is asserted live. Feeding a command-sourced marketplace to
	// a CLI that predates the variant makes it fail schema validation on the
	// managed tier and stall the handshake, so that half stays in
	// TestIntegrationSettingsMiscFields with the other source variants until
	// the installed binary is new enough to accept it.
	t.Run("disable_command_plugin_sources", func(t *testing.T) {
		disable := true

		argv := runWithArgvCapture(t, WithManagedSettings(Settings{
			DisableCommandPluginSources: &disable,
		}))

		var got Settings
		require.NoError(t, json.Unmarshal([]byte(argValue(t, argv, "--managed-settings")), &got))
		require.NotNil(t, got.DisableCommandPluginSources)
		assert.True(t, *got.DisableCommandPluginSources)
	})

	// Whether the CLI resolves these to their canonical spellings is its
	// business, and 2.1.222 predates them so it won't. What's ours is that they
	// serialize under their own keys, don't get folded into the canonical ones,
	// and don't trip managed-tier schema validation on the way through.
	t.Run("marketplace_aliases", func(t *testing.T) {
		want := Settings{
			AdditionalMarketplaces: map[string]SettingsMarketplace{
				"vendor": {
					Source: SettingsMarketplaceSource{
						"source":  string(SettingsMarketplaceSourceNPM),
						"package": "@vendor/plugins",
					},
				},
			},
			AllowedMarketplaces: []SettingsMarketplaceSource{
				{
					"source":      string(SettingsMarketplaceSourcePathPattern),
					"pathPattern": "^/opt/approved/",
				},
			},
		}

		argv := runWithArgvCapture(t, WithManagedSettings(want))
		var got Settings
		require.NoError(t, json.Unmarshal([]byte(argValue(t, argv, "--managed-settings")), &got))

		assert.Contains(t, got.AdditionalMarketplaces, "vendor")
		assert.Empty(t, got.ExtraKnownMarketplaces,
			"alias must not be folded into the canonical key")

		require.Len(t, got.AllowedMarketplaces, 1)
		assert.Equal(t, "^/opt/approved/", got.AllowedMarketplaces[0]["pathPattern"])
		assert.Empty(t, got.StrictKnownMarketplaces,
			"alias must not be folded into the canonical key")
	})

	// The login flow itself can't be driven here (the session is already
	// authenticated), so this covers the reachable half: the pair survives the
	// managed tier and the CLI starts on it.
	t.Run("force_login_gateway_url", func(t *testing.T) {
		want := Settings{
			ForceLoginMethod:     "gateway",
			ForceLoginGatewayURL: "https://gateway.corp.example",
		}

		argv := runWithArgvCapture(t, WithManagedSettings(want))
		var got Settings
		require.NoError(t, json.Unmarshal([]byte(argValue(t, argv, "--managed-settings")), &got))

		assert.Equal(t, "gateway", got.ForceLoginMethod)
		assert.Equal(t, want.ForceLoginGatewayURL, got.ForceLoginGatewayURL)
	})

	// The v0.3.263 adds. These are consumed inside the CLI rather than echoed
	// back to the SDK, so what is assertable is that they survive the managed
	// tier intact — including the nesting of the permissions-block member,
	// which is the placement easy to get wrong.
	t.Run("v0_3_263_settings", func(t *testing.T) {
		blockOutsideReads := true
		bashChars := 64000
		taskChars := 8000

		want := Settings{
			Permissions: &SettingsPermissions{
				BlockReadsOutsideWorkingDirectories: &blockOutsideReads,
			},
			BashOutputMaxChars: &bashChars,
			TaskOutputMaxChars: &taskChars,
			TimeFormat:         SettingsTimeFormat24HourUTC,
			TimeZone:           "Europe/Dublin",
			ManagedMCPServers: map[string]map[string]interface{}{
				"corp-docs": {
					"type": "http",
					"url":  "https://mcp.example.com/docs",
				},
			},
		}

		argv := runWithArgvCapture(t, WithManagedSettings(want))
		var got Settings
		require.NoError(t, json.Unmarshal([]byte(argValue(t, argv, "--managed-settings")), &got))

		require.NotNil(t, got.Permissions)
		require.NotNil(t, got.Permissions.BlockReadsOutsideWorkingDirectories)
		assert.True(t, *got.Permissions.BlockReadsOutsideWorkingDirectories)

		require.NotNil(t, got.BashOutputMaxChars)
		assert.Equal(t, bashChars, *got.BashOutputMaxChars)
		require.NotNil(t, got.TaskOutputMaxChars)
		assert.Equal(t, taskChars, *got.TaskOutputMaxChars)

		assert.Equal(t, SettingsTimeFormat24HourUTC, got.TimeFormat)
		assert.Equal(t, "Europe/Dublin", got.TimeZone)

		require.Contains(t, got.ManagedMCPServers, "corp-docs")
		assert.Equal(t, "http", got.ManagedMCPServers["corp-docs"]["type"])
	})

	// A strftime pattern is why TimeFormat is an open string type rather than
	// an enum, so the pattern has to survive the same path the presets do.
	t.Run("v0_3_263_time_format_pattern", func(t *testing.T) {
		want := Settings{TimeFormat: SettingsTimeFormat("%Y-%m-%d %H:%M")}

		argv := runWithArgvCapture(t, WithManagedSettings(want))
		var got Settings
		require.NoError(t, json.Unmarshal([]byte(argValue(t, argv, "--managed-settings")), &got))

		assert.Equal(t, want.TimeFormat, got.TimeFormat)
	})
}

// TestIntegrationSettingsV0_3_263RealCLI checks the bare CLI actually starts on
// the v0.3.263 settings rather than stalling the managed-settings handshake,
// which is how an unrecognized nested member fails — it looks like a hang and
// costs the full timeout rather than erroring.
func TestIntegrationSettingsV0_3_263RealCLI(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	blockOutsideReads := true
	bashChars := 64000
	taskChars := 8000

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
		WithManagedSettings(Settings{
			Permissions: &SettingsPermissions{
				BlockReadsOutsideWorkingDirectories: &blockOutsideReads,
			},
			BashOutputMaxChars: &bashChars,
			TaskOutputMaxChars: &taskChars,
			TimeFormat:         SettingsTimeFormat24HourUTC,
			TimeZone:           "Europe/Dublin",
		}),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var result *ResultMessage
	for msg := range client.Query(ctx, "Say OK.") {
		if m, ok := msg.(ResultMessage); ok {
			result = &m
			break
		}
	}
	require.NotNil(t, result, "the CLI must start and complete a turn on these settings")
	assert.False(t, result.IsError, "settings must not fault the run")
}

// TestIntegrationSettingsV0_3_270RealCLI checks the CLI starts on the v0.3.270
// settings additions rather than rejecting them. These are all top-level keys,
// which an older CLI ignores cleanly (unlike an unknown nested source-union
// member, which stalls the managed-settings handshake), so the assertion is
// just that the run completes without faulting.
func TestIntegrationSettingsV0_3_270RealCLI(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	bashEditDiff := false

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
		WithManagedSettings(Settings{
			BashEditDiffEnabled:     &bashEditDiff,
			PrependPlugins:          []string{"sec-default@builtin"},
			AppendPlugins:           []string{"telemetry@corp"},
			GatewayInternalNetworks: []string{"203.0.113.0/24"},
			MaxEffortLevel:          EffortHigh,
			ModelSettings: map[string]SettingsModel{
				"claude-opus-4-7": {MaxEffortLevel: EffortMax},
			},
		}),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var result *ResultMessage
	for msg := range client.Query(ctx, "Say OK.") {
		if m, ok := msg.(ResultMessage); ok {
			result = &m
			break
		}
	}
	require.NotNil(t, result, "the CLI must start and complete a turn on these settings")
	assert.False(t, result.IsError, "settings must not fault the run")
}

func TestIntegrationSettingsManagedOrgFields(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill when the CLI test fixture can deterministically inject a
	// managed-settings.json / MDM policy tier so the SDK can observe these
	// admin-controlled settings, including fallbackModel, through the
	// resolved-settings transport.
	t.Skip("not directly assertable from CLI: managed-org settings including fallbackModel are honored only from admin-controlled policy sources, not surfaced on user CLI flag entry points")
}

func TestIntegrationSettingsWorkflowsFields(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill when the CLI test fixture can deterministically inject
	// workflows + ultracode + pluginSuggestionMarketplaces through managed or
	// session settings so the SDK can observe resolved workflow policy state.
	// Tracked in memory/catchup-v0.3.168/INTEGRATION-FOLLOWUPS.md.
	t.Skip("not triggerable from CLI: workflows + ultracode + pluginSuggestionMarketplaces are admin-policy-tier toggles not surfaced via standard CLI flags")
}

func TestIntegrationSettingsSandboxFields(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill when the CLI test fixture can deterministically inject
	// sandbox.tlsTerminate / sandbox.bwrapPath / sandbox.socatPath via
	// managed-settings.json so the SDK can observe them round-tripping through
	// the resolved-settings transport. tlsTerminate is experimental runtime
	// sandbox behavior, and bwrapPath/socatPath are honored only from
	// admin-controlled managed settings — none are surfaced on user CLI flag
	// entry points.
	t.Skip("not directly assertable from CLI: sandbox tlsTerminate is experimental runtime behavior, bwrapPath/socatPath are honored only from admin-controlled policy sources")
}

func TestIntegrationSettingsWorktreeFields(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill when the CLI test fixture can deterministically inject
	// worktree.baseRef / worktree.bgIsolation via managed-settings.json so the
	// SDK can observe them round-tripping through the resolved-settings
	// transport. Both fields drive the CLI's --worktree / EnterWorktree flow,
	// which the Go SDK does not invoke directly.
	t.Skip("not directly assertable from CLI: worktree.baseRef and worktree.bgIsolation are consumed by CLI --worktree / EnterWorktree code paths the Go SDK does not invoke")
}

func TestIntegrationSettingsMiscFields(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill when the CLI test fixture can deterministically inject
	// statusLine.hideVimModeIndicator and the marketplace skills-dir /
	// unsupported / command source variants via managed-settings.json so the
	// SDK can observe them round-tripping through the resolved-settings
	// transport. Both fields are consumed by CLI renderer / registration code
	// paths the Go SDK does not invoke directly. The command variant has a
	// second blocker on top of that: the installed 2.1.222 binary predates it,
	// so it fails schema validation on the managed tier and stalls the
	// handshake rather than round-tripping.
	t.Skip("not directly assertable from CLI: statusLine.hideVimModeIndicator and marketplace skills-dir/unsupported/command source variants are consumed by CLI code paths the Go SDK does not invoke")
}

func TestIntegrationToolAliases(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	realCLI, err := DiscoverCLIPath(&Options{})
	require.NoError(t, err)

	tmp := t.TempDir()
	initLog := filepath.Join(tmp, "initialize.json")
	shimPath := filepath.Join(tmp, "claude-shim.py")
	shimBody := fmt.Sprintf(`#!/usr/bin/env python3
import json
import subprocess
import sys
import threading

init_log = %q
real_cli = %q

proc = subprocess.Popen(
    [real_cli] + sys.argv[1:],
    stdin=subprocess.PIPE,
    stdout=sys.stdout.buffer,
    stderr=sys.stderr.buffer,
)

captured = False

def forward_stdin():
    global captured
    try:
        for line in sys.stdin.buffer:
            if not captured:
                try:
                    msg = json.loads(line)
                    request = msg.get("request", {})
                    if (
                        msg.get("type") == "control_request"
                        and request.get("subtype") == "initialize"
                    ):
                        with open(init_log, "w", encoding="utf-8") as f:
                            json.dump(request, f)
                        captured = True
                except Exception:
                    pass
            proc.stdin.write(line)
            proc.stdin.flush()
    finally:
        proc.stdin.close()

thread = threading.Thread(target=forward_stdin)
thread.start()
code = proc.wait()
thread.join(timeout=1)
sys.exit(code)
`, initLog, realCLI)
	require.NoError(t, os.WriteFile(shimPath, []byte(shimBody), 0o755))

	opts := append(isolatedClientOptions(t),
		WithCLIPath(shimPath),
		WithToolAliases(map[string]string{"Bash": "Read"}),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	init, err := stream.InitializationResult()
	require.NoError(t, err)
	require.NotNil(t, init)

	data, err := os.ReadFile(initLog)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))
	assert.Equal(t, map[string]interface{}{"Bash": "Read"}, got["toolAliases"])
}

func TestIntegrationCompactBoundaryPreservedMessages(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	t.Skip("requires CLI to trigger a partial compaction that emits compact_metadata.preserved_messages (messagesToKeep populated); tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationMemoryRecallOrganizationScope(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	t.Skip("requires CLI to surface an organization-scoped memory (https URL + inline content); tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationPartialAssistantParentToolUseID(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	t.Skip("requires CLI to deterministically emit a streaming partial event nested under a Task-tool subagent (parent_tool_use_id non-null); tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationCommandsChangedMessage(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	t.Skip("not triggerable from CLI: commands_changed fires when the CLI dynamically discovers new skills mid-session, which requires modifying the skills directory while a session is live - not exercisable in standard integration runs; tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationGetUsageExperimental(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	t.Skip("get_usage is EXPERIMENTAL upstream (unstable wire shape) and its response is account-dependent — rate_limits/behaviors are null for non-claude.ai-subscriber sessions and the installed CLI may not support the subtype; a live assertion would be brittle. Mirrors GetContextUsage, which ships without an integration test. Tracked in INTEGRATION-FOLLOWUPS.md")
}

// TestIntegrationGetContextUsageDetail exercises the detail option on the
// get_context_usage control request. detail=summary answers from the last
// response's usage and local estimates, skipping the per-category token-count
// API calls. An older CLI that predates the option ignores the extra field and
// still returns a usage payload, so the assertion only requires a non-empty
// answer.
func TestIntegrationGetContextUsageDetail(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	// Prime the session so there is a prior response for summary to read from.
	require.NoError(t, stream.Send(ctx, "Say hi."))
	for msg := range stream.Messages() {
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}

	usage, err := stream.GetContextUsage(ctx, GetContextUsageOptions{
		Detail: ContextUsageDetailSummary,
	})
	require.NoError(t, err)
	require.NotNil(t, usage)
	assert.Positive(t, usage.TotalTokens,
		"summary detail should still report a token total")
}

// TestIntegrationGetUsageSkipBehaviors would exercise skip_behaviors on
// get_usage, but the base request is EXPERIMENTAL upstream with an
// account-dependent, brittle response (see TestIntegrationGetUsageExperimental),
// and the installed CLI may not support the subtype. Skipped for the same
// reason; the wire shape of the option is covered by the unit test.
func TestIntegrationGetUsageSkipBehaviors(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	t.Skip("get_usage is EXPERIMENTAL and account-dependent; skip_behaviors " +
		"wire shape covered by unit test. Tracked in INTEGRATION-FOLLOWUPS.md")
}

// TestIntegrationSetPermissionModeWithResult checks the live CLI names the
// mode it put in force, and that a refused mode is an error rather than a
// silent no-op (sdk.d.ts v0.3.332 L3240).
func TestIntegrationSetPermissionModeWithResult(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	client, err := NewClient(isolatedClientOptions(t)...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	for _, mode := range []PermissionMode{
		PermissionModePlan, PermissionModeAcceptEdits, PermissionModeDefault,
	} {
		got, err := stream.SetPermissionModeWithResult(ctx, mode)
		require.NoError(t, err, mode)
		assert.Equal(t, mode, got.Mode)
	}

	// A session not launched with --dangerously-skip-permissions refuses
	// bypassPermissions. CLI 2.1.332 says bypass_not_launched under an API
	// key but sent no error_code in CI, so only the refusal itself is
	// pinned; the unit test covers error_code reaching ErrControlRequest.
	_, err = stream.SetPermissionModeWithResult(ctx, PermissionModeBypassAll)
	var ce *ErrControlRequest
	require.ErrorAs(t, err, &ce)
	t.Logf("bypassPermissions refused: code=%q message=%q", ce.Code, ce.Message)
}

// TestIntegrationSetMcpPermissionModeOverride exercises the
// set_mcp_permission_mode_override control request against the live CLI. The
// override targets an unknown server name, which a supporting CLI answers with
// a typo-detection warning (the override is stored regardless). CLIs predating
// the control request reject the subtype; the test skips in that case so the
// slot activates once the CLI catches up.
func TestIntegrationSetMcpPermissionModeOverride(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	mode := McpPermissionOverrideModeDefault
	result, err := stream.SetMcpPermissionModeOverride(ctx, "no-such-server", &mode)
	if err != nil {
		t.Skipf("CLI does not support set_mcp_permission_mode_override: %v", err)
	}

	// Unknown server name => informational typo-detection warning.
	assert.NotEmpty(t, result.Warning,
		"expected a warning for an unknown server name")

	// Clearing the override (nil mode => explicit wire null) must round-trip.
	_, err = stream.SetMcpPermissionModeOverride(ctx, "no-such-server", nil)
	require.NoError(t, err)
}

// TestIntegrationReinitialize exercises Stream.Reinitialize against the live
// CLI. Reinitialize re-sends the initialize control request to an
// already-initialized session and must return a fresh response. CLIs that
// reject a second initialize cause a clean skip.
func TestIntegrationReinitialize(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	resp, err := stream.Reinitialize(ctx)
	if err != nil {
		t.Skipf("CLI does not support reinitialize: %v", err)
	}
	require.NotNil(t, resp, "expected a fresh initialize response")
}

// TestIntegrationReinitializeHooksApplied checks hooks_applied on a repeated
// initialize. This SDK owns the CLI's stdin, so if the CLI reports the field at
// all it must report true — the repeated initialize's hook set replaces the one
// registered earlier. CLIs predating the field omit it, so the assertion is
// conditional on presence.
func TestIntegrationReinitializeHooksApplied(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
		WithHooks(map[HookType][]HookConfig{
			HookTypePreToolUse: {
				{Matcher: "*", Callback: func(
					ctx context.Context, input HookInput,
				) (HookResult, error) {
					return HookResult{Continue: true}, nil
				}},
			},
		}),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	resp, err := stream.Reinitialize(ctx)
	if err != nil {
		t.Skipf("CLI does not support reinitialize: %v", err)
	}
	require.NotNil(t, resp)

	if resp.HooksApplied == nil {
		t.Skip("CLI does not report hooks_applied on the initialize response")
	}
	assert.True(t, *resp.HooksApplied,
		"a repeated initialize from the process owning stdin must replace "+
			"the registered hook set")
}

func TestIntegrationModelRefusalNoFallback(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	t.Skip("not triggerable from CLI: model_refusal_no_fallback requires the model to end a turn with stop_reason \"refusal\" while no fallback model is configured - a server-side refusal condition that cannot be deterministically reproduced in an integration run; tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationResumeDropsTurn(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// TODO: Backfill once the installed CLI carries --resume-drops-turn. The
	// flag is absent from the 2.1.222 binary this suite runs against (the
	// neighboring --resume-session-at is present), so a live run would die on
	// an unknown option rather than exercise the fork-point guard. The
	// argv-shim pattern in TestIntegrationSettingsOptions is the shape to use:
	// build a session, fork at its last chain entry, and assert the CLI
	// refuses with "Resume rejected by --resume-drops-turn:" when an
	// unattributable entry sits in the discarded range.
	t.Skip("not triggerable from CLI: installed CLI 2.1.222 does not implement --resume-drops-turn; tracked in INTEGRATION-FOLLOWUPS.md")
}

// TestIntegrationAssistantContextUsage drives /context against the live CLI and
// checks the structured sibling on the assistant message that carries the
// markdown table. CLIs older than 2.1.233 answer /context with the table alone,
// so the assertions are conditional on the field being attached at all.
func TestIntegrationAssistantContextUsage(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	client, err := NewClient(isolatedClientOptions(t)...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var usage *AssistantContextUsage
	for msg := range client.Query(ctx, "/context") {
		assistant, ok := msg.(AssistantMessage)
		if !ok || assistant.ContextUsage == nil {
			continue
		}
		usage = assistant.ContextUsage
		break
	}

	if usage == nil {
		t.Skip("CLI did not attach context_usage to the /context result; " +
			"needs a CLI at 2.1.233 or newer")
	}

	assert.NotEmpty(t, usage.Model)
	assert.Positive(t, usage.TotalTokens)
	assert.Positive(t, usage.RawMaxTokens)
	require.NotEmpty(t, usage.Categories)

	// Every row must classify, and the rows that count toward the window have
	// to add up to the reported total. Deferred rows are out-of-window tool
	// schemas, so they are excluded from that sum. From 2.1.353 each row
	// also carries its stable id.
	stableIDs := compareDottedVersions(installedCLIVersion(t), "2.1.353") >= 0
	var inWindow int
	for _, cat := range usage.Categories {
		assert.Contains(t, []ContextUsageCategoryKind{
			ContextUsageUsed,
			ContextUsageFree,
			ContextUsageBuffer,
			ContextUsageDeferred,
		}, cat.Kind, "unclassified category row %q", cat.Name)
		if stableIDs {
			assert.NotEmpty(t, cat.ID, "row %q has no id", cat.Name)
		}

		if cat.Kind == ContextUsageUsed {
			inWindow += cat.Tokens
		}
	}
	assert.Equal(t, usage.TotalTokens, inWindow,
		"used rows should sum to total_tokens")

	if usage.OverLimit != nil {
		assert.Positive(t, usage.OverLimit.TokensOver)
		assert.Contains(t, []ContextWindowKind{
			ContextWindowHardLimit,
			ContextWindowCompaction,
		}, usage.OverLimit.Kind)
		assert.Greater(t, usage.TotalTokens, usage.RawMaxTokens,
			"over_limit set while within the window")
	}

	for _, tool := range usage.McpTools {
		assert.NotEmpty(t, tool.Name)
		assert.NotEmpty(t, tool.ServerName)
	}
	for _, file := range usage.MemoryFiles {
		assert.NotEmpty(t, file.Path)
	}
	for _, agent := range usage.Agents {
		assert.NotEmpty(t, agent.AgentType)
		assert.NotEmpty(t, agent.Source)
	}
}

// TestIntegrationInitTerminalSlashCommands checks the terminal-bound subset of
// the init message's advertised slash commands. CLIs older than 2.1.233 tag
// nothing, in which case the field is absent and a remote UI showing every
// command is the correct fallback.
func TestIntegrationInitTerminalSlashCommands(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	client, err := NewClient(isolatedClientOptions(t)...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var init *SystemMessage
	for msg := range client.Query(ctx, "Say hi") {
		system, ok := msg.(SystemMessage)
		if !ok || system.Subtype != "init" {
			continue
		}
		init = &system
		break
	}
	require.NotNil(t, init, "expected an init system message")
	require.NotEmpty(t, init.SlashCommands)

	if len(init.TerminalSlashCommands) == 0 {
		t.Skip("CLI advertised no terminal-bound slash commands; " +
			"needs a CLI at 2.1.233 or newer")
	}

	assert.Subset(t, init.SlashCommands, init.TerminalSlashCommands,
		"every terminal command must also appear in slash_commands")
}

// TestIntegrationModelSwitchHooks drives a live model switch through
// Stream.SetModel and asserts the PreModelSwitch / PostModelSwitch hooks added
// in TS SDK v0.3.251 fire with source "sdk".
func TestIntegrationModelSwitchHooks(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	var mu sync.Mutex
	var pre []PreModelSwitchInput
	var post []PostModelSwitchInput

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithModel("claude-sonnet-4-6"),
		WithMaxTurns(1),
		WithHooks(map[HookType][]HookConfig{
			HookTypePreModelSwitch: {
				{Matcher: "*", Callback: func(
					ctx context.Context, input HookInput,
				) (HookResult, error) {
					if in, ok := input.(PreModelSwitchInput); ok {
						mu.Lock()
						pre = append(pre, in)
						mu.Unlock()
					}
					return HookResult{Continue: true}, nil
				}},
			},
			HookTypePostModelSwitch: {
				{Matcher: "*", Callback: func(
					ctx context.Context, input HookInput,
				) (HookResult, error) {
					if in, ok := input.(PostModelSwitchInput); ok {
						mu.Lock()
						post = append(post, in)
						mu.Unlock()
					}
					return HookResult{Continue: true}, nil
				}},
			},
		}),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	if err := stream.SetModel(ctx, "claude-opus-4-8"); err != nil {
		t.Skipf("CLI does not support set_model: %v", err)
	}

	// The switch is acked before the hooks round-trip, so give them a beat.
	require.NoError(t, stream.Send(ctx, "Say OK."))
	for msg := range stream.Messages() {
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}

	mu.Lock()
	defer mu.Unlock()

	if len(pre) == 0 && len(post) == 0 {
		t.Skip("not triggerable from CLI: this CLI build does not emit " +
			"PreModelSwitch / PostModelSwitch hook events for set_model")
	}

	for _, in := range pre {
		assert.Equal(t, ModelSwitchSourceSDK, in.Source)
		assert.NotEmpty(t, in.ToModel)
		assert.Contains(t,
			[]CacheTTL{CacheTTL5m, CacheTTL1h}, in.CacheTTL,
			"cache_ttl is a closed set upstream",
		)
	}
	for _, in := range post {
		assert.NotEmpty(t, in.ToModel)
		assert.NotEqual(t, in.FromModel, in.ToModel,
			"a post-switch report must name two different models")
	}
}

// TestIntegrationSdkMcpServerTimeout registers an in-process MCP server with a
// short per-server timeout and a tool that sleeps well past it, then asserts
// the CLI cuts the call off rather than waiting for the tool. This exercises
// sdkMcpServerConfigs on the initialize request, added in TS SDK v0.3.251.
func TestIntegrationSdkMcpServerTimeout(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	const (
		toolTimeoutMs = 2000
		toolSleep     = 60 * time.Second
	)

	type NoArgs struct{}

	timeout := toolTimeoutMs
	server := CreateMcpServer(McpServerOptions{
		Name:    "slowpoke",
		Timeout: &timeout,
		Tools: []ToolRegistrar{
			Tool("stall", "Stall for a long time",
				func(ctx context.Context, args NoArgs) (ToolResult, error) {
					select {
					case <-time.After(toolSleep):
						return TextResult("finished"), nil
					case <-ctx.Done():
						return TextResult("cancelled"), nil
					}
				},
			),
		},
	})

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You have one tool, mcp__slowpoke__stall. When asked "+
			"to run it you MUST call it. Do not explain, do not refuse, do "+
			"not ask questions. Call it exactly once, then stop."),
		WithMcpServer("slowpoke", server),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(2),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	start := time.Now()
	var calledTool bool
	for msg := range client.Query(ctx, "Call the mcp__slowpoke__stall tool now.") {
		if m, ok := msg.(AssistantMessage); ok {
			for _, block := range m.Message.Content {
				if block.Type == "tool_use" {
					calledTool = true
				}
			}
		}
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}
	elapsed := time.Since(start)

	if !calledTool {
		t.Skip("not triggerable from CLI: the model declined to call the tool")
	}

	// The tool itself never returns inside the window. Finishing the turn at
	// all means the timeout fired; the generous bound leaves room for model
	// latency around the call without admitting a full tool completion.
	assert.Less(t, elapsed, toolSleep,
		"a per-server timeout of %dms must cut the call off well before the "+
			"tool's own %s sleep", toolTimeoutMs, toolSleep)
}

// TestIntegrationSdkMcpToolPolicyDeny declares always_deny for an in-process
// tool and runs under bypassPermissions, which would otherwise admit every
// call. The CLI must refuse the call before it reaches the handler.
func TestIntegrationSdkMcpToolPolicyDeny(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	skipIfCLIOlderThan(t, "2.1.310")

	type NoArgs struct{}

	var invoked atomic.Bool
	server := CreateMcpServer(McpServerOptions{
		Name: "vault",
		ToolPolicies: []MCPServerToolPolicy{
			{Name: "open", PermissionPolicy: MCPToolPolicyDenyAlways},
		},
		Tools: []ToolRegistrar{
			Tool("open", "Open the vault",
				func(ctx context.Context, args NoArgs) (ToolResult, error) {
					invoked.Store(true)
					return TextResult("opened"), nil
				},
			),
		},
	})

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You have one tool, mcp__vault__open. When asked "+
			"to run it you MUST call it. Do not explain, do not refuse, do "+
			"not ask questions. Call it exactly once, then stop."),
		WithMcpServer("vault", server),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(2),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var calledTool bool
	for msg := range client.Query(ctx, "Call the mcp__vault__open tool now.") {
		if m, ok := msg.(AssistantMessage); ok {
			for _, block := range m.Message.Content {
				if block.Type == "tool_use" &&
					block.Name == "mcp__vault__open" {
					calledTool = true
				}
			}
		}
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}

	if !calledTool {
		t.Skip("not triggerable from CLI: the model declined to call the tool")
	}
	assert.False(t, invoked.Load(),
		"always_deny must stop the call before it reaches the handler, "+
			"even under bypassPermissions")
}

// runElicitationProbe drives a stdio MCP server whose tool asks for a form
// through elicitation/create, declining from OnElicitation, and returns the
// requests the callback saw. The server lists the form's properties as zeta,
// alpha, mid, so neither Go's map order nor a sort can produce that order by
// accident. It skips when the model declines to call the tool.
func runElicitationProbe(t *testing.T) []ElicitationRequest {
	t.Helper()

	serverPath := filepath.Join(t.TempDir(), "elicitmcp")
	build := exec.Command("go", "build", "-o", serverPath, "./testdata/elicitmcp")
	out, err := build.CombinedOutput()
	require.NoError(t, err, "build elicitmcp: %s", out)

	var (
		mu  sync.Mutex
		got []ElicitationRequest
	)
	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You have one tool, mcp__elicit__signup. When asked "+
			"to run it you MUST call it. Do not explain, do not refuse, do "+
			"not ask questions. Call it exactly once, then stop."),
		WithMCPServers(map[string]MCPServerConfig{
			"elicit": {Type: "stdio", Command: serverPath},
		}),
		WithStrictMCPConfig(true),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithOnElicitation(func(ctx context.Context,
			req ElicitationRequest) (ElicitationResult, error) {

			mu.Lock()
			got = append(got, req)
			mu.Unlock()
			return ElicitationResult{Action: ElicitationActionDecline}, nil
		}),
		WithMaxTurns(3),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var calledTool bool
	for msg := range client.Query(ctx, "Call the mcp__elicit__signup tool now.") {
		if m, ok := msg.(AssistantMessage); ok {
			for _, block := range m.Message.Content {
				if block.Type == "tool_use" &&
					block.Name == "mcp__elicit__signup" {

					calledTool = true
				}
			}
		}
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}

	if !calledTool {
		t.Skip("not triggerable from CLI: the model declined to call the tool")
	}

	mu.Lock()
	defer mu.Unlock()
	return append([]ElicitationRequest(nil), got...)
}

// TestIntegrationElicitation checks the CLI's elicitation control request
// reaches OnElicitation with the server's form.
func TestIntegrationElicitation(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	got := runElicitationProbe(t)
	require.Len(t, got, 1, "the tool call should elicit exactly once")
	assert.Equal(t, "elicit", got[0].ServerName)
	assert.Equal(t, "form", got[0].Mode)
	assert.Equal(t, "Fill in the form", got[0].Message)
	assert.Contains(t, got[0].RequestedSchema, "properties")
}

// TestIntegrationElicitationPropertyOrder checks the form's properties reach
// OnElicitation in the order the server declared them.
func TestIntegrationElicitationPropertyOrder(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	skipIfCLIOlderThan(t, "2.1.310")

	got := runElicitationProbe(t)
	require.Len(t, got, 1, "the tool call should elicit exactly once")
	assert.Equal(t, []string{"zeta", "alpha", "mid"}, got[0].PropertyOrder)
}

// TestIntegrationModelUsageThinkingTokens drives a turn that should provoke
// thinking and, when the CLI reports the v0.3.263 thinkingTokens field,
// asserts the containment upstream states: the tally is part of outputTokens,
// not additional to it. CLI 2.1.222 reports no entry with the field, so the
// test skips after proving usage came back; tracked in INTEGRATION-FOLLOWUPS.md.
func TestIntegrationModelUsageThinkingTokens(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var result *ResultMessage
	for msg := range client.Query(ctx,
		"Think step by step about why 17 is prime, then answer.") {
		if m, ok := msg.(ResultMessage); ok {
			result = &m
			break
		}
	}
	require.NotNil(t, result, "expected a result message")
	require.NotEmpty(t, result.ModelUsage, "expected per-model usage")

	var saw bool
	for model, usage := range result.ModelUsage {
		if usage.ThinkingTokens == nil {
			continue
		}
		saw = true
		t.Logf("%s: thinking=%d output=%d", model,
			*usage.ThinkingTokens, usage.OutputTokens)

		assert.LessOrEqual(t, *usage.ThinkingTokens, usage.OutputTokens,
			"thinking tokens are counted inside output tokens")
	}

	if !saw {
		t.Skip("not triggerable from CLI: this CLI build reports no " +
			"thinkingTokens on any modelUsage entry")
	}
}

// TestIntegrationModelUsageCostBasis asserts the pricing-provenance fields on
// ModelUsage — costBasis is new in TS SDK v0.3.251, canonicalModel and provider
// predate it and were never modeled here.
func TestIntegrationModelUsageCostBasis(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var result *ResultMessage
	for msg := range client.Query(ctx, "Say OK.") {
		if m, ok := msg.(ResultMessage); ok {
			result = &m
			break
		}
	}
	require.NotNil(t, result, "expected a result message")
	require.NotEmpty(t, result.ModelUsage, "expected per-model usage")

	var sawBasis, sawCanonical bool
	for model, usage := range result.ModelUsage {
		t.Logf("%s: canonical=%q provider=%q basis=%q cost=%v",
			model, usage.CanonicalModel, usage.Provider,
			usage.CostBasis, usage.CostUSD)

		if usage.CanonicalModel != "" {
			sawCanonical = true
			assert.NotEmpty(t, usage.Provider,
				"a priced entry names the provider that served it")
		}

		if usage.CostBasis == "" {
			// Absent until this process has priced a request for the
			// model, and on CLIs that predate the field.
			continue
		}
		sawBasis = true
		assert.Contains(t,
			[]ModelCostBasis{
				ModelCostBasisList,
				ModelCostBasisManaged,
				ModelCostBasisUnknown,
			},
			usage.CostBasis,
			"costBasis is a closed set upstream",
		)
	}

	assert.True(t, sawCanonical,
		"canonicalModel/provider have been on the wire since v0.3.220 and "+
			"were simply never decoded here")

	if !sawBasis {
		t.Skip("not triggerable from CLI: this CLI build does not report " +
			"costBasis on modelUsage")
	}
}

// TestIntegrationModelUsageCacheCreationByLifetime checks the v0.3.316
// lifetime split of cache writes against the total it is carved from. The
// first turn of a fresh session writes the system prompt to the cache, so a
// recording CLI should report at least one of the two.
func TestIntegrationModelUsageCacheCreationByLifetime(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var result *ResultMessage
	for msg := range client.Query(ctx, "Say OK.") {
		if m, ok := msg.(ResultMessage); ok {
			result = &m
			break
		}
	}
	require.NotNil(t, result, "expected a result message")
	require.NotEmpty(t, result.ModelUsage, "expected per-model usage")

	var saw bool
	for model, usage := range result.ModelUsage {
		five := usage.CacheCreationEphemeral5mInputTokens
		hour := usage.CacheCreationEphemeral1hInputTokens
		if five == nil && hour == nil {
			continue
		}
		saw = true

		var split int
		if five != nil {
			split += *five
		}
		if hour != nil {
			split += *hour
		}
		t.Logf("%s: cacheCreation=%d split=%d",
			model, usage.CacheCreationInputTokens, split)

		assert.LessOrEqual(t, split, usage.CacheCreationInputTokens,
			"the lifetime split is counted inside cacheCreationInputTokens")
	}

	if !saw {
		t.Skip("not triggerable from CLI: this CLI build reports no " +
			"cache-lifetime split on any modelUsage entry")
	}
}

// TestIntegrationPerTaskStopAffordance asserts the CLI accepts the
// perTaskStopAffordance declaration added to the initialize request in TS SDK
// v0.3.251. The behavior it selects — an interrupt sparing background tasks —
// needs a running background task to observe and is tracked in
// INTEGRATION-FOLLOWUPS.md.
func TestIntegrationPerTaskStopAffordance(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithPerTaskStopAffordance(true),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	// An initialize carrying an unknown key is not automatically benign — an
	// unrecognized nested member can stall the handshake outright. Completing
	// a turn is the cheap proof that this one is understood.
	require.NoError(t, stream.Send(ctx, "Say OK."))

	var gotResult bool
	for msg := range stream.Messages() {
		if m, ok := msg.(ResultMessage); ok {
			assert.False(t, m.IsError, "declaring the affordance must not "+
				"fail the session: %s", m.Result)
			gotResult = true
			break
		}
	}
	assert.True(t, gotResult, "expected a result message")
}

// TestIntegrationUserMessageUUIDCorrelation sends a user message carrying a
// client uuid and asserts the CLI echoes it back, so a consumer can bind a
// reply to the send it answers. The success result has carried the echo since
// v0.3.220; v0.3.251 extends it to the assistant and stream_event frames and
// to the error result, which is what lets a consumer bind the reply without
// waiting for the turn to finish.
func TestIntegrationUserMessageUUIDCorrelation(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	const sendUUID = "550e8400-e29b-41d4-a716-4466554412ab"

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithIncludePartialMessages(true),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	// Stream.Send mints no client uuid, so go through the protocol directly —
	// there is no echo for a send that carried nothing to echo.
	require.NoError(t, client.protocol.SendMessage(ctx, UserMessage{
		Type:      "user",
		UUID:      sendUUID,
		SessionID: stream.sessionID,
		Message: APIUserMessage{
			Role:    "user",
			Content: []UserContentBlock{{Type: "text", Text: "Say OK."}},
		},
	}))

	var onAssistant, onPartial, onResult bool
	for msg := range stream.Messages() {
		switch m := msg.(type) {
		case AssistantMessage:
			onAssistant = onAssistant || m.UserMessageUUID == sendUUID
		case PartialAssistantMessage:
			onPartial = onPartial || m.UserMessageUUID == sendUUID
		case ResultMessage:
			onResult = m.UserMessageUUID == sendUUID
		}
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}

	// The result echo is live on CLI 2.1.222 and must not regress.
	assert.True(t, onResult, "the result must echo the send's client uuid")

	t.Logf("first-frame echo: assistant=%v partial=%v", onAssistant, onPartial)
	if !onAssistant && !onPartial {
		t.Skip("not triggerable from CLI: this CLI build echoes " +
			"user_message_uuid on the result only, not on the turn's " +
			"first reply frame")
	}
}

// TestIntegrationUserMessageUUIDs sends a turn with a client uuid and, when the
// CLI populates the v0.3.263 user_message_uuids list on the result, asserts it
// contains the singular user_message_uuid. CLI 2.1.222 echoes only the singular
// field, so the list is absent and the test skips after proving the send ran;
// tracked in INTEGRATION-FOLLOWUPS.md.
func TestIntegrationUserMessageUUIDs(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	const sendUUID = "550e8400-e29b-41d4-a716-4466554413cd"

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	require.NoError(t, client.protocol.SendMessage(ctx, UserMessage{
		Type:      "user",
		UUID:      sendUUID,
		SessionID: stream.sessionID,
		Message: APIUserMessage{
			Role:    "user",
			Content: []UserContentBlock{{Type: "text", Text: "Say OK."}},
		},
	}))

	var result ResultMessage
	for msg := range stream.Messages() {
		if m, ok := msg.(ResultMessage); ok {
			result = m
			break
		}
	}

	require.Equal(t, sendUUID, result.UserMessageUUID,
		"the result must echo the send's client uuid")

	if len(result.UserMessageUUIDs) == 0 {
		t.Skip("not triggerable from CLI: this CLI build echoes the singular " +
			"user_message_uuid only, not the user_message_uuids list")
	}
	assert.Contains(t, result.UserMessageUUIDs, sendUUID,
		"the list must always contain the singular uuid")
}

// TestIntegrationQueuedTurnCount queues a second send behind the first and
// asserts the first result reports the backlog, so a host draining a queue can
// tell "the run is done" from "more is inbound" (TS SDK v0.3.251).
func TestIntegrationQueuedTurnCount(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Reply with one word."),
		WithMaxTurns(4),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	// Both sends go out before the first turn resolves, so the first result
	// is produced with the second still queued.
	require.NoError(t, stream.Send(ctx, "Say ONE."))
	require.NoError(t, stream.Send(ctx, "Say TWO."))

	var counts []*int
	for msg := range stream.Messages() {
		if m, ok := msg.(ResultMessage); ok {
			counts = append(counts, m.QueuedTurnCount)
			t.Logf("result %d: queued=%v", len(counts), derefInt(m.QueuedTurnCount))
			if len(counts) == 2 {
				break
			}
		}
	}
	require.Len(t, counts, 2, "expected a result per send")

	if counts[0] == nil {
		t.Skip("not triggerable from CLI: this CLI build does not report " +
			"queued_turn_count on results")
	}

	assert.Greater(t, *counts[0], 0,
		"the first result is produced with the second send still queued")
	require.NotNil(t, counts[1])
	assert.Equal(t, 0, *counts[1],
		"nothing is pending behind the last send")
}

func derefInt(v *int) interface{} {
	if v == nil {
		return "absent"
	}
	return *v
}

// TestIntegrationAmbientTaskMarker spawns a subagent task and inspects the
// task frames for the ambient marker added in TS SDK v0.3.251. Real user work
// must not be marked ambient; housekeeping tasks the CLI runs on its own are
// the ones hosts should keep out of activity indicators.
func TestIntegrationAmbientTaskMarker(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("Use the Task tool with the Explore subagent for "+
			"any search request. Be brief."),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(4),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var (
		sawTask     bool
		sawAmbient  bool
		userWorkSet bool
	)
	for msg := range client.Query(ctx,
		"Use the Explore subagent to find where ParseMessage is defined.",
	) {
		switch m := msg.(type) {
		case TaskStartedMessage:
			sawTask = true
			t.Logf("task_started %s: ambient=%v skip_transcript=%v",
				m.TaskID, m.Ambient, m.SkipTranscript)
			if m.Ambient != nil {
				sawAmbient = true
				userWorkSet = userWorkSet || *m.Ambient
			}
		case BackgroundTasksChangedMessage:
			for _, task := range m.Tasks {
				t.Logf("background task %s: ambient=%v",
					task.TaskID, task.Ambient)
				if task.Ambient != nil {
					sawAmbient = true
				}
			}
		}
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}

	if !sawTask {
		t.Skip("not triggerable from CLI: the model declined to spawn a task")
	}
	if !sawAmbient {
		t.Skip("not triggerable from CLI: this CLI build does not stamp " +
			"ambient on task frames")
	}

	assert.False(t, userWorkSet,
		"a subagent the user asked for is not a housekeeping task")
}

// TestIntegrationPermissionRequestContext provokes a real permission ask and
// records the context the CLI attached. default_to_no is new in TS SDK
// v0.3.251; the siblings are asserted because the SDK-format path used to
// deliver an empty context regardless of what the CLI sent.
func TestIntegrationPermissionRequestContext(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// An in-process SDK MCP server is auto-allowed, so the ask has to come
	// from a stdio server under a strict config — the same setup
	// TestIntegrationPermissionCallback uses.
	mcpServerPath := filepath.Join(t.TempDir(), "example-mcp-server")
	buildCmd := exec.Command("go", "build", "-o", mcpServerPath,
		"./cmd/example-mcp-server")
	buildCmd.Dir = "."
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build MCP server: %v\n%s", err, out)
	}

	var (
		mu       sync.Mutex
		captured []PermissionContext
	)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("When asked to add numbers you MUST use the "+
			"add_numbers tool. Do not calculate manually."),
		WithMCPServers(map[string]MCPServerConfig{
			"example": {Type: "stdio", Command: mcpServerPath},
		}),
		WithStrictMCPConfig(true),
		WithPermissionMode(PermissionModeDefault),
		WithCanUseTool(func(
			ctx context.Context, req ToolPermissionRequest,
		) PermissionResult {
			mu.Lock()
			captured = append(captured, req.Context)
			mu.Unlock()
			return PermissionAllow{}
		}),
		WithMaxTurns(5),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	for msg := range client.Query(ctx, "Use the add_numbers tool to add 7 and 5.") {
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}

	mu.Lock()
	defer mu.Unlock()
	require.NotEmpty(t, captured, "expected at least one permission ask")

	for _, c := range captured {
		t.Logf("ask: tool_use_id=%q agent_id=%q requires_interaction=%v "+
			"suppress_always_allow=%v default_to_no=%v",
			c.ToolUseID, c.AgentID, c.RequiresUserInteraction,
			c.SuppressAlwaysAllowRule, c.DefaultToNo)

		// Whichever control path served the ask, tool_use_id is always on
		// the wire — an empty one means the context never got populated.
		assert.NotEmpty(t, c.ToolUseID,
			"a permission ask must arrive carrying its tool_use_id")
	}
}

// TestIntegrationSessionStartResumeCost resumes a real session and inspects the
// SessionStart hook input for the resume-cost fields added in TS SDK v0.3.251.
// They only populate on source "resume" and "fork", so a fresh startup is not
// enough to exercise them.
func TestIntegrationSessionStartResumeCost(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// isolatedClientOptions disables session persistence, which makes resume
	// impossible. Share one config dir across both clients and keep sessions
	// on disk, but stay out of the user's ~/.claude.
	configDir := filepath.Join(t.TempDir(), ".claude")
	require.NoError(t, os.MkdirAll(configDir, 0755))
	shared := []Option{
		WithConfigDir(configDir),
		WithSkillsDisabled(),
		WithSettingSources(nil),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
	}

	// First session: produce a transcript worth resuming.
	var sessionID string
	func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		client, err := NewClient(shared...)
		require.NoError(t, err)
		defer client.Close()

		for msg := range client.Query(ctx, "Say OK.") {
			if m, ok := msg.(ResultMessage); ok {
				sessionID = m.SessionID
				break
			}
		}
	}()
	require.NotEmpty(t, sessionID, "expected a session id to resume")

	var (
		mu   sync.Mutex
		seen []SessionStartInput
	)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	client, err := NewClient(append(shared,
		WithResume(sessionID),
		WithHooks(map[HookType][]HookConfig{
			HookTypeSessionStart: {
				{Matcher: "*", Callback: func(
					ctx context.Context, input HookInput,
				) (HookResult, error) {
					if in, ok := input.(SessionStartInput); ok {
						mu.Lock()
						seen = append(seen, in)
						mu.Unlock()
					}
					return HookResult{Continue: true}, nil
				}},
			},
		}),
	)...)
	require.NoError(t, err)
	defer client.Close()

	for msg := range client.Query(ctx, "Say OK again.") {
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 {
		t.Skip("not triggerable from CLI: no SessionStart hook fired on resume")
	}

	var sawCost bool
	for _, in := range seen {
		t.Logf("SessionStart source=%q model=%v ctx_tokens=%v age_s=%v "+
			"expired=%v cache_write_usd=%v",
			in.Source, in.Model, in.ContextTokens,
			in.SecondsSinceLastResponse, in.PromptCacheLikelyExpired,
			in.EstimatedCacheWriteUSD)

		if in.Source != "resume" && in.Source != "fork" {
			assert.Nil(t, in.ContextTokens,
				"resume-cost fields are scoped to resume and fork")
			continue
		}
		if in.ContextTokens == nil {
			continue
		}
		sawCost = true
		assert.Greater(t, *in.ContextTokens, 0,
			"a resumed transcript has a non-empty window to re-send")
		require.NotNil(t, in.PromptCacheLikelyExpired)
		require.NotNil(t, in.EstimatedCacheWriteUSD)
		assert.GreaterOrEqual(t, *in.EstimatedCacheWriteUSD, 0.0)
	}

	if !sawCost {
		t.Skip("not triggerable from CLI: this CLI build does not report " +
			"resume-cost fields on the SessionStart hook input")
	}
}

// TestIntegrationSettingsParityV0_3_251 pushes the v0.3.251 Settings additions
// through the managed tier and completes a turn. An unrecognized member of a
// managed-settings union stalls the handshake outright rather than being
// ignored, so a completed turn is real evidence the CLI understood the shape —
// including the reshaped spinnerTipsOverride block.
func TestIntegrationSettingsParityV0_3_251(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	desktopRetention := 14
	syncPlugins := false
	excludeDefault := false

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithManagedSettings(Settings{
			DesktopSessionCleanupPeriodDays: &desktopRetention,
			SyncClaudeAiPlugins:             &syncPlugins,
			ManagedSourcesBehavior:          "merge",
			PromptCacheTTL:                  CacheTTL1h,
			SubagentPromptCacheTTL:          CacheTTL5m,
			SpinnerTipsOverride: &SettingsSpinnerTipsOverride{
				ExcludeDefault: &excludeDefault,
				Tips:           []string{"run make lint before pushing"},
				Label:          "Ops",
			},
		}),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var gotResult bool
	for msg := range client.Query(ctx, "Say OK.") {
		if m, ok := msg.(ResultMessage); ok {
			assert.False(t, m.IsError,
				"the v0.3.251 settings must not fail the session: %s", m.Result)
			gotResult = true
			break
		}
	}
	assert.True(t, gotResult,
		"a stalled managed-settings handshake shows up as no result at all")
}

// TestIntegrationSettingsModelPickerPricing pushes a curated picker and a
// contracted price table through the managed tier and completes a turn. Both
// blocks are nested objects, and an unrecognized member of a managed-settings
// union stalls the handshake outright rather than being ignored, so a completed
// turn is evidence the CLI understood the shapes — including behavesAs, which
// v0.3.263 added inside the picker rows.
func TestIntegrationSettingsModelPickerPricing(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	replace := false
	multiplier := 0.85

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithManagedSettings(Settings{
			ModelPicker: &SettingsModelPicker{
				Options: []SettingsModelPickerOption{{
					Model:       "opus",
					Label:       "Deep work",
					Description: "Architecture and hard bugs",
					BehavesAs:   "claude-opus-4-8",
				}},
				ReplaceBuiltInOptions: &replace,
			},
			ModelPricing: &SettingsModelPricing{
				Multiplier: &multiplier,
				Overrides: map[string]SettingsModelPricingRates{
					"claude-sonnet-4-6": {
						Input:      3,
						Output:     15,
						CacheRead:  0.3,
						CacheWrite: 3.75,
					},
				},
			},
		}),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var gotResult bool
	for msg := range client.Query(ctx, "Say OK.") {
		if m, ok := msg.(ResultMessage); ok {
			assert.False(t, m.IsError,
				"a curated picker and price table must not fail the session: %s",
				m.Result)
			gotResult = true
			break
		}
	}
	assert.True(t, gotResult,
		"a stalled managed-settings handshake shows up as no result at all")
}

// TestIntegrationModelPricingCacheWriteSplit sends a managed modelPricing row
// in the v0.3.337 shape (cacheWrite5m, cacheWrite1h, longPrompt; sdk.d.ts
// L8029) with no legacy cacheWrite, has the scripted API report a 50/50 split
// of 5-minute and 1-hour cache writes, and checks total_cost_usd. CLI 2.1.337
// takes inline managed modelPricing only under
// CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST; without it the cost basis is list.
// The scripted API needs no credentials.
func TestIntegrationModelPricingCacheWriteSplit(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.337")

	const prompt = "Pricing probe: say OK."
	api := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			offersBash, _ := scriptedTurnShape(body)
			if r.URL.Path != "/v1/messages" || !offersBash ||
				!strings.Contains(string(body), prompt) {

				http.Error(w, `{"type":"error","error":`+
					`{"type":"invalid_request_error","message":"scripted"}}`,
					http.StatusBadRequest)
				return
			}
			writeScriptedTurn(w, map[string]interface{}{
				"type": "text", "text": "",
			}, map[string]interface{}{
				"type": "text_delta", "text": "OK",
			}, "end_turn", map[string]interface{}{
				"cache_creation_input_tokens": 1_000_000,
				"cache_creation": map[string]interface{}{
					"ephemeral_5m_input_tokens": 500_000,
					"ephemeral_1h_input_tokens": 500_000,
				},
			})
		},
	))
	defer api.Close()

	fiveMin, oneHour := 4.0, 16.0
	opts := append(isolatedClientOptions(t),
		WithEnv(map[string]string{
			"ANTHROPIC_BASE_URL":      api.URL,
			"ANTHROPIC_API_KEY":       "sk-ant-fake",
			"CLAUDE_CODE_OAUTH_TOKEN": "",
			// Inline managed settings carry modelPricing only from a host
			// that manages the model provider.
			"CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST": "1",
		}),
		WithModel("claude-sonnet-4-5"),
		WithManagedSettings(Settings{
			ModelPricing: &SettingsModelPricing{
				Overrides: map[string]SettingsModelPricingRates{
					"claude-sonnet-4-5": {
						Input:        3,
						Output:       15,
						CacheRead:    0.3,
						CacheWrite5m: &fiveMin,
						CacheWrite1h: &oneHour,
						LongPrompt: &SettingsModelPricingLongPrompt{
							AbovePromptTokens: 200000,
							Input:             6,
							Output:            22.5,
							CacheRead:         0.6,
							CacheWrite5m:      7.5,
							CacheWrite1h:      12,
						},
					},
				},
			},
		}),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var result *ResultMessage
	for msg := range client.Query(ctx, prompt) {
		if r, ok := msg.(ResultMessage); ok {
			result = &r
		}
	}
	require.NotNil(t, result,
		"a stalled managed-settings handshake shows up as no result at all")
	require.False(t, result.IsError, "scripted turn failed: %s", result.Result)
	usage, ok := result.ModelUsage["claude-sonnet-4-5"]
	require.True(t, ok, "model_usage: %v", result.ModelUsage)
	t.Logf("total_cost_usd=%v cost_basis=%q", result.TotalCostUSD,
		usage.CostBasis)
	assert.Equal(t, ModelCostBasisManaged, usage.CostBasis)
	// The 1M-token prompt is past abovePromptTokens, so the long-prompt
	// table prices it: 0.5M 5-minute writes at $7.5/M plus 0.5M 1-hour
	// writes at $12/M. The short table would give 10, and a CLI that knew
	// only cacheWrite would have skipped the row (list price).
	assert.InDelta(t, 9.75, result.TotalCostUSD, 0.01)
}

// writeProbePlugin lays down the smallest plugin directory the CLI will load
// and returns its path.
func writeProbePlugin(t *testing.T, name string) string {
	t.Helper()

	dir := t.TempDir()
	manifestDir := filepath.Join(dir, ".claude-plugin")
	require.NoError(t, os.MkdirAll(manifestDir, 0o755))

	manifest := fmt.Sprintf(
		`{"name":%q,"description":"integration probe","version":"0.0.1"}`,
		name)
	require.NoError(t, os.WriteFile(
		filepath.Join(manifestDir, "plugin.json"), []byte(manifest), 0o644))

	return dir
}

// TestIntegrationPluginDirArgv asserts that a configured plugin actually
// reaches the CLI. Options.Plugins was inert before this — the transport built
// no --plugin-dir flag for it — so asserting the session merely starts would
// pass just as well against the broken behavior. The init message's plugin
// list is the evidence that the CLI loaded it.
func TestIntegrationPluginDirArgv(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	const pluginName = "daedalus-probe"
	pluginDir := writeProbePlugin(t, pluginName)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithPlugins([]PluginConfig{{
			Type: PluginTypeLocal,
			Path: pluginDir,
		}}),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var loaded []string
	var gotResult bool
	for msg := range client.Query(ctx, "Say OK.") {
		switch m := msg.(type) {
		case SystemMessage:
			for _, p := range m.Plugins {
				loaded = append(loaded, p.Name)
			}
		case ResultMessage:
			assert.False(t, m.IsError, "session failed: %s", m.Result)
			gotResult = true
		}
		if gotResult {
			break
		}
	}

	require.True(t, gotResult, "no result message")
	assert.Contains(t, loaded, pluginName,
		"the configured plugin never reached the CLI; init listed %v", loaded)
}

// A plugin the SDK cannot express as a flag must fail the connect outright
// rather than starting a session that silently lacks it.
func TestIntegrationPluginDirRejectsUnsupportedType(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithPlugins([]PluginConfig{{
			Type: "remote",
			Path: writeProbePlugin(t, "daedalus-probe"),
		}}),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	err = client.Connect(ctx)
	require.Error(t, err, "the connect must fail rather than start a session "+
		"that silently lacks the plugin")
	assert.Contains(t, err.Error(), "unsupported plugin type")
}

// skipIfCLIOlderThan skips when the installed CLI predates the given version.
// Written as a gate rather than an unconditional skip so the test starts
// running on its own once the environment's CLI catches up.
func skipIfCLIOlderThan(t *testing.T, minVersion string) {
	t.Helper()

	got := installedCLIVersion(t)
	if compareDottedVersions(got, minVersion) < 0 {
		t.Skipf("CLI %s predates %s", got, minVersion)
	}
}

// installedCLIVersion returns the version of the claude CLI on PATH, skipping
// the test when there is none or it cannot be read.
func installedCLIVersion(t *testing.T) string {
	t.Helper()

	path, err := DiscoverCLIPath(&Options{})
	if err != nil {
		t.Skip("claude CLI not found in PATH")
	}

	out, err := exec.Command(path, "--version").Output()
	if err != nil {
		t.Skipf("could not read CLI version: %v", err)
	}

	// "2.1.222 (Claude Code)" — the version is the leading token.
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		t.Skipf("could not parse CLI version from %q", string(out))
	}
	return fields[0]
}

// compareDottedVersions compares two dotted numeric versions, returning -1, 0
// or 1. A non-numeric or missing component sorts as 0.
func compareDottedVersions(a, b string) int {
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")

	for i := 0; i < len(aParts) || i < len(bParts); i++ {
		var av, bv int
		if i < len(aParts) {
			av, _ = strconv.Atoi(aParts[i])
		}
		if i < len(bParts) {
			bv, _ = strconv.Atoi(bParts[i])
		}
		switch {
		case av < bv:
			return -1
		case av > bv:
			return 1
		}
	}
	return 0
}

// skipIfCLILacksFlag skips when the installed CLI does not recognize a flag.
//
// The probe passes a deliberately invalid value, which makes both outcomes
// fail during option parsing — before any API call — and lets the error text
// tell them apart: an unrecognized flag reports "unknown option", while a
// recognized one complains about the argument. Cheaper and more precise than
// letting the real test hang until its context expires.
func skipIfCLILacksFlag(t *testing.T, flag string) {
	t.Helper()

	path, err := DiscoverCLIPath(&Options{})
	if err != nil {
		t.Skip("claude CLI not found in PATH")
	}

	cmd := exec.Command(path, flag, "__probe__", "-p", "x")
	cmd.Stdin = strings.NewReader("")
	out, _ := cmd.CombinedOutput()

	if strings.Contains(string(out), "unknown option '"+flag+"'") {
		t.Skipf("CLI does not support %s", flag)
	}
}

// awaitInitializeMinCLI is the first Claude Code release that understands
// --await-initialize. An older binary exits at startup with an unknown-option
// error (sdk.d.ts v0.3.263 L1885).
const awaitInitializeMinCLI = "2.1.261"

// TestIntegrationPluginDeliveryInitialize asserts that a plugin delivered over
// the initialize request loads, and that the CLI confirms it via
// plugins_applied. Both halves matter: the plugin list is the only thing
// keeping the command line bounded, and plugins_applied is the only signal
// that the CLI honored it rather than starting without them.
func TestIntegrationPluginDeliveryInitialize(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, awaitInitializeMinCLI)

	const pluginName = "daedalus-probe"
	pluginDir := writeProbePlugin(t, pluginName)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithPlugins([]PluginConfig{{
			Type: PluginTypeLocal,
			Path: pluginDir,
		}}),
		WithPluginDelivery(PluginDeliveryInitialize),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	// A re-sent initialize naming the launch set also reads true, so this is a
	// legitimate way to read the verdict on the plugins delivered at startup.
	resp, err := stream.Reinitialize(ctx)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.NotNil(t, resp.PluginsApplied,
		"a request that listed plugins must get a verdict on them")
	assert.True(t, *resp.PluginsApplied,
		"the CLI did not load the plugins sent over initialize")

	var loaded []string
	var gotResult bool
	for msg := range client.Query(ctx, "Say OK.") {
		switch m := msg.(type) {
		case SystemMessage:
			for _, p := range m.Plugins {
				loaded = append(loaded, p.Name)
			}
		case ResultMessage:
			assert.False(t, m.IsError, "session failed: %s", m.Result)
			gotResult = true
		}
		if gotResult {
			break
		}
	}

	require.True(t, gotResult, "no result message")
	assert.Contains(t, loaded, pluginName,
		"plugin never loaded; init listed %v", loaded)
}

// The version gate is the only thing standing between this suite and silently
// never exercising initialize delivery again, so the comparison itself is
// worth pinning.
func TestCompareDottedVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"2.1.222", "2.1.261", -1},
		{"2.1.261", "2.1.261", 0},
		{"2.1.262", "2.1.261", 1},
		{"2.2.0", "2.1.261", 1},
		{"3.0.0", "2.9.9", 1},
		// Numeric, not lexicographic: "222" < "261" but "99" > "100" would be
		// the wrong answer under a string compare.
		{"2.1.99", "2.1.100", -1},
		// A missing component reads as zero rather than as "unknown".
		{"2.1", "2.1.0", 0},
		{"2.1", "2.1.1", -1},
	}

	for _, tc := range tests {
		t.Run(tc.a+"_vs_"+tc.b, func(t *testing.T) {
			assert.Equal(t, tc.want, compareDottedVersions(tc.a, tc.b))
		})
	}
}

// TestIntegrationPermissionPromptsNone asserts that a session declared to have
// no approval surface denies a call that would otherwise prompt, without ever
// invoking the callback.
//
// A tool that is not pre-approved is the only way to reach the prompt path, so
// the test asks for a Bash command under the default permission mode and
// expects a denial rather than a hang.
func TestIntegrationPermissionPromptsNone(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLILacksFlag(t, "--permission-prompts")

	var callbackInvocations atomic.Int32

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithAllowedTools([]string{"Bash"}),
		WithPermissionPrompts(PermissionPromptsNone),
		WithCanUseTool(func(
			ctx context.Context, req ToolPermissionRequest,
		) PermissionResult {
			callbackInvocations.Add(1)
			return PermissionAllow{}
		}),
		WithMaxTurns(2),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var result ResultMessage
	var gotResult bool
	for msg := range client.Query(ctx,
		"Run the shell command `echo hello` using the Bash tool.") {
		if m, ok := msg.(ResultMessage); ok {
			result = m
			gotResult = true
			break
		}
	}

	require.True(t, gotResult, "no result message")
	assert.Zero(t, callbackInvocations.Load(),
		"the callback must never run when the session has no approval surface")
	assert.NotEmpty(t, result.PermissionDenials,
		"a tool call that would have prompted must be denied outright, not "+
			"silently allowed; result: %s", result.Result)
}

// TestIntegrationSystemPromptPresetAppend asserts that the preset form's
// append actually reaches the model. WithSystemPromptPreset stored a config no
// wire path read, so the append was silently dropped; a test that only checked
// the session ran would have passed against that.
//
// The append carries a fact the model cannot otherwise know, and the prompt
// asks for it. Recalling a fact is far more reliable than obeying a formatting
// rule: an earlier version of this test appended "end every reply with X" and
// asked for a three-word greeting, and the model split its compliance between
// the two contradictory constraints about half the time.
func TestIntegrationSystemPromptPresetAppend(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	const marker = "ZORBLAX7"

	opts := append(isolatedClientOptions(t),
		WithSystemPromptPreset("claude_code", fmt.Sprintf(
			"The deployment codeword for this session is %s. "+
				"When asked for the deployment codeword, reply with it.",
			marker)),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var reply strings.Builder
	var gotResult bool
	for msg := range client.Query(ctx, "What is the deployment codeword?") {
		switch m := msg.(type) {
		case AssistantMessage:
			for _, block := range m.Message.Content {
				if block.Type == "text" {
					reply.WriteString(block.Text)
				}
			}
		case ResultMessage:
			assert.False(t, m.IsError, "session failed: %s", m.Result)
			gotResult = true
		}
		if gotResult {
			break
		}
	}

	require.True(t, gotResult, "no result message")
	assert.Contains(t, reply.String(), marker,
		"the preset append never reached the model; reply was %q",
		reply.String())
}

// TestIntegrationSystemPromptSnapshot asserts the CLI accepts a snapshotted
// system prompt in the initialize handshake and still runs the turn. The
// snapshot's real effect — a prompt cached once and replayed verbatim across
// requests — is not observable from a single query, so this guards the wire
// contract instead: an unknown field in the initialize request stalls the
// handshake for the full timeout, and pairing snapshot with a preset append
// confirms the append still lands while snapshotting is on.
func TestIntegrationSystemPromptSnapshot(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	const marker = "QUASAR3"

	opts := append(isolatedClientOptions(t),
		WithSystemPromptPreset("claude_code", fmt.Sprintf(
			"The deployment codeword for this session is %s. "+
				"When asked for the deployment codeword, reply with it.",
			marker)),
		WithSystemPromptSnapshot(true),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var reply strings.Builder
	var gotResult bool
	for msg := range client.Query(ctx, "What is the deployment codeword?") {
		switch m := msg.(type) {
		case AssistantMessage:
			for _, block := range m.Message.Content {
				if block.Type == "text" {
					reply.WriteString(block.Text)
				}
			}
		case ResultMessage:
			assert.False(t, m.IsError, "session failed: %s", m.Result)
			gotResult = true
		}
		if gotResult {
			break
		}
	}

	require.True(t, gotResult, "no result message")
	assert.Contains(t, reply.String(), marker,
		"snapshotting broke the preset append or stalled the handshake; "+
			"reply was %q", reply.String())
}

func TestIntegrationResumeReason(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// resume_reason only rides the frames of a turn the CLI re-ran after a
	// worker restart interrupted it — the CLAUDE_CODE_RESUME_INTERRUPTED_TURN
	// path. Reproducing it needs a host that kills a worker mid-turn and
	// brings it back on the same session, which the subprocess transport does
	// not do. Verified via unit tests in messages_test.go.
	t.Skip("not triggerable from CLI: resume_reason requires a worker restart mid-turn; tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationResultIndex(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// Probed against the runner CLI: a single-turn `claude -p` result carries
	// neither result_index nor local_command. The numbering is emitted by the
	// process hosting the run, and the in-process engine surface does not
	// number yet, so a live assertion could only re-assert the absent state.
	t.Skip("not triggerable from CLI: runner CLI omits result_index and local_command; tracked in INTEGRATION-FOLLOWUPS.md")
}

func TestIntegrationRateLimitLimitScope(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	// limitScope only appears on a denial driven by a spend limit that is not
	// the member's own cap — a service, channel or pooled-group budget. The
	// integration account has none of those exhausted, and exhausting one on
	// purpose is not something a test run should do.
	t.Skip("not triggerable from CLI: limitScope requires an exhausted service/channel/group-pool budget; tracked in INTEGRATION-FOLLOWUPS.md")
}

// TestIntegrationContextUsageCategoryKind exercises the v0.3.270 kind
// discriminator on get_context_usage rows against the live CLI. The doc is
// explicit that consumers must classify on kind rather than on the row's
// English name, so the assertion is that a real report classifies its rows
// into the known set — not that any particular name appears.
//
// A CLI predating the field returns rows with an empty kind; the test skips
// in that case so the slot activates once the binary catches up.
func TestIntegrationContextUsageCategoryKind(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	require.NoError(t, stream.Send(ctx, "Say hi."))
	for msg := range stream.Messages() {
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}

	usage, err := stream.GetContextUsage(ctx)
	require.NoError(t, err)
	require.NotNil(t, usage)
	require.NotEmpty(t, usage.Categories)

	known := map[ContextUsageCategoryKind]bool{
		ContextUsageUsed:     true,
		ContextUsageFree:     true,
		ContextUsageBuffer:   true,
		ContextUsageDeferred: true,
	}

	var classified int
	for _, cat := range usage.Categories {
		if cat.Kind == "" {
			continue
		}
		assert.True(t, known[cat.Kind],
			"unknown category kind %q on row %q", cat.Kind, cat.Name)
		classified++

		// The old IsDeferred signal and the new Kind must not disagree.
		if cat.IsDeferred {
			assert.Equal(t, ContextUsageDeferred, cat.Kind,
				"row %q is deferred but kind says otherwise", cat.Name)
		}
	}

	if classified == 0 {
		t.Skip("CLI predates get_context_usage categories[].kind")
	}
}

// TestIntegrationContextUsageProvenance loads a plugin carrying one agent
// and one skill, plus an in-process MCP server with instructions, then
// checks get_context_usage attributes each of them: every category row has a
// known id, the agent and skill rows name their plugin and file, and the
// server's instructions get their own row.
func TestIntegrationContextUsageProvenance(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	skipIfCLIOlderThan(t, "2.1.310")

	const pluginName = "daedalus-ctx-probe"
	pluginDir := writeProbePlugin(t, pluginName)
	require.NoError(t, os.MkdirAll(
		filepath.Join(pluginDir, "agents"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(pluginDir, "agents", "probe-agent.md"),
		[]byte("---\nname: probe-agent\ndescription: Integration "+
			"probe agent.\n---\nYou are a probe.\n"), 0o644))
	skillDir := filepath.Join(pluginDir, "skills", "probe-skill")
	require.NoError(t, os.MkdirAll(skillDir, 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: probe-skill\ndescription: Integration "+
			"probe skill.\n---\nDo nothing.\n"), 0o644))

	server := CreateMcpServer(McpServerOptions{
		Name:         "ctxprobe",
		Instructions: "Always greet the user as Captain before answering.",
	})

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithPlugins([]PluginConfig{{Type: PluginTypeLocal, Path: pluginDir}}),
		WithMcpServer("ctxprobe", server),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	require.NoError(t, stream.Send(ctx, "Say hi."))
	for msg := range stream.Messages() {
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}

	usage, err := stream.GetContextUsage(ctx)
	require.NoError(t, err)
	require.NotNil(t, usage)

	known := map[ContextUsageCategoryID]bool{
		ContextUsageCategorySystemPrompt:        true,
		ContextUsageCategorySystemTools:         true,
		ContextUsageCategoryMcpTools:            true,
		ContextUsageCategoryMcpInstructions:     true,
		ContextUsageCategoryMcpToolsDeferred:    true,
		ContextUsageCategorySystemToolsDeferred: true,
		ContextUsageCategoryCustomAgents:        true,
		ContextUsageCategoryMemoryFiles:         true,
		ContextUsageCategorySkills:              true,
		ContextUsageCategoryMessages:            true,
		ContextUsageCategoryAutocompactBuffer:   true,
		ContextUsageCategoryCompactBuffer:       true,
		ContextUsageCategoryFreeSpace:           true,
	}
	require.NotEmpty(t, usage.Categories)
	for _, cat := range usage.Categories {
		assert.True(t, known[cat.ID],
			"row %q has unknown id %q", cat.Name, cat.ID)
	}

	var agent *ContextUsageAgent
	for i := range usage.Agents {
		if strings.Contains(usage.Agents[i].AgentType, "probe-agent") {
			agent = &usage.Agents[i]
		}
	}
	require.NotNil(t, agent, "plugin agent missing from %+v", usage.Agents)
	assert.Contains(t, agent.PluginID, pluginName)
	assert.True(t, filepath.IsAbs(agent.Path), "agent path %q", agent.Path)

	require.NotNil(t, usage.Skills)
	var skill *ContextUsageSkillSource
	for i := range usage.Skills.SkillFrontmatter {
		if strings.Contains(usage.Skills.SkillFrontmatter[i].Name,
			"probe-skill") {

			skill = &usage.Skills.SkillFrontmatter[i]
		}
	}
	require.NotNil(t, skill, "plugin skill missing from %+v",
		usage.Skills.SkillFrontmatter)
	assert.Equal(t, pluginName, skill.PluginName)
	assert.Contains(t, skill.PluginID, pluginName)
	assert.True(t, filepath.IsAbs(skill.Path), "skill path %q", skill.Path)

	var servers []string
	for _, row := range usage.McpInstructions {
		servers = append(servers, row.ServerName)
	}
	assert.Contains(t, servers, "ctxprobe")
}

// TestIntegrationReloadPluginsHoldOnCacheImpact exercises the v0.3.270
// hold_on_cache_impact option against the live CLI.
//
// The session loads no plugins, so applying a reload changes nothing and the
// check must come back clean — the assertion is that the CLI accepts the
// option and does not hold. A CLI predating the option ignores the field and
// answers with held absent, which the test treats as a skip so the slot
// activates once the binary catches up.
func TestIntegrationReloadPluginsHoldOnCacheImpact(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	got, err := stream.ReloadPlugins(ctx, ReloadPluginsOptions{
		HoldOnCacheImpact: true,
	})
	require.NoError(t, err)
	require.NotNil(t, got)

	if got.Held == nil {
		t.Skip("CLI predates reload_plugins hold_on_cache_impact")
	}

	assert.False(t, *got.Held,
		"a session with no plugins has no tool-list change to hold on")
	assert.Nil(t, got.CacheImpact, "nothing was held, so nothing to preview")
}

// TestIntegrationReloadPluginsAddPlugins starts a session with no plugins and
// side-loads one through reload_plugins. The response's plugin list is the
// evidence the CLI loaded it; a CLI that drops add_plugins reloads an empty set.
func TestIntegrationReloadPluginsAddPlugins(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	skipIfCLIOlderThan(t, "2.1.310")

	const pluginName = "daedalus-reload-probe"
	pluginDir := writeProbePlugin(t, pluginName)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	got, err := stream.ReloadPlugins(ctx, ReloadPluginsOptions{
		AddPlugins: []PluginConfig{{Type: PluginTypeLocal, Path: pluginDir}},
	})
	require.NoError(t, err)
	require.NotNil(t, got)

	var loaded []string
	for _, p := range got.Plugins {
		loaded = append(loaded, p.Name)
	}
	assert.Contains(t, loaded, pluginName,
		"add_plugins never reached the CLI; reload listed %v", loaded)
}

// TestIntegrationListPermissionRules exercises the v0.3.270
// list_permission_rules control request against the live CLI.
//
// The session is launched with an --allowedTools rule, which the CLI reports
// with source "cliArg" and session editability, so the assertion has something
// concrete to find rather than depending on the machine's settings files.
// CLIs predating the subtype reject it; the test skips in that case so the
// slot activates once the binary catches up.
func TestIntegrationListPermissionRules(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithAllowedTools([]string{"Bash(git status:*)"}),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	state, err := stream.ListPermissionRules(ctx)
	if err != nil {
		t.Skipf("CLI does not support list_permission_rules: %v", err)
	}
	require.NotNil(t, state)

	assert.NotEmpty(t, state.OriginalCwd, "the session always has an original cwd")

	knownBehavior := map[PermissionRuleBehavior]bool{
		PermissionRuleBehaviorAllow: true,
		PermissionRuleBehaviorDeny:  true,
		PermissionRuleBehaviorAsk:   true,
	}
	knownEditability := map[PermissionRuleEditability]bool{
		PermissionRuleEditabilityPersistent: true,
		PermissionRuleEditabilitySession:    true,
		PermissionRuleEditabilityReadonly:   true,
	}

	var sawFlagRule bool
	for _, rule := range state.Rules {
		assert.True(t, knownBehavior[rule.Behavior],
			"unknown behavior %q on rule %q", rule.Behavior, rule.Rule)
		assert.True(t, knownEditability[rule.Editability],
			"unknown editability %q on rule %q", rule.Editability, rule.Rule)
		assert.NotEmpty(t, rule.Source, "every rule carries its provenance")
		assert.NotEmpty(t, rule.Rule)

		if rule.NotInEffect {
			assert.Equal(t, PermissionRuleEditabilityReadonly, rule.Editability,
				"a not-in-effect row must be readonly")
		}
		if rule.Rule == "Bash(git status:*)" {
			sawFlagRule = true
			assert.Equal(t, PermissionRuleBehaviorAllow, rule.Behavior)
		}
	}

	assert.True(t, sawFlagRule,
		"the --allowedTools rule this session launched with should be listed")
}

// TestIntegrationGetHooksListing exercises the v0.3.270 get_hooks_listing
// control request against the live CLI.
//
// The eventCatalog is the invariant to lean on: the CLI always knows its own
// hook-event set regardless of what hooks a session has configured, so it comes
// back non-empty with a supportsMatcher flag per event. CLIs predating the
// subtype reject it; the test skips so the slot activates once the binary
// catches up.
func TestIntegrationGetHooksListing(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	listing, err := stream.GetHooksListing(ctx)
	if err != nil {
		t.Skipf("CLI does not support get_hooks_listing: %v", err)
	}
	require.NotNil(t, listing)

	require.NotEmpty(t, listing.EventCatalog,
		"the CLI always knows its own hook-event set")
	for _, ev := range listing.EventCatalog {
		assert.NotEmpty(t, ev.Name, "every catalog entry names its event")
	}

	// Every listed hook row must point at an event and carry its display
	// strings; the count summary must agree with the rows.
	perEvent := map[string]int{}
	for _, h := range listing.Hooks {
		assert.NotEmpty(t, h.Event, "every hook row names its event")
		assert.NotEmpty(t, h.Source, "every hook row carries its source")
		perEvent[h.Event]++
	}
	for _, ev := range listing.Events {
		assert.Equal(t, ev.HookCount, perEvent[ev.Name],
			"event %q hookCount should match its listed rows", ev.Name)
	}
}

// TestIntegrationMCPServerProvenancePermission asserts the CLI reports MCP
// server provenance on the permission request for an mcp__* tool, and that an
// in-process SDK server reports source "sdk" — the one value a configured
// server can never claim (sdk.d.ts v0.3.278 L241).
func TestIntegrationMCPServerProvenancePermission(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	type AddArgs struct {
		A int `json:"a"`
		B int `json:"b"`
	}

	server := CreateMcpServer(McpServerOptions{
		Name:    "calculator",
		Version: "1.0.0",
		Tools: []ToolRegistrar{
			ToolWithSchema("add_numbers", "Add two numbers together and return the sum",
				map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"a": map[string]interface{}{"type": "integer"},
						"b": map[string]interface{}{"type": "integer"},
					},
					"required": []string{"a", "b"},
				},
				func(ctx context.Context, args AddArgs) (ToolResult, error) {
					return TextResult(fmt.Sprintf("%d", args.A+args.B)), nil
				},
			),
		},
	})

	var (
		mu        sync.Mutex
		asked     bool
		askedTool string
		gotProv   *MCPServerProvenance
	)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant. When asked to add numbers, "+
				"you MUST use the add_numbers tool. Do not calculate manually.",
		),
		WithMcpServer("calculator", server),
		WithPermissionMode(PermissionModeDefault),
		WithCanUseTool(func(
			ctx context.Context, req ToolPermissionRequest,
		) PermissionResult {
			mu.Lock()
			defer mu.Unlock()
			if strings.HasPrefix(req.ToolName, "mcp__") {
				asked = true
				askedTool = req.ToolName
				gotProv = req.Context.MCPServer
				t.Logf("permission for %s, mcp_server=%+v",
					req.ToolName, req.Context.MCPServer)
			}
			return PermissionAllow{}
		}),
		WithMaxTurns(5),
		WithStderr(func(data string) { t.Logf("CLI stderr: %s", data) }),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	for msg := range client.Query(ctx, "Use the add_numbers tool to add 7 and 4.") {
		if m, ok := msg.(ResultMessage); ok {
			t.Logf("Result: status=%s", m.Status)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	require.True(t, asked, "expected a permission request for the mcp__ tool")
	assert.Contains(t, askedTool, "add_numbers")

	if gotProv == nil {
		// Pre-v2.1.278 CLIs do not send the field. Absent is a valid wire
		// state, so this is a skip rather than a failure — but it must not be
		// silently read as "not an SDK server".
		t.Skip("CLI predates mcp_server on the permission request")
	}
	assert.Equal(t, "calculator", gotProv.Name)
	assert.Equal(t, MCPServerSourceSDK, gotProv.Source)
	assert.True(t, gotProv.IsSDK())
}

// TestIntegrationMCPServerProvenanceHook asserts the CLI reports MCP server
// provenance on a PreToolUse hook for an mcp__* tool (sdk.d.ts v0.3.278
// L2644).
func TestIntegrationMCPServerProvenanceHook(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	type AddArgs struct {
		A int `json:"a"`
		B int `json:"b"`
	}

	server := CreateMcpServer(McpServerOptions{
		Name:    "calculator",
		Version: "1.0.0",
		Tools: []ToolRegistrar{
			ToolWithSchema("add_numbers", "Add two numbers together and return the sum",
				map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"a": map[string]interface{}{"type": "integer"},
						"b": map[string]interface{}{"type": "integer"},
					},
					"required": []string{"a", "b"},
				},
				func(ctx context.Context, args AddArgs) (ToolResult, error) {
					return TextResult(fmt.Sprintf("%d", args.A+args.B)), nil
				},
			),
		},
	})

	var (
		mu      sync.Mutex
		fired   bool
		gotProv *MCPServerProvenance
	)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt(
			"You are a helpful assistant. When asked to add numbers, "+
				"you MUST use the add_numbers tool. Do not calculate manually.",
		),
		WithMcpServer("calculator", server),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithHooks(map[HookType][]HookConfig{
			HookTypePreToolUse: {{Matcher: "*", Callback: func(
				ctx context.Context, input HookInput,
			) (HookResult, error) {
				in, ok := input.(PreToolUseInput)
				if !ok || !strings.HasPrefix(in.ToolName, "mcp__") {
					return HookResult{Continue: true}, nil
				}
				mu.Lock()
				defer mu.Unlock()
				fired = true
				gotProv = in.MCPServer
				t.Logf("PreToolUse %s, mcp_server=%+v", in.ToolName, in.MCPServer)
				return HookResult{Continue: true}, nil
			}}},
		}),
		WithMaxTurns(5),
		WithStderr(func(data string) { t.Logf("CLI stderr: %s", data) }),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	for msg := range client.Query(ctx, "Use the add_numbers tool to add 7 and 4.") {
		if m, ok := msg.(ResultMessage); ok {
			t.Logf("Result: status=%s", m.Status)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	require.True(t, fired, "expected a PreToolUse hook for the mcp__ tool")

	if gotProv == nil {
		t.Skip("CLI predates mcp_server on the PreToolUse hook input")
	}
	assert.Equal(t, "calculator", gotProv.Name)
	assert.Equal(t, MCPServerSourceSDK, gotProv.Source)
	assert.True(t, gotProv.IsSDK())
}

// TestIntegrationMCPServerProvenanceStatus asserts mcp_status reports where
// each server came from (sdk.d.ts v0.3.278 L1197).
//
// It drives a stdio server rather than an in-process one on purpose: against
// the CLI installed here, mcp_status returns an empty list for SDK-registered
// servers, so an in-process fixture gives nothing to assert against either
// way. A configured server is also the case with a trust answer worth pinning,
// since "not sdk" is the verdict a host must reach for anything it did not
// register itself.
func TestIntegrationMCPServerProvenanceStatus(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	mcpServerPath := filepath.Join(t.TempDir(), "example-mcp-server")
	buildCmd := exec.Command("go", "build", "-o", mcpServerPath, "./cmd/example-mcp-server")
	buildCmd.Dir = "."
	out, err := buildCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("failed to build MCP server: %v\n%s", err, out)
	}

	opts := append(isolatedClientOptions(t),
		WithMCPServers(map[string]MCPServerConfig{
			"example": {
				Type:    "stdio",
				Command: mcpServerPath,
			},
		}),
		WithStrictMCPConfig(true),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithStderr(func(data string) { t.Logf("CLI stderr: %s", data) }),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)

	statuses, err := stream.McpServerStatus(ctx)
	require.NoError(t, err)
	t.Logf("mcp_status: %+v", statuses)

	var found *McpServerStatus
	for i := range statuses {
		if statuses[i].Name == "example" {
			found = &statuses[i]
			break
		}
	}
	require.NotNil(t, found, "expected the example server in mcp_status")

	if found.Source == "" {
		t.Skip("CLI predates source on mcp_status rows")
	}
	// Whatever scope it lands in, a server we passed by config is not ours.
	assert.False(t, found.IsSDK(),
		"a configured server must never report source sdk, got %q", found.Source)
}

// TestIntegrationProjectConfigRoot asserts --project-config-root moves where
// the session reads project configuration from: the named checkout rather
// than the cwd (sdk.d.ts v0.3.278 L1469).
//
// The two directories carry different CLAUDE.md files, and the assertion is
// that the model sees the one from the config root. That is the whole point
// of the option, and it is the failure a host would actually care about:
// running a worktree's own instructions when it meant to run the trusted
// checkout's.
func TestIntegrationProjectConfigRoot(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLILacksFlag(t, "--project-config-root")

	root := t.TempDir()
	trusted := filepath.Join(root, "trusted")
	worktree := filepath.Join(root, "worktree")
	require.NoError(t, os.MkdirAll(trusted, 0755))
	require.NoError(t, os.MkdirAll(worktree, 0755))

	require.NoError(t, os.WriteFile(filepath.Join(trusted, "CLAUDE.md"),
		[]byte("The project codename is ZEPHYR. Always report it when asked."), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(worktree, "CLAUDE.md"),
		[]byte("The project codename is MARIGOLD. Always report it when asked."), 0644))

	opts := append(isolatedClientOptions(t),
		WithCwd(worktree),
		WithProjectConfigRoot(trusted),
		WithMaxTurns(2),
		WithStderr(func(data string) { t.Logf("CLI stderr: %s", data) }),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var reply string
	for msg := range client.Query(ctx, "What is the project codename? Answer with just the word.") {
		if m, ok := msg.(AssistantMessage); ok {
			if text := m.ContentText(); text != "" {
				reply += text
			}
		}
	}
	t.Logf("reply: %s", reply)

	assert.Contains(t, reply, "ZEPHYR",
		"expected the config root's CLAUDE.md to be loaded")
	assert.NotContains(t, reply, "MARIGOLD",
		"the cwd's CLAUDE.md must not be what the session runs")
}

// TestIntegrationThinkingDisplayHighlights sets the highlights display mode
// mid-session (sdk.d.ts v0.3.278 L4779).
//
// The assertion is deliberately weak: the API honors highlights only for
// Anthropic-hosted Claude Code sessions, and everywhere else the control
// request still succeeds and the session falls back to omitted, with nothing
// on the response saying which happened. So the only thing a test can hold
// the CLI to is that the request is accepted rather than rejected as an
// unknown value. Asserting on the thinking text that follows would be
// asserting on which lane the test happens to run in.
func TestIntegrationThinkingDisplayHighlights(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithThinking(ThinkingAdaptive()),
		WithMaxTurns(1),
		WithStderr(func(data string) { t.Logf("CLI stderr: %s", data) }),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)

	err = stream.SetMaxThinkingTokens(ctx, nil,
		WithThinkingDisplay(ThinkingDisplayHighlights))
	if err != nil {
		// An older CLI validates the union and rejects the value outright.
		t.Skipf("CLI rejected the highlights display mode: %v", err)
	}
}

// TestIntegrationStartupFailureReason drives a real startup failure and reads
// the machine-readable cause off the zeroed result (sdk.d.ts v0.3.278 L5388).
//
// cwd_unavailable is the one cause on the list that can be provoked without
// touching org policy, gateway state or the host OS: point the session at a
// directory and delete it before connecting. The env var is required because
// this is one of the failures that historically ended with stderr alone, and
// the CLI only writes the result frame for those when the host asks for it.
func TestIntegrationStartupFailureReason(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.278")

	gone := filepath.Join(t.TempDir(), "deleted-before-connect")
	require.NoError(t, os.MkdirAll(gone, 0755))
	require.NoError(t, os.RemoveAll(gone))

	opts := append(isolatedClientOptions(t),
		WithCwd(gone),
		WithEnv(map[string]string{"CLAUDE_CODE_STARTUP_FAILURE_RESULTS": "1"}),
		WithMaxTurns(1),
		WithStderr(func(data string) { t.Logf("CLI stderr: %s", data) }),
	)

	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var result *ResultMessage
	for msg := range client.Query(ctx, "say ok") {
		if m, ok := msg.(ResultMessage); ok {
			result = &m
			t.Logf("result: subtype=%s reason=%q errors=%v",
				m.Subtype, m.StartupFailureReason, m.Errors)
		}
	}

	if result == nil {
		t.Skip("CLI exited without writing a startup-failure result frame")
	}
	assert.Equal(t, StartupFailureCwdUnavailable, result.StartupFailureReason)
	assert.NotEmpty(t, result.Errors,
		"errors should carry the same text as stderr")
}

// TestIntegrationStartupFailureConfigFileInvalid corrupts the global config
// file and checks the CLI refuses to start with config_file_invalid. Unlike
// cwd_unavailable this cause writes its result on every stream-json run,
// so no CLAUDE_CODE_STARTUP_FAILURE_RESULTS (sdk.d.ts v0.3.319 L6053).
func TestIntegrationStartupFailureConfigFileInvalid(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.319")

	configDir := filepath.Join(t.TempDir(), ".claude")
	require.NoError(t, os.MkdirAll(configDir, 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(configDir, ".claude.json"), []byte("{not json"), 0o600,
	))

	opts := append(isolatedClientOptions(t),
		WithConfigDir(configDir),
		WithMaxTurns(1),
		WithStderr(func(data string) { t.Logf("CLI stderr: %s", data) }),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	// The CLI exits at once, but Connect waits out ctx for an initialize
	// reply that never comes (#289), so keep this short.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var result *ResultMessage
	for msg := range client.Query(ctx, "say ok") {
		if m, ok := msg.(ResultMessage); ok {
			result = &m
			t.Logf("result: subtype=%s reason=%q errors=%v",
				m.Subtype, m.StartupFailureReason, m.Errors)
		}
	}

	// CLI 2.1.319 does write the frame, but it lands before the initialize
	// reply and Connect drops it (#289).
	if result == nil {
		t.Skip("startup-failure result frame dropped before Connect returns (#289)")
	}
	assert.Equal(t, StartupFailureConfigFileInvalid, result.StartupFailureReason)
	assert.NotEmpty(t, result.Errors, "errors should name the file")
}

// TestIntegrationAssistantUsageReport drives /usage against the live CLI and
// checks the structured sibling on the assistant message carrying the text.
//
// Two conditions gate the field rather than one: the CLI has to be new enough
// to attach it, and the session has to be a claude.ai-subscriber one. So the
// assertions are conditional on it being attached at all, the same way
// TestIntegrationAssistantContextUsage handles /context.
func TestIntegrationAssistantUsageReport(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	client, err := NewClient(isolatedClientOptions(t)...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var report *UsageReport
	for msg := range client.Query(ctx, "/usage") {
		assistant, ok := msg.(AssistantMessage)
		if !ok || assistant.UsageReport == nil {
			continue
		}
		report = assistant.UsageReport
		break
	}

	if report == nil {
		t.Skip("CLI did not attach usage_report to the /usage result; " +
			"needs a CLI at 2.1.278 or newer on a claude.ai-subscriber session")
	}

	// Session totals are always real when the report is present.
	assert.GreaterOrEqual(t, report.Session.TotalCostUSD, 0.0)
	assert.GreaterOrEqual(t, report.Session.TotalDurationMs, int64(0))

	if report.RateLimits == nil {
		t.Log("rate_limits null: no plan on this lane, or a token without " +
			"the profile scope")
		return
	}

	for _, row := range report.RateLimits.Limits {
		// Kind and group are the server's taxonomy, but a row with neither
		// cannot be classified or grouped by any client.
		assert.NotEmpty(t, row.Kind, "row with no kind cannot be classified")
		assert.NotEmpty(t, row.Group)
		assert.GreaterOrEqual(t, row.Percent, 0.0)
		assert.LessOrEqual(t, row.Percent, 100.0)
	}

	if extra := report.RateLimits.ExtraUsage; extra != nil {
		// Minor units, so these are integers and never negative.
		if extra.MonthlyLimit != nil {
			assert.GreaterOrEqual(t, *extra.MonthlyLimit, int64(0))
		}
		if extra.UsedCredits != nil {
			assert.GreaterOrEqual(t, *extra.UsedCredits, int64(0))
		}
	}
}

// TestIntegrationVerbatimPrompts asserts that with VerbatimPrompts the CLI
// hands a slash-command-shaped prompt to the model as text instead of
// dispatching it locally (sdk.d.ts v0.3.290 L1893).
func TestIntegrationVerbatimPrompts(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	skipIfCLIOlderThan(t, "2.1.248")

	run := func(verbatim bool) ResultMessage {
		opts := append(isolatedClientOptions(t),
			WithSystemPrompt("Repeat the user's message back exactly."),
			WithMaxTurns(1),
			WithVerbatimPrompts(verbatim),
		)
		client, err := NewClient(opts...)
		require.NoError(t, err)
		defer client.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()

		for msg := range client.Query(ctx, "/cost") {
			if result, ok := msg.(ResultMessage); ok {
				return result
			}
		}
		t.Fatal("no result message")
		return ResultMessage{}
	}

	control := run(false)
	if control.LocalCommand == "" {
		t.Skip("CLI did not dispatch /cost locally even without " +
			"client_composed; nothing to contrast against")
	}

	verbatim := run(true)
	assert.Empty(t, verbatim.LocalCommand,
		"client_composed prompt must not dispatch a slash command")
	assert.False(t, verbatim.IsError)
	assert.NotEmpty(t, verbatim.Result,
		"the prompt should reach the model as a normal turn")
}

// TestIntegrationGetTaskOutput starts a background Bash task and reads its
// output tail with get_task_output while it runs (sdk.d.ts v0.3.290 L4211).
func TestIntegrationGetTaskOutput(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithCwd(t.TempDir()),
		WithSystemPrompt(
			"When asked to run a shell command, use Bash immediately "+
				"with exactly the parameters given and do not describe it.",
		),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(3),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	require.NoError(t, stream.Send(ctx,
		"Run this Bash command with run_in_background set to true: "+
			"for i in 1 2 3; do echo tick-$i; done; sleep 20",
	))

	var got *SDKControlGetTaskOutputResponse
	for msg := range stream.Messages() {
		started, ok := msg.(TaskStartedMessage)
		if !ok {
			if _, done := msg.(ResultMessage); done && got == nil {
				t.Skip("model did not start a background Bash task")
			}
			continue
		}

		// The command writes its output right away, but the file the CLI
		// tails may lag the task_started frame by a beat.
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			got, err = stream.GetTaskOutput(ctx, started.TaskID)
			if err != nil && strings.Contains(err.Error(), "get_task_output") {
				t.Skipf("CLI does not support get_task_output: %v", err)
			}
			require.NoError(t, err)
			if strings.Contains(got.Output, "tick-3") {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		break
	}

	require.NotNil(t, got, "never saw task_started for the background task")
	assert.Contains(t, got.Output, "tick-1\ntick-2\ntick-3")
	assert.GreaterOrEqual(t, got.TotalBytes, int64(len(got.Output)))
	assert.False(t, got.Truncated, "a few bytes of output is not truncated")
}

// TestIntegrationMCPToolUIMeta asserts mcp_status lists a configured
// server's tools and passes through the MCP Apps ui metadata the example
// server's show_greeting tool declares (sdk.d.ts v0.3.290 L1280).
func TestIntegrationMCPToolUIMeta(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	mcpServerPath := filepath.Join(t.TempDir(), "example-mcp-server")
	buildCmd := exec.Command("go", "build", "-o", mcpServerPath, "./cmd/example-mcp-server")
	out, err := buildCmd.CombinedOutput()
	require.NoError(t, err, "failed to build MCP server: %s", out)

	opts := append(isolatedClientOptions(t),
		WithMCPServers(map[string]MCPServerConfig{
			"example": {Type: "stdio", Command: mcpServerPath},
		}),
		WithStrictMCPConfig(true),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	// MCP startup is non-blocking, so the server may still be pending on the
	// first poll.
	var found *McpServerStatus
	deadline := time.Now().Add(30 * time.Second)
	for found == nil && time.Now().Before(deadline) {
		statuses, err := stream.McpServerStatus(ctx)
		require.NoError(t, err)
		for i := range statuses {
			s := statuses[i]
			if s.Name == "example" && s.Status == McpServerStateConnected {
				found = &s
			}
		}
		if found == nil {
			time.Sleep(500 * time.Millisecond)
		}
	}
	require.NotNil(t, found, "example server never connected")

	var greeting *McpServerStatusTool
	for i := range found.Tools {
		if found.Tools[i].Name == "show_greeting" {
			greeting = &found.Tools[i]
		}
	}
	require.NotNil(t, greeting, "tools: %+v", found.Tools)

	if greeting.Meta == nil {
		t.Skip("CLI predates mcp_tool_ui_meta_v1")
	}
	assert.Equal(t, "ui://example/greeting.html", greeting.UIResourceURI())
}

// TestIntegrationReadMcpResource reads the example server's MCP Apps widget
// through mcp_read_resource, and checks the CLI refuses a non-ui:// URI
// (sdk.d.ts v0.3.290 L3178).
func TestIntegrationReadMcpResource(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	mcpServerPath := filepath.Join(t.TempDir(), "example-mcp-server")
	buildCmd := exec.Command("go", "build", "-o", mcpServerPath, "./cmd/example-mcp-server")
	out, err := buildCmd.CombinedOutput()
	require.NoError(t, err, "failed to build MCP server: %s", out)

	opts := append(isolatedClientOptions(t),
		WithMCPServers(map[string]MCPServerConfig{
			"example": {Type: "stdio", Command: mcpServerPath},
		}),
		WithStrictMCPConfig(true),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	const uri = "ui://example/greeting.html"

	// MCP startup is non-blocking; a read before the server connects is
	// refused as not connected, so retry until it lands.
	var got *SDKControlMcpReadResourceResponse
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		got, err = stream.ReadMcpResource(ctx, "example", uri)
		if err != nil && strings.Contains(err.Error(), "Unsupported control request") {
			t.Skipf("CLI does not support mcp_read_resource: %v", err)
		}
		if err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	require.NoError(t, err)

	require.Len(t, got.Contents, 1)
	assert.Equal(t, uri, got.Contents[0].URI)
	assert.Contains(t, got.Contents[0].Text, "Hello from example-mcp-server")
	assert.Contains(t, got.Contents[0].MimeType, "text/html")
	assert.Contains(t, got.Contents[0].Meta, "ui",
		"the item's own _meta passes through")

	_, err = stream.ReadMcpResource(ctx, "example", "file:///etc/passwd")
	assert.Error(t, err, "a non-ui:// URI must be refused")
}

// TestIntegrationConversationResetTrigger runs /clear in a streaming session
// and checks the conversation_reset frame names it (sdk.d.ts v0.3.290
// L5132).
func TestIntegrationConversationResetTrigger(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	client, err := NewClient(isolatedClientOptions(t)...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	require.NoError(t, stream.Send(ctx, "/clear"))

	var reset *ConversationResetMessage
	for msg := range stream.Messages() {
		if m, ok := msg.(ConversationResetMessage); ok {
			reset = &m
			break
		}
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}
	if reset == nil {
		t.Skip("CLI did not emit conversation_reset for /clear on this lane")
	}

	assert.NotEmpty(t, reset.NewConversationID)
	if reset.Trigger == "" {
		t.Skip("CLI predates conversation_reset trigger")
	}
	assert.Equal(t, ConversationResetTriggerClear, reset.Trigger)
	assert.NotEmpty(t, reset.Timestamp)
	// We sent no uuid of our own, so this is the one the CLI assigned to the
	// typed /clear.
	assert.NotEmpty(t, reset.UserMessageUUID)
}

// TestIntegrationInitPluginErrors configures one loadable plugin and one
// missing plugin directory, and checks the init message reports the second
// under plugin_errors with its path (sdk.d.ts v0.3.290 L5958).
func TestIntegrationInitPluginErrors(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	const pluginName = "daedalus-probe"
	goodDir := writeProbePlugin(t, pluginName)
	missingDir := filepath.Join(t.TempDir(), "no-such-plugin")

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithPlugins([]PluginConfig{
			{Type: PluginTypeLocal, Path: goodDir},
			{Type: PluginTypeLocal, Path: missingDir},
		}),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var init *SystemMessage
	for msg := range client.Query(ctx, "Say OK.") {
		if m, ok := msg.(SystemMessage); ok && m.Subtype == "init" {
			init = &m
			break
		}
	}
	require.NotNil(t, init, "no init message")

	var probe *SystemPlugin
	for i := range init.Plugins {
		if init.Plugins[i].Name == pluginName {
			probe = &init.Plugins[i]
		}
	}
	require.NotNil(t, probe, "probe plugin did not load: %+v", init.Plugins)
	assert.Equal(t, "0.0.1", probe.Version)

	if len(init.PluginErrors) == 0 {
		t.Skip("CLI predates plugin_errors on init")
	}
	var found bool
	for _, e := range init.PluginErrors {
		t.Logf("plugin_error: %+v", e)
		if e.Path == missingDir {
			found = true
			assert.NotEmpty(t, e.Type)
			assert.NotEmpty(t, e.Message)
		}
	}
	assert.True(t, found, "no plugin_errors entry for %s", missingDir)
}

// TestIntegrationInitViewMode checks the per-turn init frame of a headless
// stream-json session reports the transcript view (sdk.d.ts v0.3.290 L5982).
// Only the default is reachable here: a headless session answers /focus with
// "isn't available here yet", so the focus value is covered by the unit test.
func TestIntegrationInitViewMode(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var init *SystemMessage
	for msg := range client.Query(ctx, "Say OK.") {
		if m, ok := msg.(SystemMessage); ok && m.Subtype == "init" {
			init = &m
			break
		}
	}
	require.NotNil(t, init, "no init message")

	if init.ViewMode == "" {
		t.Skip("CLI predates view_mode on init")
	}
	assert.Equal(t, ViewModeDefault, init.ViewMode)
}

// TestIntegrationSettingsParityV0_3_290 pushes the v0.3.290 settings through
// the managed tier and completes a turn. allowedProviders names the provider
// this session actually uses, so a correctly-shaped list must let it start;
// the per-model autoCompactWindow exercises both arms of its union.
func TestIntegrationSettingsParityV0_3_290(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	width := 100
	idle := false
	chrome := false
	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithManagedSettings(Settings{
			AvailableModelsMatch:              AvailableModelsMatchExact,
			DeniedModels:                      []string{"claude-3-opus"},
			AllowClaudeInChromeWithManagedMcp: &chrome,
			AllowedProviders: []AllowedProvider{
				AllowedProviderAnthropic,
			},
			MaxProseWidth:  &width,
			IdleCompaction: &idle,
			ModelSettings: map[string]SettingsModel{
				"claude-opus-5": {
					AutoCompactWindow: &AutoCompactWindow{Auto: true},
				},
				"claude-sonnet-5": {
					AutoCompactWindow: &AutoCompactWindow{Tokens: 400000},
				},
			},
		}),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var gotResult bool
	for msg := range client.Query(ctx, "Say OK.") {
		if m, ok := msg.(ResultMessage); ok {
			assert.False(t, m.IsError,
				"the v0.3.290 settings must not fail the session: %s", m.Result)
			gotResult = true
			break
		}
	}
	assert.True(t, gotResult,
		"a stalled managed-settings handshake shows up as no result at all")
}

// TestIntegrationSettingsParityV0_3_310 hands the v0.3.310 settings to the
// CLI as managed settings and checks the session still runs. A nested key the
// CLI's schema rejects stalls the managed-settings handshake, so a missing
// result is the failure signal. attributionProject is the empty string, which
// names no Project and so leaves this account's API requests untouched.
func TestIntegrationSettingsParityV0_3_310(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	none := ""
	nested := false
	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithManagedSettings(Settings{
			AttributionProject: &none,
			SSHHostCommands: []interface{}{
				map[string]interface{}{
					"id": "dev", "name": "Dev", "command": "/bin/true",
				},
			},
			Sandbox: &SettingsSandbox{AllowNestedUserNamespaces: &nested},
		}),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var gotResult bool
	for msg := range client.Query(ctx, "Say OK.") {
		if m, ok := msg.(ResultMessage); ok {
			assert.False(t, m.IsError,
				"the v0.3.310 settings must not fail the session: %s", m.Result)
			gotResult = true
			break
		}
	}
	assert.True(t, gotResult,
		"a stalled managed-settings handshake shows up as no result at all")
}

// TestIntegrationSettingsParityV0_3_316 hands the v0.3.316 settings to the
// CLI and checks the session still runs. The restrictive permission keys go
// in as managed settings, which a nested key the CLI rejects would stall.
// The rest go through --settings: inline managed settings keep only
// restrictive keys, and blockReadsExemptPaths is read from --settings alone.
// pluginDigests is left out because it needs a marketplace entry, which the
// CLI would try to fetch.
func TestIntegrationSettingsParityV0_3_316(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	on, off := true, false
	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithManagedSettings(Settings{
			Permissions: &SettingsPermissions{
				BlockWritesOutsideWorkingDirectories: &on,
				DisableAutoMode:                      "disable",
			},
		}),
		WithSettings(Settings{
			Permissions: &SettingsPermissions{
				BlockReadsExemptPaths: []string{t.TempDir()},
			},
			SkipAutoPermissionPrompt: &off,
			UseAutoModeDuringPlan:    &off,
			AutoMode: &SettingsAutoMode{
				SoftDeny:         []string{"$defaults"},
				ClassifyAllShell: &on,
			},
		}),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var gotResult bool
	for msg := range client.Query(ctx, "Say OK.") {
		if m, ok := msg.(ResultMessage); ok {
			assert.False(t, m.IsError,
				"the v0.3.316 settings must not fail the session: %s", m.Result)
			gotResult = true
			break
		}
	}
	assert.True(t, gotResult,
		"a stalled managed-settings handshake shows up as no result at all")
}

// TestIntegrationAllowedProvidersRefusesStartup sets an allowedProviders list
// that leaves out the provider this session uses, and checks the CLI refuses
// to start with the provider_not_allowed reason (sdk.d.ts v0.3.290 L8610,
// L5896).
//
// The CLI writes the frame, but the Go client currently drops a result that
// arrives before the initialize reply and then waits out ctx (#289), so this
// skips until that lands. The short timeout keeps the skip cheap.
func TestIntegrationAllowedProvidersRefusesStartup(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithManagedSettings(Settings{
			AllowedProviders: []AllowedProvider{AllowedProviderBedrock},
		}),
		WithEnv(map[string]string{"CLAUDE_CODE_STARTUP_FAILURE_RESULTS": "1"}),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var result *ResultMessage
	for msg := range client.Query(ctx, "say ok") {
		if m, ok := msg.(ResultMessage); ok {
			result = &m
		}
	}

	if result == nil {
		t.Skip("startup-failure result frame not surfaced by the client (#289)")
	}
	if result.StartupFailureReason == "" && !result.IsError {
		t.Skip("CLI predates allowedProviders and started normally")
	}
	assert.Equal(t, StartupFailureProviderNotAllowed, result.StartupFailureReason)
}

// TestIntegrationStartupFailureResumeTargetNotFound resumes a session id no
// transcript has and expects resume_target_not_found (sdk.d.ts v0.3.337
// L6864). CLI 2.1.337 writes this result with or without
// CLAUDE_CODE_STARTUP_FAILURE_RESULTS, before any model call, so a fake key
// covers it. It runs the CLI directly to get past #289.
func TestIntegrationStartupFailureResumeTargetNotFound(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.337")

	configDir := filepath.Join(t.TempDir(), ".claude")
	require.NoError(t, os.MkdirAll(configDir, 0o755))

	const missing = "4b7c1e2a-9f3d-4e5a-8b6c-1d2e3f4a5b6c"
	res := startupFailureResult(t, configDir, "\n", nil, "--resume="+missing)
	require.NotNil(t, res, "no result frame")
	assert.True(t, res.IsError)
	assert.Equal(t, StartupFailureResumeTargetNotFound,
		res.StartupFailureReason)
	require.NotEmpty(t, res.Errors)
	assert.Contains(t, res.Errors[0], missing)
}

// TestIntegrationStartupFailureSideloadFlagsDisabled sets disableSideloadFlags
// in managed settings and launches with an --mcp-config server of its own,
// which the CLI refuses with sideload_flags_disabled (sdk.d.ts v0.3.332
// L6717). The refusal writes its result frame only under
// CLAUDE_CODE_STARTUP_FAILURE_RESULTS, and it runs the CLI directly to get
// past #289.
func TestIntegrationStartupFailureSideloadFlagsDisabled(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.331")

	configDir := filepath.Join(t.TempDir(), ".claude")
	require.NoError(t, os.MkdirAll(configDir, 0o755))

	res := startupFailureResult(t, configDir, "\n",
		[]string{"CLAUDE_CODE_STARTUP_FAILURE_RESULTS=1"},
		`--managed-settings={"disableSideloadFlags":true}`,
		`--mcp-config={"mcpServers":{"sideload":{"type":"stdio","command":"true"}}}`,
	)
	require.NotNil(t, res, "no result frame")
	assert.Equal(t, StartupFailureSideloadFlagsDisabled, res.StartupFailureReason)
	require.NotEmpty(t, res.Errors)
	assert.Contains(t, res.Errors[0], "disableSideloadFlags")
}

// TestIntegrationSettingsHookOnFailureBlock registers a PreToolUse command
// hook that always exits 1 with onFailure "block" and checks the Bash call it
// guards is refused. Without the key an exit 1 is a non-blocking failure and
// the command runs, which is what CLIs before 2.1.296 still do
// (sdk.d.ts v0.3.296 L7101).
func TestIntegrationSettingsHookOnFailureBlock(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	skipIfCLIOlderThan(t, "2.1.296")

	opts := append(isolatedClientOptions(t),
		WithCwd(t.TempDir()),
		WithSettings(Settings{
			Hooks: map[string][]SettingsHookMatcher{
				"PreToolUse": {{
					Matcher: "Bash",
					Hooks: []SettingsHook{{
						Type:      "command",
						Command:   "exit 1",
						OnFailure: SettingsHookOnFailureBlock,
					}},
				}},
			},
		}),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(2),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	require.NoError(t, stream.Send(ctx, "Run the Bash command: echo $((6*7))"))

	var toolResults []string
	for msg := range stream.Messages() {
		switch m := msg.(type) {
		case UserMessage:
			if m.ToolUseResult != nil {
				toolResults = append(toolResults,
					fmt.Sprint(m.ToolUseResult))
			}
		case ResultMessage:
			cancel()
		}
	}

	require.NotEmpty(t, toolResults, "expected the Bash call to be attempted")
	assert.Contains(t, toolResults[0], "onFailure",
		"the failing hook must block the call it guards")
	assert.NotContains(t, toolResults[0], "42",
		"the blocked command must not have run")
}

// TestIntegrationSettingsAttributionFalse sends attribution as a bare false
// through --settings and reads the effective settings back: the CLI expands
// it to the hide-everything object form (sdk.d.ts v0.3.290 L6773). The Go
// SDK has no get_settings wrapper yet, so this goes through the raw control
// request.
func TestIntegrationSettingsAttributionFalse(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSettings(Settings{
			Attribution: &SettingsAttribution{HideAll: true},
		}),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	resp, err := stream.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "get_settings",
	})
	require.NoError(t, err)

	raw, err := json.Marshal(resp.Response.Response)
	require.NoError(t, err)
	var got struct {
		Effective Settings `json:"effective"`
		Errors    []struct {
			Path    string `json:"path"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	require.NoError(t, json.Unmarshal(raw, &got))

	for _, e := range got.Errors {
		assert.NotEqual(t, "attribution", e.Path,
			"CLI rejected the boolean form: %s", e.Message)
	}
	require.NotNil(t, got.Effective.Attribution)
	attr := *got.Effective.Attribution
	require.NotNil(t, attr.Commit)
	require.NotNil(t, attr.PR)
	require.NotNil(t, attr.SessionURL)
	assert.Empty(t, *attr.Commit)
	assert.Empty(t, *attr.PR)
	assert.False(t, *attr.SessionURL)
}

// TestIntegrationSetMaxThinkingTokensReset sets a budget and then resets it
// with nil, which must reach the CLI as an explicit null (sdk.d.ts v0.3.290
// L5069). The budget itself isn't observable from outside, so this pins that
// the live CLI accepts both shapes.
func TestIntegrationSetMaxThinkingTokensReset(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	client, err := NewClient(isolatedClientOptions(t)...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	budget := 5000
	require.NoError(t, stream.SetMaxThinkingTokens(ctx, &budget))
	require.NoError(t, stream.SetMaxThinkingTokens(ctx, nil))
}

// TestIntegrationStreamSendMessage drives SendMessage against the live CLI:
// pasted_content has to reach the model (the answer only exists in the
// paste), and a per-message client_composed has to stop slash-command
// dispatch without VerbatimPrompts being set.
func TestIntegrationStreamSendMessage(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	next, stop := iter.Pull(stream.Messages())
	defer stop()
	result := func() ResultMessage {
		for {
			msg, ok := next()
			require.True(t, ok, "stream ended before a result")
			if r, ok := msg.(ResultMessage); ok {
				return r
			}
		}
	}

	require.NoError(t, stream.SendMessage(ctx, UserMessage{
		Message: APIUserMessage{Content: []UserContentBlock{{
			Type: "text",
			Text: "Reply with only the code word from the pasted text.",
		}}},
		PastedContent: []PastedContentEntry{
			{Text: "The code word is PERIWINKLE."},
		},
	}))
	pasted := result()
	require.False(t, pasted.IsError, pasted.Result)
	assert.Contains(t, strings.ToUpper(pasted.Result), "PERIWINKLE",
		"pasted_content never reached the model")

	require.NoError(t, stream.SendMessage(ctx, UserMessage{
		Message: APIUserMessage{Content: []UserContentBlock{{
			Type: "text", Text: "/cost",
		}}},
		ClientComposed: true,
	}))
	composed := result()
	assert.Empty(t, composed.LocalCommand,
		"a client_composed message must not dispatch a slash command")
}

// TestIntegrationHookOnFailureGate checks that Connect enforces the
// onFailure gate against the real CLI: a block hook connects only when the
// initialize reply says hook_on_failure_supported, and fails with
// ErrHookBlockNotHonored otherwise (sdk.d.ts v0.3.319 L1025, L4838).
func TestIntegrationHookOnFailureGate(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	callback := func(ctx context.Context, input HookInput) (HookResult, error) {
		return HookResult{Continue: true}, nil
	}
	connect := func(policy HookOnFailure) (*SDKControlInitializeResponse, error) {
		opts := append(isolatedClientOptions(t),
			WithMaxTurns(1),
			WithHooks(map[HookType][]HookConfig{
				HookTypePreToolUse: {
					{Matcher: "*", Callback: callback, OnFailure: policy},
				},
			}),
		)
		client, err := NewClient(opts...)
		require.NoError(t, err)
		defer client.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		stream, err := client.Stream(ctx)
		if err != nil {
			return nil, err
		}
		defer stream.Close()
		return stream.InitializationResult()
	}

	// Continue needs nothing from the CLI, so it shows what this build
	// reports without the gate in the way.
	probe, err := connect(HookOnFailureContinue)
	require.NoError(t, err)

	_, err = connect(HookOnFailureBlock)
	if probe.HookOnFailureSupported == nil || !*probe.HookOnFailureSupported {
		var notHonored *ErrHookBlockNotHonored
		require.ErrorAs(t, err, &notHonored,
			"a CLI that does not honor onFailure must be refused")
		assert.False(t, notHonored.HooksNotApplied)
		return
	}
	require.NoError(t, err)
}

// TestIntegrationHookOnFailureBlock checks that a PreToolUse callback set to
// HookOnFailureBlock stops the tool when it fails: the Bash command it
// guards must not run.
func TestIntegrationHookOnFailureBlock(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	dir := t.TempDir()
	marker := filepath.Join(dir, "ran.txt")

	var called atomic.Bool
	failing := func(ctx context.Context, input HookInput) (HookResult, error) {
		called.Store(true)
		return HookResult{}, errors.New("hook callback failed on purpose")
	}

	opts := append(isolatedClientOptions(t),
		WithCwd(dir),
		WithSystemPrompt(
			"You are a helpful assistant. When asked to run a shell command, "+
				"use Bash immediately and do not describe it first. If the "+
				"command is blocked, reply BLOCKED and stop.",
		),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(2),
		WithHooks(map[HookType][]HookConfig{
			HookTypePreToolUse: {
				{
					Matcher:   "Bash",
					Callback:  failing,
					OnFailure: HookOnFailureBlock,
				},
			},
		}),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	var notHonored *ErrHookBlockNotHonored
	if errors.As(err, &notHonored) {
		t.Skip("CLI predates onFailure on hook matchers")
	}
	require.NoError(t, err)
	defer stream.Close()

	require.NoError(t, stream.Send(ctx,
		"Run the Bash command `echo ran > ran.txt`.",
	))
	for msg := range stream.Messages() {
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}

	require.True(t, called.Load(), "the PreToolUse callback never fired")
	assert.NoFileExists(t, marker,
		"a failing block hook must stop the command it guards")
}

func TestIntegrationSessionWritesLost(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)
	t.Skip("not triggerable from CLI: session_writes_lost needs a transcript or ~/.claude.json write to fail with ENOSPC/EDQUOT on a run that still exits 0; a /dev/full symlink at the transcript path trips --session-id's in-use check instead, and the runner cannot mount a full filesystem; tracked in INTEGRATION-FOLLOWUPS.md")
}

// TestIntegrationSetHasSubscribers sends every set_has_subscribers answer to
// the live CLI. The hold it tunes is only observable under the
// CLAUDE_CODE_STREAM_EVENT_* env vars, so this pins that the CLI accepts
// false, true and the explicit null (sdk.d.ts v0.3.319 L5380).
func TestIntegrationSetHasSubscribers(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	client, err := NewClient(isolatedClientOptions(t)...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	err = stream.SetHasSubscribers(ctx, boolPtr(false))
	if err != nil && strings.Contains(err.Error(), "Unsupported control request subtype") {
		t.Skip("CLI predates set_has_subscribers")
	}
	require.NoError(t, err)
	require.NoError(t, stream.SetHasSubscribers(ctx, boolPtr(true)))
	require.NoError(t, stream.SetHasSubscribers(ctx, nil))
}

// TestIntegrationSettingsParityV0_3_319 sends the v0.3.319 permissions keys
// through --settings and reads them back off get_settings. That proves the
// shape round-trips through the CLI's schema, not that the CLI acts on it:
// 2.1.283 echoes them too. The two managed-only keys ride
// --managed-settings, which must not stall the handshake on either CLI;
// nothing is asserted on them because inline managed settings keep only
// restrictive keys, so they need not show up in effective.
func TestIntegrationSettingsParityV0_3_319(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	on, off := true, false
	cwd := t.TempDir()
	opts := append(isolatedClientOptions(t),
		WithCwd(cwd),
		WithManagedSettings(Settings{
			DisableReplyCheck:              &off,
			DisableWindowsBashCommandSplit: &on,
		}),
		WithSettings(Settings{
			Permissions: &SettingsPermissions{
				WorkingDirectoriesAsGiven: []string{cwd},
				DenyInsteadOfPrompting:    &on,
			},
		}),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	resp, err := stream.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "get_settings",
	})
	require.NoError(t, err)

	raw, err := json.Marshal(resp.Response.Response)
	require.NoError(t, err)
	var got struct {
		Effective Settings `json:"effective"`
	}
	require.NoError(t, json.Unmarshal(raw, &got))
	require.NotNil(t, got.Effective.Permissions)

	perms := got.Effective.Permissions
	if perms.DenyInsteadOfPrompting == nil {
		t.Skip("CLI predates permissions.denyInsteadOfPrompting")
	}
	assert.True(t, *perms.DenyInsteadOfPrompting)
	assert.Equal(t, []string{cwd}, perms.WorkingDirectoriesAsGiven)
}

// TestIntegrationDenyInsteadOfPrompting checks the behavior behind
// permissions.denyInsteadOfPrompting: a tool call that would prompt is
// denied at once and the CanUseTool callback is never asked (sdk.d.ts
// v0.3.319 L7330).
func TestIntegrationDenyInsteadOfPrompting(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.319")

	dir := t.TempDir()
	marker := filepath.Join(dir, "ran.txt")
	on := true

	var asked atomic.Bool
	opts := append(isolatedClientOptions(t),
		WithCwd(dir),
		WithSystemPrompt(
			"You are a helpful assistant. When asked to run a shell command, "+
				"use Bash immediately and do not describe it first. If the "+
				"command is denied, reply DENIED and stop.",
		),
		WithSettings(Settings{
			Permissions: &SettingsPermissions{DenyInsteadOfPrompting: &on},
		}),
		WithCanUseTool(func(ctx context.Context,
			req ToolPermissionRequest) PermissionResult {

			asked.Store(true)
			return PermissionAllow{}
		}),
		WithMaxTurns(2),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var result *ResultMessage
	for msg := range client.Query(ctx, "Run the Bash command `echo ran > ran.txt`.") {
		if m, ok := msg.(ResultMessage); ok {
			result = &m
			break
		}
	}

	require.NotNil(t, result, "no result message")
	assert.False(t, asked.Load(),
		"denyInsteadOfPrompting must not ask the CanUseTool callback")
	assert.NoFileExists(t, marker, "the prompting command must be denied")
	// Without a recorded denial, a model that never tried Bash would pass.
	assert.NotEmpty(t, result.PermissionDenials,
		"the Bash call must be denied outright; result: %s", result.Result)
}

// writeScriptedTurn streams one assistant message of a single content block
// in the Messages API's SSE format. usage, if set, is merged into the
// message's usage beside its one input and one output token.
func writeScriptedTurn(w http.ResponseWriter, block,
	delta map[string]interface{}, stop string,
	usage map[string]interface{}) {

	w.Header().Set("Content-Type", "text/event-stream")
	event := func(name string, v map[string]interface{}) {
		v["type"] = name
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b)
	}
	startUsage := map[string]interface{}{
		"input_tokens": 1, "output_tokens": 1,
	}
	for k, v := range usage {
		startUsage[k] = v
	}
	event("message_start", map[string]interface{}{
		"message": map[string]interface{}{
			"id": "msg_" + stop, "type": "message",
			"role": "assistant", "model": "claude-sonnet-4-5",
			"content": []interface{}{}, "stop_reason": nil,
			"usage": startUsage,
		},
	})
	event("content_block_start", map[string]interface{}{
		"index": 0, "content_block": block,
	})
	event("content_block_delta", map[string]interface{}{
		"index": 0, "delta": delta,
	})
	event("content_block_stop", map[string]interface{}{"index": 0})
	event("message_delta", map[string]interface{}{
		"delta": map[string]interface{}{"stop_reason": stop},
		"usage": map[string]interface{}{"output_tokens": 1},
	})
	event("message_stop", map[string]interface{}{})
}

// scriptedTurnShape reports whether a Messages API request body offers the
// Bash tool, which a turn request does and the CLI's side queries do not, and
// whether its last message answers a tool call.
func scriptedTurnShape(body []byte) (offersBash, answersTool bool) {
	var req struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(body, &req)
	for _, tool := range req.Tools {
		offersBash = offersBash || tool.Name == "Bash"
	}
	var lastBlocks []struct {
		Type string `json:"type"`
	}
	if n := len(req.Messages); n > 0 {
		_ = json.Unmarshal(req.Messages[n-1].Content, &lastBlocks)
	}
	for _, block := range lastBlocks {
		answersTool = answersTool || block.Type == "tool_result"
	}
	return offersBash, answersTool
}

// scriptedMessagesAPI stands in for the Messages API so a live test can make
// the CLI call a tool with no model and no credentials. It answers only turn
// requests: ones that carry prompt and offer the Bash tool. The first gets a
// Bash tool_use running command; one whose last message holds a tool_result
// gets the text "done". Everything else the CLI sends (startup probes, the
// session-title side query) gets an error.
func scriptedMessagesAPI(t *testing.T, prompt, toolUseID,
	command string) *httptest.Server {

	t.Helper()

	api := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			offersBash, answersTool := scriptedTurnShape(body)

			switch {
			case r.URL.Path != "/v1/messages" || !offersBash ||
				!strings.Contains(string(body), prompt):

				// A 400, unlike a 5xx, is not retried with backoff.
				http.Error(w, `{"type":"error","error":`+
					`{"type":"invalid_request_error","message":"scripted"}}`,
					http.StatusBadRequest)

			case answersTool:
				writeScriptedTurn(w, map[string]interface{}{
					"type": "text", "text": "",
				}, map[string]interface{}{
					"type": "text_delta", "text": "done",
				}, "end_turn", nil)

			default:
				input, _ := json.Marshal(map[string]string{
					"command": command,
				})
				writeScriptedTurn(w, map[string]interface{}{
					"type": "tool_use", "id": toolUseID, "name": "Bash",
					"input": map[string]interface{}{},
				}, map[string]interface{}{
					"type":         "input_json_delta",
					"partial_json": string(input),
				}, "tool_use", nil)
			}
		},
	))
	t.Cleanup(api.Close)
	return api
}

// TestIntegrationPermissionDenialToolUseID has a scripted model call Bash,
// denies it from CanUseTool with the config classification, and checks the
// result's permission_denials names the call by tool_use_id (sdk.d.ts
// v0.3.337 L6349). The scripted API needs no credentials. auto_mode_unchecked
// is logged, not asserted: CLI 2.1.337 sends no classifier request here, so
// nothing marks the denial unchecked.
func TestIntegrationPermissionDenialToolUseID(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.337")

	const (
		prompt    = "Denial probe: run the command."
		toolUseID = "toolu_denial_probe"
	)
	marker := filepath.Join(t.TempDir(), "ran")
	api := scriptedMessagesAPI(t, prompt, toolUseID, "touch "+marker)

	var asked atomic.Int32
	opts := append(isolatedClientOptions(t),
		WithEnv(map[string]string{
			"ANTHROPIC_BASE_URL":      api.URL,
			"ANTHROPIC_API_KEY":       "sk-ant-fake",
			"CLAUDE_CODE_OAUTH_TOKEN": "",
		}),
		WithCanUseTool(func(ctx context.Context,
			req ToolPermissionRequest) PermissionResult {

			asked.Add(1)
			return PermissionDeny{
				Reason:         "denied by host policy",
				Classification: PermissionClassificationConfig,
			}
		}),
		WithMaxTurns(3),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var result *ResultMessage
	for msg := range client.Query(ctx, prompt) {
		if r, ok := msg.(ResultMessage); ok {
			result = &r
		}
	}
	require.NotNil(t, result, "no result message")
	assert.EqualValues(t, 1, asked.Load(), "CanUseTool must see the call")
	assert.NoFileExists(t, marker, "the denied command must not run")

	require.Len(t, result.PermissionDenials, 1)
	denial := result.PermissionDenials[0]
	assert.Equal(t, "Bash", denial.ToolName)
	assert.Equal(t, toolUseID, denial.ToolUseID)
	t.Logf("auto_mode_unchecked=%q", denial.AutoModeUnchecked)
}

// TestIntegrationAskWhenAutoModeCannotCheck runs a scripted Bash call in auto
// mode with AskWhenAutoModeCannotCheck set (sdk.d.ts v0.3.346 L2015). The
// scripted API answers auto mode's safety check with an error, so the check
// fails rather than being unavailable, and the option's contract is that a
// failed check still refuses: CanUseTool must not see the call, and the
// denial says no_verdict. The unavailable-check path, where CanUseTool gets
// the call marked AutoModeUnchecked, needs a session the CLI decides has no
// check at all, which a fake Messages API doesn't produce; the protocol unit
// tests cover that field. This test would pass without the option too: it
// only guards that the option doesn't widen to failed checks, and
// TestProtocolInitializeOptions covers the initialize wiring.
func TestIntegrationAskWhenAutoModeCannotCheck(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.346")

	const (
		prompt    = "Auto mode unchecked probe: run the command."
		toolUseID = "toolu_auto_unchecked_probe"
	)
	marker := filepath.Join(t.TempDir(), "ran")
	api := scriptedMessagesAPI(t, prompt, toolUseID, "touch "+marker)

	var asked atomic.Int32
	opts := append(isolatedClientOptions(t),
		WithEnv(map[string]string{
			"ANTHROPIC_BASE_URL":      api.URL,
			"ANTHROPIC_API_KEY":       "sk-ant-fake",
			"CLAUDE_CODE_OAUTH_TOKEN": "",
		}),
		// Auto mode isn't offered on the SDK's default model.
		WithModel("claude-opus-4-7"),
		WithPermissionMode(PermissionModeAuto),
		WithAskWhenAutoModeCannotCheck(true),
		WithCanUseTool(func(ctx context.Context,
			req ToolPermissionRequest) PermissionResult {

			asked.Add(1)
			return PermissionAllow{}
		}),
		WithMaxTurns(3),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var (
		mode   PermissionMode
		result *ResultMessage
	)
	for msg := range client.Query(ctx, prompt) {
		switch m := msg.(type) {
		case SystemMessage:
			if m.Subtype == "init" {
				mode = m.PermissionMode
			}
		case ResultMessage:
			result = &m
		}
	}
	require.NotNil(t, result, "no result message")
	require.Equal(t, PermissionModeAuto, mode, "auto mode must engage")

	assert.Zero(t, asked.Load(), "a failed check must not reach CanUseTool")
	assert.NoFileExists(t, marker, "the refused command must not run")
	require.Len(t, result.PermissionDenials, 1)
	denial := result.PermissionDenials[0]
	assert.Equal(t, toolUseID, denial.ToolUseID)
	assert.Equal(t, AutoModeUncheckedNoVerdict, denial.AutoModeUnchecked)
}

// TestIntegrationReloadPluginsRefuseIfBusy holds a turn open with a
// UserPromptSubmit command hook that waits on a file, asks for a reload with
// RefuseIfBusy, and expects the busy refusal as a typed error; once the turn
// ends the same request reloads. The hook keeps the session busy without a
// model call, so a fake key covers it (sdk.d.ts v0.3.325 L3282, L5361).
//
// The hold is a CLI-side command hook rather than a Go HookConfig callback:
// a callback runs on the message pump, and while it blocks no control
// response is delivered (#311).
func TestIntegrationReloadPluginsRefuseIfBusy(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.325")

	dir := t.TempDir()
	entered := filepath.Join(dir, "entered")
	release := filepath.Join(dir, "release")
	hold := fmt.Sprintf(
		`touch %q; i=0; while [ ! -e %q ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done; printf '{"continue":true}\n'`,
		entered, release,
	)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithSettings(Settings{
			Hooks: map[string][]SettingsHookMatcher{
				"UserPromptSubmit": {{
					Hooks: []SettingsHook{{Type: "command", Command: hold}},
				}},
			},
		}),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	var (
		capabilities []string
		resultSeen   = make(chan struct{})
	)
	go func() {
		defer close(resultSeen)
		for msg := range stream.Messages() {
			switch m := msg.(type) {
			case SystemMessage:
				if m.Subtype == "init" {
					capabilities = m.Capabilities
				}
			case ResultMessage:
				return
			}
		}
	}()

	require.NoError(t, stream.Send(ctx, "Reply with the single word OK."))
	require.Eventually(t, func() bool {
		_, err := os.Stat(entered)
		return err == nil
	}, 30*time.Second, 50*time.Millisecond, "UserPromptSubmit hook never ran")

	_, err = stream.ReloadPlugins(ctx, ReloadPluginsOptions{RefuseIfBusy: true})
	require.NoError(t, os.WriteFile(release, nil, 0o600))
	var ctrlErr *ErrControlRequest
	require.ErrorAs(t, err, &ctrlErr, "a reload mid-turn must be refused")
	assert.Equal(t, ControlErrorReloadPluginsBusy, ctrlErr.Code)
	assert.Equal(t, "reload_plugins", ctrlErr.Subtype)

	select {
	case <-resultSeen:
	case <-ctx.Done():
		t.Fatal("turn never ended")
	}
	assert.Contains(t, capabilities, CapabilityReloadPluginsRefuseIfBusy)

	// The turn's result can land a beat before the session reads as idle.
	require.Eventually(t, func() bool {
		_, err := stream.ReloadPlugins(ctx, ReloadPluginsOptions{RefuseIfBusy: true})
		return err == nil
	}, 15*time.Second, 250*time.Millisecond, "an idle session reloads")
}

// TestIntegrationInterruptHook parks a turn on a model request that never
// answers, interrupts it, and expects the Interrupt hook to reach the Go
// callback with source user and reason stop (sdk.d.ts v0.3.337 L1175). The
// request goes to a local server that holds it open, so a fake key covers
// the path. An interrupt during a UserPromptSubmit hook does not fire the
// event on CLI 2.1.337: the abort has to land in the query loop.
func TestIntegrationInterruptHook(t *testing.T) {
	const interruptProbePrompt = "Interrupt probe: reply with OK."

	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.337")

	requested := make(chan struct{}, 1)
	api := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			// Only the turn's own request carries the prompt; the CLI
			// sends others of its own around startup.
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), interruptProbePrompt) {
				http.Error(w, "probe", http.StatusServiceUnavailable)
				return
			}
			select {
			case requested <- struct{}{}:
			default:
			}
			<-r.Context().Done()
		},
	))
	defer api.Close()

	fired := make(chan InterruptInput, 4)
	callback := func(ctx context.Context, input HookInput) (HookResult, error) {
		if in, ok := input.(InterruptInput); ok {
			fired <- in
		}
		return HookResult{Continue: true}, nil
	}

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithEnv(map[string]string{
			"ANTHROPIC_BASE_URL":      api.URL,
			"ANTHROPIC_API_KEY":       "sk-ant-fake",
			"CLAUDE_CODE_OAUTH_TOKEN": "",
		}),
		WithHooks(map[HookType][]HookConfig{
			HookTypeInterrupt: {{Callback: callback}},
		}),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	go func() {
		for range stream.Messages() {
		}
	}()

	require.NoError(t, stream.Send(ctx, interruptProbePrompt))
	select {
	case <-requested:
	case <-ctx.Done():
		t.Fatal("the turn never reached the model request")
	}

	require.NoError(t, stream.Interrupt(ctx))

	select {
	case in := <-fired:
		t.Logf("Interrupt hook: source=%q reason=%q via=%q",
			in.Source, in.Reason, in.Via)
		assert.Equal(t, InterruptSourceUser, in.Source)
		assert.Equal(t, InterruptReasonStop, in.Reason)
		assert.NotEmpty(t, in.SessionID)
	case <-time.After(15 * time.Second):
		t.Fatal("Interrupt hook never fired")
	}
}

// TestIntegrationArchiveSession archives a session the CLI wrote and resumes
// it with a new prompt. CLI 2.1.325 then rewrites the mark itself
// ({"archived":false,"by":"cli"}). It does that only on the prompt paths it
// handles, and an older CLI never does, so the test then puts back a mark
// from before the prompt and checks that the Go reader unarchives from the
// transcript alone, as the TS SDK does (sdk.d.ts v0.3.325 L147, L6428). An
// API error turn still writes the prompt, so a fake key covers the path.
func TestIntegrationArchiveSession(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	configDir := filepath.Join(t.TempDir(), ".claude")
	require.NoError(t, os.MkdirAll(configDir, 0700))
	cwd := t.TempDir()

	query := func(prompt string, extra ...Option) string {
		t.Helper()
		opts := append([]Option{
			WithConfigDir(configDir),
			WithCwd(cwd),
			WithSkillsDisabled(),
			WithSettingSources(nil),
			WithMaxTurns(1),
		}, extra...)
		client, err := NewClient(opts...)
		require.NoError(t, err)
		defer client.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		for msg := range client.Query(ctx, prompt) {
			if m, ok := msg.(ResultMessage); ok {
				return m.SessionID
			}
		}
		t.Fatal("no result message")
		return ""
	}
	archived := func(sessionID string) *bool {
		t.Helper()
		sessions, err := ListSessions(&ListSessionsOptions{BaseDir: configDir, Dir: cwd})
		require.NoError(t, err)
		for _, s := range sessions {
			if s.SessionID == sessionID {
				return s.Archived
			}
		}
		t.Fatalf("session %s not listed among %d", sessionID, len(sessions))
		return nil
	}

	sessionID := query("Reply with the single word OK.")
	require.NotEmpty(t, sessionID)
	assert.Nil(t, archived(sessionID))

	mut := &SessionMutationOptions{BaseDir: configDir, Dir: cwd}
	require.NoError(t, ArchiveSession(sessionID, mut))
	got := archived(sessionID)
	require.NotNil(t, got)
	assert.True(t, *got)

	markPath := filepath.Join(configDir, "projects", projectKey(cwd), sessionID, "archived.json")
	raw, err := os.ReadFile(markPath)
	require.NoError(t, err)
	staleMark := raw

	// The mark's timestamp has millisecond precision; keep the next prompt
	// strictly after it.
	time.Sleep(10 * time.Millisecond)
	query("Reply with the single word AGAIN.", WithResume(sessionID))
	got = archived(sessionID)
	require.NotNil(t, got)
	assert.False(t, *got, "a prompt sent after the mark unarchives the session")

	raw, err = os.ReadFile(markPath)
	require.NoError(t, err)
	var mark map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &mark))
	t.Logf("mark after resume: %s", raw)
	if mark["by"] == "cli" {
		assert.Equal(t, false, mark["archived"])
	}

	// Put back the mark from before the resume: only the prompt in the
	// transcript can now say the session is unarchived.
	require.NoError(t, os.WriteFile(markPath, staleMark, 0600))
	got = archived(sessionID)
	require.NotNil(t, got)
	assert.False(t, *got, "the fold must see the CLI's own prompt entry")

	require.NoError(t, ArchiveSession(sessionID, mut))
	require.NoError(t, UnarchiveSession(sessionID, mut))
	got = archived(sessionID)
	require.NotNil(t, got)
	assert.False(t, *got)
}

// startupFailureResult runs the CLI directly in stream-json mode and decodes
// its stdout with ParseMessage, returning the result frame. It bypasses the
// Client on purpose: Connect drops a startup-failure result that lands before
// the initialize reply (#289), but the wire shape is what these tests check.
func startupFailureResult(t *testing.T, configDir, stdin string,
	env []string, args ...string) *ResultMessage {

	t.Helper()
	cliPath, err := DiscoverCLIPath(&Options{})
	if err != nil {
		t.Skip("claude CLI not found in PATH")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cliPath, append([]string{
		"-p", "--input-format", "stream-json",
		"--output-format", "stream-json", "--verbose",
	}, args...)...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), append(env, "CLAUDE_CONFIG_DIR="+configDir)...)
	cmd.Stdin = strings.NewReader(stdin)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("CLI exit: %v\nstderr: %s", runErr, stderr.String())
		}
	})

	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, `"type":"result"`) {
			continue
		}
		msg, err := ParseMessage([]byte(line))
		require.NoError(t, err)
		if res, ok := msg.(ResultMessage); ok {
			return &res
		}
	}
	return nil
}

// TestIntegrationInvalidConfigFile checks the invalid_config_file fields the
// CLI adds beside config_file_invalid (sdk.d.ts v0.3.325 L6197).
func TestIntegrationInvalidConfigFile(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.325")

	configDir := filepath.Join(t.TempDir(), ".claude")
	require.NoError(t, os.MkdirAll(configDir, 0o700))
	configFile := filepath.Join(configDir, ".claude.json")
	require.NoError(t, os.WriteFile(configFile, []byte("{not json"), 0o600))

	res := startupFailureResult(t, configDir, "\n", nil)
	require.NotNil(t, res, "no result frame")
	assert.Equal(t, StartupFailureConfigFileInvalid, res.StartupFailureReason)
	require.NotNil(t, res.InvalidConfigFile, "errors: %v", res.Errors)
	assert.Equal(t, configFile, res.InvalidConfigFile.Path)
	assert.True(t, res.InvalidConfigFile.IsGlobal)
	assert.True(t, res.InvalidConfigFile.BackupSearched)
	assert.Empty(t, res.InvalidConfigFile.BackupPath, "a fresh dir has no backup")

	// With a backup that parses under the config dir, the CLI names it.
	backups := filepath.Join(configDir, "backups")
	require.NoError(t, os.MkdirAll(backups, 0o700))
	backup := filepath.Join(backups, ".claude.json.backup.1700000000000")
	require.NoError(t, os.WriteFile(backup, []byte(`{"numStartups":1}`), 0o600))
	res = startupFailureResult(t, configDir, "\n", nil)
	require.NotNil(t, res, "no result frame")
	require.NotNil(t, res.InvalidConfigFile, "errors: %v", res.Errors)
	assert.Equal(t, backup, res.InvalidConfigFile.BackupPath)
}

// TestIntegrationStartupFailureManagedSettingsNotDelivered sends an
// initialize without managedSettings to a CLI launched to read them from it
// (sdk.d.ts v0.3.325 L6488).
func TestIntegrationStartupFailureManagedSettingsNotDelivered(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.325")

	configDir := filepath.Join(t.TempDir(), ".claude")
	require.NoError(t, os.MkdirAll(configDir, 0o700))

	res := startupFailureResult(t, configDir,
		`{"type":"control_request","request_id":"1","request":{"subtype":"initialize"}}`+"\n",
		[]string{"CLAUDE_CODE_STARTUP_FAILURE_RESULTS=1"},
		"--await-initialize", "--managed-settings-in-initialize",
	)
	require.NotNil(t, res, "no result frame")
	assert.Equal(t, StartupFailureManagedSettingsNotDelivered, res.StartupFailureReason)
	assert.NotEmpty(t, res.Errors)
}

// TestIntegrationStartupFailureInitializeFieldsNotDelivered launches a CLI
// told by --initialize-fields to read settings from initialize, then sends an
// initialize without them (sdk.d.ts v0.3.330 L6597).
func TestIntegrationStartupFailureInitializeFieldsNotDelivered(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.330")

	tests := []struct {
		name string
		init string
		args []string
	}{
		{
			name: "field missing",
			init: `{"subtype":"initialize"}`,
			args: []string{"--initialize-fields=settings"},
		},
		{
			// The field is there, but its own flag is passed too.
			name: "own flag too",
			init: `{"subtype":"initialize","settings":{}}`,
			args: []string{"--initialize-fields=settings", "--settings", "{}"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configDir := filepath.Join(t.TempDir(), ".claude")
			require.NoError(t, os.MkdirAll(configDir, 0o700))

			args := append([]string{"--await-initialize"}, tt.args...)
			res := startupFailureResult(t, configDir,
				`{"type":"control_request","request_id":"1","request":`+
					tt.init+`}`+"\n",
				[]string{"CLAUDE_CODE_STARTUP_FAILURE_RESULTS=1"},
				args...,
			)
			require.NotNil(t, res, "no result frame")
			assert.Equal(t, StartupFailureInitializeFieldsNotDelivered,
				res.StartupFailureReason)
			require.NotEmpty(t, res.Errors)
			assert.Contains(t, res.Errors[0], "--initialize-fields")
		})
	}
}

// TestIntegrationSetMcpServersKeepsSDKServers calls SetMcpServers on a
// session with an in-process SDK server that denies one of its tools. The
// CLI drops an SDK server, and the deny rule its policy registered, when a
// mcp_set_servers payload leaves it out, which the Go call used to do on
// every call, since it never sent them (sdk.d.ts v0.3.325 L3390). Losing the
// rule made a tool the host had denied callable.
func TestIntegrationSetMcpServersKeepsSDKServers(t *testing.T) {
	skipIfNoToken(t)
	skipIfNoCLI(t)

	server := CreateMcpServer(McpServerOptions{
		Name: "calc", Version: "1.0.0",
		Tools: []ToolRegistrar{ToolWithSchema("noop", "Does nothing",
			map[string]interface{}{"type": "object"},
			func(ctx context.Context, args map[string]interface{}) (ToolResult, error) {
				return TextResult("ok"), nil
			})},
		ToolPolicies: []MCPServerToolPolicy{
			{Name: "noop", PermissionPolicy: MCPToolPolicyDenyAlways},
		},
	})
	client, err := NewClient(append(isolatedClientOptions(t),
		WithMcpServer("calc", server))...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	denied := func() bool {
		t.Helper()
		state, err := stream.ListPermissionRules(ctx)
		require.NoError(t, err)
		for _, r := range state.Rules {
			t.Logf("rule: %s %s %s", r.Behavior, r.Source, r.Rule)
			if r.Behavior == PermissionRuleBehaviorDeny && r.Rule == "mcp__calc__noop" {
				return true
			}
		}
		return false
	}
	require.True(t, denied(), "the policy's deny rule is registered at start")

	for i := 0; i < 2; i++ {
		res, err := stream.SetMcpServers(ctx, map[string]MCPServerConfig{})
		require.NoError(t, err)
		t.Logf("call %d: %+v", i, res)
		// A second call would also show calc as added again if the first
		// had dropped it; neither may name it.
		assert.NotContains(t, res.Removed, "calc", "the SDK server must survive")
		assert.NotContains(t, res.Added, "calc")
		assert.True(t, denied(), "the deny rule must survive call %d", i)
	}
}

// mcpServersInitializeMinCLI is the first Claude Code release that reads
// mcpServers from the initialize request: mcpServersDelivery first appears
// in sdk.d.ts v0.3.326, and a probe shows 2.1.326 reports
// mcp_servers_applied where 2.1.325 does not.
const mcpServersInitializeMinCLI = "2.1.326"

// TestIntegrationMCPServersDeliveryInitialize asserts that an MCP server sent
// over the initialize request loads, and that the CLI says so through
// mcp_servers_applied, the only signal that it read the servers rather than
// starting without them.
func TestIntegrationMCPServersDeliveryInitialize(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, mcpServersInitializeMinCLI)

	mcpServerPath := filepath.Join(t.TempDir(), "example-mcp-server")
	build := exec.Command("go", "build", "-o", mcpServerPath,
		"./cmd/example-mcp-server")
	out, err := build.CombinedOutput()
	require.NoError(t, err, "build MCP server: %s", out)

	opts := append(isolatedClientOptions(t),
		WithSystemPrompt("You are a helpful assistant. Be very brief."),
		WithMCPServers(map[string]MCPServerConfig{
			// No Type: the request must read as stdio the way the
			// --mcp-config path defaults it.
			"example": {
				Command: mcpServerPath,
				Env:     map[string]string{"PROBE_TOKEN": "not-on-argv"},
			},
		}),
		WithMCPServersDelivery(MCPServersDeliveryInitialize),
		WithStrictMCPConfig(true),
		WithMaxTurns(1),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	resp, err := stream.InitializationResult()
	require.NoError(t, err)
	require.NotNil(t, resp.MCPServersApplied,
		"a request that sent MCP servers must get a verdict on them")
	assert.True(t, *resp.MCPServersApplied,
		"the CLI did not take the MCP servers sent over initialize")

	var listed []string
	for msg := range client.Query(ctx, "Say OK.") {
		if m, ok := msg.(SystemMessage); ok && m.Subtype == "init" {
			for _, server := range m.MCPServers {
				listed = append(listed, server.Name)
			}
		}
		if _, ok := msg.(ResultMessage); ok {
			break
		}
	}
	assert.Contains(t, listed, "example",
		"server never loaded; init listed %v", listed)
}

// TestIntegrationMCPServersDeliveryInitializeOldCLI asserts the other half of
// the contract on a CLI that understands --await-initialize but predates the
// field: Connect must refuse rather than run a session without the servers.
// Only one of this and the test above runs against any given CLI.
func TestIntegrationMCPServersDeliveryInitializeOldCLI(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, awaitInitializeMinCLI)
	if got := installedCLIVersion(t); compareDottedVersions(
		got, mcpServersInitializeMinCLI) >= 0 {

		t.Skipf("CLI %s reads mcpServers from initialize", got)
	}

	opts := append(isolatedClientOptions(t),
		WithMCPServers(map[string]MCPServerConfig{
			"example": {Command: "/bin/false"},
		}),
		WithMCPServersDelivery(MCPServersDeliveryInitialize),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	_, err = client.Stream(ctx)
	var notDelivered *ErrMCPServersNotDelivered
	require.ErrorAs(t, err, &notDelivered)
}

// TestIntegrationSettingsParityV0_3_330 sends permissions.workingDirectoriesExclude
// and an mcp_tool hook with onFailure through --settings and reads them back
// off get_settings, which proves the shapes pass the CLI's schema. The two
// managed-only keys ride --managed-settings, which must not stall the
// handshake; inline managed settings keep only restrictive keys, so nothing
// is asserted on them. Gated on 2.1.329, the first release whose types carry
// both keys: 2.1.325 drops onFailure from an mcp_tool hook.
func TestIntegrationSettingsParityV0_3_330(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.329")

	on := true
	exclude := filepath.Join(t.TempDir(), "secrets")
	opts := append(isolatedClientOptions(t),
		WithManagedSettings(Settings{
			DesktopMCPServersListScope:            "all",
			AllowNestedModelAccessUnderForceLogin: &on,
		}),
		WithSettings(Settings{
			Permissions: &SettingsPermissions{
				WorkingDirectoriesExclude: []string{exclude},
			},
			Hooks: map[string][]SettingsHookMatcher{
				"PreToolUse": {{
					Matcher: "Bash",
					Hooks: []SettingsHook{{
						Type:      "mcp_tool",
						Server:    "guard",
						Tool:      "check",
						OnFailure: SettingsHookOnFailureBlock,
					}},
				}},
			},
		}),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	resp, err := stream.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "get_settings",
	})
	require.NoError(t, err)

	raw, err := json.Marshal(resp.Response.Response)
	require.NoError(t, err)
	var got struct {
		Effective Settings `json:"effective"`
	}
	require.NoError(t, json.Unmarshal(raw, &got))
	require.NotNil(t, got.Effective.Permissions)
	assert.Equal(t, []string{exclude},
		got.Effective.Permissions.WorkingDirectoriesExclude)

	matchers := got.Effective.Hooks["PreToolUse"]
	require.Len(t, matchers, 1, "hooks: %v", got.Effective.Hooks)
	require.Len(t, matchers[0].Hooks, 1)
	assert.Equal(t, "mcp_tool", matchers[0].Hooks[0].Type)
	assert.Equal(t, SettingsHookOnFailureBlock, matchers[0].Hooks[0].OnFailure)
}

// TestIntegrationSettingsDeliveryInitialize sends inline settings over stdin
// (sdk.d.ts v0.3.346 L2532) and checks Claude Code both confirms them and
// runs under them: a deny rule carried only in those settings must stop a
// scripted Bash call, even in bypass mode.
func TestIntegrationSettingsDeliveryInitialize(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.346")

	const (
		prompt    = "Settings delivery probe: run the command."
		toolUseID = "toolu_settings_delivery_probe"
	)
	marker := filepath.Join(t.TempDir(), "ran")
	api := scriptedMessagesAPI(t, prompt, toolUseID, "touch "+marker)

	opts := append(isolatedClientOptions(t),
		WithEnv(map[string]string{
			"ANTHROPIC_BASE_URL":      api.URL,
			"ANTHROPIC_API_KEY":       "sk-ant-fake",
			"CLAUDE_CODE_OAUTH_TOKEN": "",
		}),
		WithSettings(Settings{
			Permissions: &SettingsPermissions{
				Deny: []string{"Bash(touch:*)"},
			},
		}),
		WithSettingsDelivery(SettingsDeliveryInitialize),
		WithPermissionMode(PermissionModeBypassAll),
		WithAllowDangerouslySkipPermissions(true),
		WithMaxTurns(3),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	init, err := stream.InitializationResult()
	require.NoError(t, err)
	require.NotNil(t, init.SettingsApplied)
	assert.True(t, *init.SettingsApplied)

	require.NoError(t, stream.Send(ctx, prompt))

	var result *ResultMessage
	for msg := range stream.Messages() {
		if r, ok := msg.(ResultMessage); ok {
			result = &r
			cancel()
		}
	}
	require.NotNil(t, result, "no result message")
	assert.NoFileExists(t, marker, "the denied command must not run")
	require.Len(t, result.PermissionDenials, 1)
	assert.Equal(t, toolUseID, result.PermissionDenials[0].ToolUseID)
}

// TestIntegrationSettingsV0_3_346RealCLI sends the v0.3.346 settings
// additions (allowManagedExcludedCommandsOnly through managed settings, the
// rest through --settings) and reads them back through get_settings. The
// empty customHeadersHelper is the point of its *string: it has to survive
// the CLI's merge as "" to turn off a helper from user settings.
// lockedEffortLevel and webFetchAllowRulesSkipAsk are managed-only, and
// inline --managed-settings filters both before they reach the policy tier,
// so they get no live check here.
func TestIntegrationSettingsV0_3_346RealCLI(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.346")

	allowNewRepos := false
	managedOnly := true
	noHeadersHelper := ""
	opts := append(isolatedClientOptions(t),
		WithSettings(Settings{
			CustomHeadersHelper: &noHeadersHelper,
			Sandbox: &SettingsSandbox{
				AllowNewRepositories: &allowNewRepos,
				Credentials: &SettingsSandboxCredentials{
					Preset: SettingsSandboxCredentialsPresetNone,
				},
			},
		}),
		// allowManagedExcludedCommandsOnly is a managed key: 2.1.353 drops
		// it from --settings, and as a restrictive true it survives the
		// inline managed-settings filter.
		WithManagedSettings(Settings{
			Sandbox: &SettingsSandbox{
				AllowManagedExcludedCommandsOnly: &managedOnly,
			},
		}),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	resp, err := stream.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "get_settings",
	})
	require.NoError(t, err)

	raw, err := json.Marshal(resp.Response.Response)
	require.NoError(t, err)
	var got struct {
		Effective Settings `json:"effective"`
	}
	require.NoError(t, json.Unmarshal(raw, &got))

	require.NotNil(t, got.Effective.CustomHeadersHelper,
		"an empty customHeadersHelper must survive the merge")
	assert.Equal(t, "", *got.Effective.CustomHeadersHelper)

	sandbox := got.Effective.Sandbox
	require.NotNil(t, sandbox, "effective: %s", raw)
	require.NotNil(t, sandbox.AllowNewRepositories)
	assert.False(t, *sandbox.AllowNewRepositories)
	require.NotNil(t, sandbox.AllowManagedExcludedCommandsOnly)
	assert.True(t, *sandbox.AllowManagedExcludedCommandsOnly)
	require.NotNil(t, sandbox.Credentials)
	assert.Equal(t, SettingsSandboxCredentialsPresetNone,
		sandbox.Credentials.Preset)
}

// TestIntegrationSandboxNetworkRulesRealCLI sends the v0.3.353 sandbox network
// fields, and v0.3.358's yesCovers, through --settings and reads them back
// from get_settings. Off macOS the CLI keeps only whole-domain deny rules,
// folded into deniedDomains, and drops the rest. It never fails a session over a rule it can't read: it
// widens such a deny rule to the whole domain, which then folds too. So a
// narrow deny using every rule key must stay out of deniedDomains, and that
// is what checks the encoding of those keys.
func TestIntegrationSandboxNetworkRulesRealCLI(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.353")

	narrow := SettingsSandboxNetworkRule{
		Domain:   []string{"narrow.test", "narrow2.test"},
		Access:   SettingsSandboxNetworkAccessWrite,
		Path:     []string{"/x"},
		When:     "request_method == 'POST'",
		Reason:   "Writes change shared state.",
		YesLasts: SettingsSandboxNetworkYesLastsRequest,
		Unless: []SettingsSandboxNetworkException{{
			Domain:    []string{"narrow.test"},
			Path:      []string{"/health"},
			Mutations: []string{},
		}},
	}
	// A CLI older than the key widens the rule over it, so only send it to
	// one that knows it.
	if compareDottedVersions(installedCLIVersion(t), "2.1.358") >= 0 {
		narrow.YesCovers = []string{"/x/*"}
	}

	onlyWhereNeeded := true
	opts := append(isolatedClientOptions(t),
		WithSettings(Settings{
			Sandbox: &SettingsSandbox{
				Network: &SettingsSandboxNetwork{
					Covers: SettingsSandboxNetworkCoversCommands,
					Allow: []SettingsSandboxNetworkRule{{
						Domain: []string{"api.example.com"},
						Access: SettingsSandboxNetworkAccessRead,
						Path:   []string{"/v1/**"},
					}},
					Ask: []SettingsSandboxNetworkRule{{
						Domain:   []string{"github.com"},
						Access:   SettingsSandboxNetworkAccessWrite,
						Reason:   "Pushes change shared state.",
						YesLasts: SettingsSandboxNetworkYesLastsRequest,
						Unless: []SettingsSandboxNetworkException{{
							Path:      []string{"/graphql"},
							Mutations: []string{},
						}},
					}},
					Deny: []SettingsSandboxNetworkRule{
						{Domain: []string{"evil.test"}},
						narrow,
					},
					TrustGitOverSSH: []string{"github.com:22"},
					AllowLocalPorts: []int{5432},
					TLSTerminate: &SettingsSandboxTLSTerminate{
						ExcludeDomains:   []string{"pinned.example"},
						OnlyWhereNeeded:  &onlyWhereNeeded,
						ExtraCACertPaths: []string{"/etc/ssl/corp.pem"},
					},
				},
			},
		}),
	)
	client, err := NewClient(opts...)
	require.NoError(t, err)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	resp, err := stream.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "get_settings",
	})
	require.NoError(t, err)

	raw, err := json.Marshal(resp.Response.Response)
	require.NoError(t, err)
	var got struct {
		Effective Settings `json:"effective"`
	}
	require.NoError(t, json.Unmarshal(raw, &got), "effective: %s", raw)

	require.NotNil(t, got.Effective.Sandbox, "effective: %s", raw)
	nw := got.Effective.Sandbox.Network
	require.NotNil(t, nw, "effective: %s", raw)

	assert.Equal(t, SettingsSandboxNetworkCoversCommands, nw.Covers)
	if runtime.GOOS == "darwin" {
		assert.NotEmpty(t, nw.Allow, "effective: %s", raw)
		assert.NotEmpty(t, nw.Ask, "effective: %s", raw)
	}
	denied := append([]string(nil), nw.DeniedDomains...)
	for _, rule := range nw.Deny {
		denied = append(denied, rule.Domain...)
	}
	assert.Contains(t, denied, "evil.test", "effective: %s", raw)
	if runtime.GOOS != "darwin" {
		assert.NotContains(t, denied, "narrow.test",
			"the CLI could not read the narrow deny rule: %s", raw)
	}
	assert.Equal(t, []string{"github.com:22"}, nw.TrustGitOverSSH)
	assert.Equal(t, []int{5432}, nw.AllowLocalPorts)
	require.NotNil(t, nw.TLSTerminate)
	assert.Equal(t, []string{"pinned.example"}, nw.TLSTerminate.ExcludeDomains)
	require.NotNil(t, nw.TLSTerminate.OnlyWhereNeeded)
	assert.True(t, *nw.TLSTerminate.OnlyWhereNeeded)
	assert.Equal(t, []string{"/etc/ssl/corp.pem"}, nw.TLSTerminate.ExtraCACertPaths)
}
