package claudeagent

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSDKControlInitializeResponseClaudeCodeVersion(t *testing.T) {
	var resp SDKControlInitializeResponse
	require.NoError(t, json.Unmarshal(
		[]byte(`{"commands":[],"agents":[],"output_style":"default",`+
			`"available_output_styles":[],"models":[],"account":{},`+
			`"claude_code_version":"2.1.296"}`),
		&resp,
	))
	assert.Equal(t, "2.1.296", resp.ClaudeCodeVersion)

	data, err := json.Marshal(SDKControlInitializeResponse{})
	require.NoError(t, err)
	assert.NotContains(t, string(data), "claude_code_version")
}

func TestSDKControlInitializeResponseHooksApplied(t *testing.T) {
	tests := []struct {
		name string
		body string
		want *bool
	}{
		{
			name: "true when the CLI registered this initialize's hooks",
			body: `{"output_style": "default", "hooks_applied": true}`,
			want: boolPtr(true),
		},
		{
			name: "false when a repeated initialize's hooks were ignored",
			body: `{"output_style": "default", "hooks_applied": false}`,
			want: boolPtr(false),
		},
		{
			// Not the same as false: a CLI predating the field ignored
			// hooks on every repeated initialize without saying so.
			name: "nil when absent",
			body: `{"output_style": "default"}`,
			want: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var resp SDKControlInitializeResponse
			require.NoError(t, json.Unmarshal([]byte(tc.body), &resp))
			assert.Equal(t, tc.want, resp.HooksApplied)
		})
	}
}

func TestSDKControlInitializeResponseHooksAppliedOmitEmpty(t *testing.T) {
	data, err := json.Marshal(SDKControlInitializeResponse{})
	require.NoError(t, err)

	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &raw))
	assert.NotContains(t, raw, "hooks_applied")
}

// TestSDKControlInitializeResponseHookOnFailureSupported covers the field
// v0.3.319 adds to the initialize reply (sdk.d.ts L4838). Absent and false
// both mean onFailure is not honored, but only absent is what older CLIs
// send, so the pointer keeps them apart.
func TestSDKControlInitializeResponseHookOnFailureSupported(t *testing.T) {
	tests := []struct {
		name string
		body string
		want *bool
	}{
		{
			name: "true from a CLI that honors onFailure",
			body: `{"hook_on_failure_supported": true}`,
			want: boolPtr(true),
		},
		{
			name: "false",
			body: `{"hook_on_failure_supported": false}`,
			want: boolPtr(false),
		},
		{
			name: "nil when absent",
			body: `{}`,
			want: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var resp SDKControlInitializeResponse
			require.NoError(t, json.Unmarshal([]byte(tc.body), &resp))
			assert.Equal(t, tc.want, resp.HookOnFailureSupported)
		})
	}

	data, err := json.Marshal(SDKControlInitializeResponse{})
	require.NoError(t, err)
	assert.NotContains(t, string(data), "hook_on_failure_supported")
}

// TestSDKControlInitializeResponseResumesDeferredTool covers the marker
// v0.3.346 adds to the initialize reply (sdk.d.ts L5333).
func TestSDKControlInitializeResponseResumesDeferredTool(t *testing.T) {
	var resp SDKControlInitializeResponse
	require.NoError(t, json.Unmarshal(
		[]byte(`{"resumes_deferred_tool": true}`), &resp))
	assert.Equal(t, boolPtr(true), resp.ResumesDeferredTool)

	resp = SDKControlInitializeResponse{}
	require.NoError(t, json.Unmarshal([]byte(`{}`), &resp))
	assert.Nil(t, resp.ResumesDeferredTool)
}

// TestMcpServerStatusSource covers the source field v0.3.278 adds to the
// mcp_status rows (sdk.d.ts L1197). It is the reporting-side twin of the
// provenance carried on permission and hook payloads.
func TestMcpServerStatusSource(t *testing.T) {
	t.Run("sdk server", func(t *testing.T) {
		var got McpServerStatus
		require.NoError(t, json.Unmarshal([]byte(`{
			"name": "calculator",
			"status": "connected",
			"serverInfo": {"name": "calculator", "version": "1.0.0"},
			"source": "sdk"
		}`), &got))

		assert.Equal(t, MCPServerSourceSDK, got.Source)
		assert.True(t, got.IsSDK())
	})

	t.Run("configured server sharing the name is not sdk", func(t *testing.T) {
		var got McpServerStatus
		require.NoError(t, json.Unmarshal([]byte(`{
			"name": "calculator",
			"status": "connected",
			"source": "project"
		}`), &got))

		assert.Equal(t, MCPServerSourceProject, got.Source)
		assert.False(t, got.IsSDK())
	})

	// An older CLI sends no source at all. Unknown must not read as SDK.
	t.Run("absent source is unknown, not sdk", func(t *testing.T) {
		var got McpServerStatus
		require.NoError(t, json.Unmarshal([]byte(`{
			"name": "calculator",
			"status": "connected"
		}`), &got))

		assert.Empty(t, got.Source)
		assert.False(t, got.IsSDK())
	})

	t.Run("unknown source from a newer CLI is not sdk", func(t *testing.T) {
		var got McpServerStatus
		require.NoError(t, json.Unmarshal([]byte(`{
			"name": "future",
			"status": "connected",
			"source": "some-source-from-a-newer-cli"
		}`), &got))

		assert.Equal(t, MCPServerSource("some-source-from-a-newer-cli"), got.Source)
		assert.False(t, got.IsSDK())
	})

	// The field rides reload_plugins rows too, since they are the same type.
	t.Run("reload_plugins rows carry it", func(t *testing.T) {
		var got SDKControlReloadPluginsResponse
		require.NoError(t, json.Unmarshal([]byte(`{
			"commands": [],
			"agents": [],
			"plugins": [],
			"mcpServers": [{"name": "acme", "status": "connected", "source": "plugin"}],
			"error_count": 0
		}`), &got))

		require.Len(t, got.McpServers, 1)
		assert.Equal(t, MCPServerSourcePlugin, got.McpServers[0].Source)
		assert.False(t, got.McpServers[0].IsSDK())
	})
}

// TestSlashCommandBuiltin covers the builtin marker v0.3.278 adds to command
// rows (sdk.d.ts L8938).
func TestSlashCommandBuiltin(t *testing.T) {
	var got SlashCommand
	require.NoError(t, json.Unmarshal([]byte(`{
		"name": "usage",
		"description": "show usage",
		"argumentHint": "",
		"aliases": ["cost", "stats"],
		"builtin": true
	}`), &got))
	assert.True(t, got.Builtin)
	assert.Equal(t, []string{"cost", "stats"}, got.Aliases)

	// Absent marker (user/project/plugin command) reads false and is omitted
	// on the way back out.
	var custom SlashCommand
	require.NoError(t, json.Unmarshal([]byte(`{"name":"deploy","description":"","argumentHint":""}`), &custom))
	assert.False(t, custom.Builtin)

	data, err := json.Marshal(custom)
	require.NoError(t, err)
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &raw))
	assert.NotContains(t, raw, "builtin")
}

// TestHooksListingPolicyUnreadable covers the fail-closed marker v0.3.278 adds
// to the /hooks policy block (sdk.d.ts L3957).
func TestHooksListingPolicyUnreadable(t *testing.T) {
	var got HooksListingPolicy
	require.NoError(t, json.Unmarshal([]byte(`{
		"disabledByPolicy": false,
		"managedOnly": false,
		"pluginOnly": false,
		"allDisabled": false,
		"policyHookCount": 0,
		"policyUnreadable": true
	}`), &got))
	assert.True(t, got.PolicyUnreadable)

	// Readable managed settings omit the field; it must not marshal back.
	data, err := json.Marshal(HooksListingPolicy{})
	require.NoError(t, err)
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &raw))
	assert.NotContains(t, raw, "policyUnreadable")
}

// TestMcpServerStatusTools covers the tools list on an mcp_status row,
// including the MCP Apps _meta v0.3.290 adds (sdk.d.ts L1280).
func TestMcpServerStatusTools(t *testing.T) {
	var got McpServerStatus
	require.NoError(t, json.Unmarshal([]byte(`{
		"name": "widgets",
		"status": "connected",
		"scope": "project",
		"tools": [
			{
				"name": "show_chart",
				"description": "draw a chart",
				"annotations": {"readOnly": true},
				"_meta": {
					"ui": {
						"resourceUri": "ui://widgets/chart.html",
						"visibility": ["app"],
						"prefersBorder": true
					}
				}
			},
			{"name": "legacy", "_meta": {"ui/resourceUri": "ui://widgets/old.html"}},
			{"name": "plain"}
		]
	}`), &got))

	assert.Equal(t, "project", got.Scope)
	require.Len(t, got.Tools, 3)

	chart := got.Tools[0]
	assert.Equal(t, "draw a chart", chart.Description)
	require.NotNil(t, chart.Annotations)
	require.NotNil(t, chart.Annotations.ReadOnly)
	assert.True(t, *chart.Annotations.ReadOnly)
	assert.Nil(t, chart.Annotations.Destructive)
	assert.Equal(t, "ui://widgets/chart.html", chart.UIResourceURI())
	// Members the server added beyond resourceUri/visibility survive.
	ui := chart.Meta["ui"].(map[string]interface{})
	assert.Equal(t, true, ui["prefersBorder"])

	assert.Equal(t, "ui://widgets/old.html", got.Tools[1].UIResourceURI(),
		"the deprecated flat key still resolves")
	assert.Empty(t, got.Tools[2].UIResourceURI())
	assert.Nil(t, got.Tools[2].Meta)
}

func TestMcpServerStatusDisabledAndError(t *testing.T) {
	var got []McpServerStatus
	require.NoError(t, json.Unmarshal([]byte(`[
		{"name": "off", "status": "disabled"},
		{"name": "broken", "status": "failed", "error": "spawn ENOENT"}
	]`), &got))

	assert.Equal(t, McpServerStateDisabled, got[0].Status)
	assert.Equal(t, McpServerStateFailed, got[1].Status)
	assert.Equal(t, "spawn ENOENT", got[1].Error)
}

// TestPermissionRuleEntryMcpMountSource decodes a list_permission_rules
// entry from a Remote Control server mount, the source added in v0.3.316.
func TestPermissionRuleEntryMcpMountSource(t *testing.T) {
	var got PermissionRuleEntry
	require.NoError(t, json.Unmarshal([]byte(`{
		"behavior": "allow",
		"source": "mcpMount",
		"rule": "mcp__remote__read",
		"editability": "readonly"
	}`), &got))

	assert.Equal(t, PermissionRuleSourceMcpMount, got.Source)
	assert.Equal(t, PermissionRuleEditabilityReadonly, got.Editability)
}

// TestPermissionRulesStateWithheld covers the withheld flag a connection that
// stores its answers sets on list_permission_rules (sdk.d.ts v0.3.325
// L5279).
func TestPermissionRulesStateWithheld(t *testing.T) {
	var resp SDKControlListPermissionRulesResponse
	require.NoError(t, json.Unmarshal([]byte(`{"state":{"rules":[`+
		`{"behavior":"deny","source":"session","rule":"*(withheld)","editability":"readonly"}],`+
		`"workspaceDirectories":[],"originalCwd":"","managedOnly":false,"withheld":true}}`), &resp))
	assert.True(t, resp.State.Withheld)
	assert.Equal(t, "*(withheld)", resp.State.Rules[0].Rule)

	data, err := json.Marshal(SDKControlPermissionRulesState{})
	require.NoError(t, err)
	assert.NotContains(t, string(data), "withheld")
}
