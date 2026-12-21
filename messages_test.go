package claudeagent

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSDKControlRequestBodyInitializeOptions(t *testing.T) {
	trueVal := true
	falseVal := false

	body := SDKControlRequestBody{
		Subtype:                "initialize",
		PlanModeInstructions:   "plan first",
		ExcludeDynamicSections: &trueVal,
		Title:                  "custom title",
		Skills:                 []string{"go", "review"},
		PromptSuggestions:      &falseVal,
		AgentProgressSummaries: &trueVal,
		ForwardSubagentText:    &falseVal,
		ToolAliases:            map[string]string{"Bash": "mcp__workspace__bash"},
		SupportedDialogKinds:   []string{"refusal_fallback_prompt"},
	}

	data, err := json.Marshal(body)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))

	assert.Equal(t, "initialize", got["subtype"])
	assert.Equal(t, []interface{}{"refusal_fallback_prompt"}, got["supportedDialogKinds"])
	assert.Equal(t, "plan first", got["planModeInstructions"])
	assert.Equal(t, true, got["excludeDynamicSections"])
	assert.Equal(t, "custom title", got["title"])
	assert.Equal(t, []interface{}{"go", "review"}, got["skills"])
	assert.Equal(t, false, got["promptSuggestions"])
	assert.Equal(t, true, got["agentProgressSummaries"])
	assert.Equal(t, false, got["forwardSubagentText"])
	assert.Equal(t, map[string]interface{}{"Bash": "mcp__workspace__bash"}, got["toolAliases"])
}

func TestSDKControlRequestBodyInitializeOptionsOmitUnset(t *testing.T) {
	data, err := json.Marshal(SDKControlRequestBody{Subtype: "initialize"})
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))

	for _, key := range []string{
		"planModeInstructions",
		"excludeDynamicSections",
		"title",
		"skills",
		"promptSuggestions",
		"agentProgressSummaries",
		"forwardSubagentText",
		"toolAliases",
		"supportedDialogKinds",
	} {
		assert.NotContains(t, got, key)
	}
}

func TestSDKControlRegisterRepoRootJSON(t *testing.T) {
	reloadClaudeMD := true
	reloadPlugins := false
	reloadSkills := true
	body := SDKControlRequestBody{
		Subtype:        "register_repo_root",
		Directory:      "packages/app",
		ReloadClaudeMD: &reloadClaudeMD,
		ReloadPlugins:  &reloadPlugins,
		ReloadSkills:   &reloadSkills,
	}

	data, err := json.Marshal(body)
	require.NoError(t, err)

	var got SDKControlRequestBody
	require.NoError(t, json.Unmarshal(data, &got))
	assert.Equal(t, "register_repo_root", got.Subtype)
	assert.Equal(t, "packages/app", got.Directory)
	require.NotNil(t, got.ReloadClaudeMD)
	require.NotNil(t, got.ReloadPlugins)
	require.NotNil(t, got.ReloadSkills)
	assert.Equal(t, true, *got.ReloadClaudeMD)
	assert.Equal(t, false, *got.ReloadPlugins)
	assert.Equal(t, true, *got.ReloadSkills)
}

func TestAgentDefinitionJSON(t *testing.T) {
	background := false
	effortBudget := 30000
	agent := AgentDefinition{
		Name:                               "reviewer",
		Description:                        "Reviews Go changes",
		Prompt:                             "Review carefully",
		Tools:                              []string{"Read", "Grep"},
		Model:                              "claude-opus-4-5-20250929",
		DisallowedTools:                    []string{"Bash"},
		MCPServers:                         []AgentMCPServerSpec{{Name: "github"}},
		CriticalSystemReminderExperimental: "Stay focused",
		Skills:                             []string{"go"},
		InitialPrompt:                      "Start here",
		MaxTurns:                           5,
		AutoCompactWindow:                  60000,
		Background:                         &background,
		OmitClaudeMd:                       true,
		Memory:                             AgentMemoryProject,
		Effort:                             AgentEffort{Numeric: &effortBudget},
		PermissionMode:                     PermissionModeAcceptEdits,
		Observer:                           "security-reviewer",
		ObserverMessage:                    "flag unsafe patterns",
	}

	data, err := json.Marshal(agent)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))

	assert.NotContains(t, got, "Name")
	assert.NotContains(t, got, "name")
	assert.Equal(t, "Reviews Go changes", got["description"])
	assert.Equal(t, "Review carefully", got["prompt"])
	assert.Equal(t, []interface{}{"Read", "Grep"}, got["tools"])
	assert.Equal(t, "claude-opus-4-5-20250929", got["model"])
	assert.Equal(t, []interface{}{"Bash"}, got["disallowedTools"])
	assert.Equal(t, []interface{}{"github"}, got["mcpServers"])
	assert.Equal(t, "Stay focused", got["criticalSystemReminder_EXPERIMENTAL"])
	assert.Equal(t, []interface{}{"go"}, got["skills"])
	assert.Equal(t, "Start here", got["initialPrompt"])
	assert.Equal(t, float64(5), got["maxTurns"])
	assert.Equal(t, float64(60000), got["autoCompactWindow"])
	assert.Equal(t, false, got["background"])
	assert.Equal(t, true, got["omitClaudeMd"])
	assert.Equal(t, "project", got["memory"])
	assert.Equal(t, float64(30000), got["effort"])
	assert.Equal(t, "acceptEdits", got["permissionMode"])
	assert.Equal(t, "security-reviewer", got["observer"])
	assert.Equal(t, "flag unsafe patterns", got["observerMessage"])

	var decoded AgentDefinition
	require.NoError(t, json.Unmarshal(data, &decoded))
	assert.Equal(t, agent.Description, decoded.Description)
	assert.Equal(t, agent.Prompt, decoded.Prompt)
	assert.Equal(t, agent.Tools, decoded.Tools)
	assert.Equal(t, agent.Model, decoded.Model)
	assert.Equal(t, agent.DisallowedTools, decoded.DisallowedTools)
	require.Len(t, decoded.MCPServers, 1)
	assert.Equal(t, "github", decoded.MCPServers[0].Name)
	assert.Equal(t, agent.CriticalSystemReminderExperimental, decoded.CriticalSystemReminderExperimental)
	assert.Equal(t, agent.Skills, decoded.Skills)
	assert.Equal(t, agent.InitialPrompt, decoded.InitialPrompt)
	assert.Equal(t, agent.MaxTurns, decoded.MaxTurns)
	assert.Equal(t, agent.AutoCompactWindow, decoded.AutoCompactWindow)
	require.NotNil(t, decoded.Background)
	assert.Equal(t, false, *decoded.Background)
	assert.True(t, decoded.OmitClaudeMd)
	assert.Equal(t, agent.Memory, decoded.Memory)
	require.NotNil(t, decoded.Effort.Numeric)
	assert.Equal(t, effortBudget, *decoded.Effort.Numeric)
	assert.Equal(t, agent.PermissionMode, decoded.PermissionMode)
	assert.Equal(t, agent.Observer, decoded.Observer)
	assert.Equal(t, agent.ObserverMessage, decoded.ObserverMessage)
}

func TestAgentDefinitionJSONOmitUnset(t *testing.T) {
	data, err := json.Marshal(AgentDefinition{
		Description: "Reviews changes",
		Prompt:      "Review carefully",
	})
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))

	assert.Equal(t, "Reviews changes", got["description"])
	assert.Equal(t, "Review carefully", got["prompt"])
	for _, key := range []string{"memory", "effort", "maxTurns", "background", "omitClaudeMd", "observer", "observerMessage"} {
		assert.NotContains(t, got, key)
	}
}

func TestAgentMCPServerSpecJSON(t *testing.T) {
	t.Run("name", func(t *testing.T) {
		data, err := json.Marshal(AgentMCPServerSpec{Name: "github"})
		require.NoError(t, err)
		assert.JSONEq(t, `"github"`, string(data))

		var decoded AgentMCPServerSpec
		require.NoError(t, json.Unmarshal(data, &decoded))
		assert.Equal(t, "github", decoded.Name)
		assert.Nil(t, decoded.Inline)
	})

	t.Run("inline", func(t *testing.T) {
		spec := AgentMCPServerSpec{
			Inline: map[string]MCPServerConfig{
				"github": {
					Type:    "stdio",
					Command: "gh",
				},
			},
		}
		data, err := json.Marshal(spec)
		require.NoError(t, err)
		assert.JSONEq(t, `{"github":{"type":"stdio","command":"gh"}}`, string(data))

		var decoded AgentMCPServerSpec
		require.NoError(t, json.Unmarshal(data, &decoded))
		require.Contains(t, decoded.Inline, "github")
		assert.Equal(t, "stdio", decoded.Inline["github"].Type)
		assert.Equal(t, "gh", decoded.Inline["github"].Command)
		assert.Empty(t, decoded.Name)
	})

	t.Run("leading whitespace", func(t *testing.T) {
		var named AgentMCPServerSpec
		require.NoError(t, json.Unmarshal([]byte("  \n\t\"github\""), &named))
		assert.Equal(t, "github", named.Name)

		var inline AgentMCPServerSpec
		require.NoError(t, json.Unmarshal([]byte("\n {\"github\":{\"type\":\"stdio\",\"command\":\"gh\"}}"), &inline))
		require.Contains(t, inline.Inline, "github")
		assert.Equal(t, "stdio", inline.Inline["github"].Type)
	})
}

func TestAgentEffortJSON(t *testing.T) {
	t.Run("level", func(t *testing.T) {
		data, err := json.Marshal(AgentEffort{Level: EffortHigh})
		require.NoError(t, err)
		assert.JSONEq(t, `"high"`, string(data))

		var decoded AgentEffort
		require.NoError(t, json.Unmarshal(data, &decoded))
		assert.Equal(t, EffortHigh, decoded.Level)
		assert.Nil(t, decoded.Numeric)
	})

	t.Run("numeric", func(t *testing.T) {
		budget := 30000
		data, err := json.Marshal(AgentEffort{Numeric: &budget})
		require.NoError(t, err)
		assert.JSONEq(t, `30000`, string(data))

		var decoded AgentEffort
		require.NoError(t, json.Unmarshal(data, &decoded))
		require.NotNil(t, decoded.Numeric)
		assert.Equal(t, budget, *decoded.Numeric)
		assert.Empty(t, decoded.Level)
	})
}

func TestAgentMemoryScopeJSON(t *testing.T) {
	for _, tt := range []struct {
		name  string
		scope AgentMemoryScope
		want  string
	}{
		{"user", AgentMemoryUser, `"user"`},
		{"project", AgentMemoryProject, `"project"`},
		{"local", AgentMemoryLocal, `"local"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data, err := json.Marshal(tt.scope)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(data))
		})
	}
}

// TestParseMessageUserMessage tests parsing user messages.
func TestParseMessageUserMessage(t *testing.T) {
	input := `{
		"type": "user",
		"message": {
			"role": "user",
			"content": [{"type": "text", "text": "What's the weather?"}]
		},
		"session_id": "sess_123",
		"parent_tool_use_id": null
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)
	require.NotNil(t, msg)

	userMsg, ok := msg.(UserMessage)
	require.True(t, ok, "expected UserMessage")

	assert.Equal(t, "user", userMsg.MessageType())
	assert.Equal(t, "user", userMsg.Message.Role)
	require.Len(t, userMsg.Message.Content, 1)
	assert.Equal(t, "text", userMsg.Message.Content[0].Type)
	assert.Equal(t, "What's the weather?", userMsg.Message.Content[0].Text)
	assert.Equal(t, "sess_123", userMsg.SessionID)
}

func TestParseMessageUserMessageSubagentFields(t *testing.T) {
	input := `{
		"type": "user",
		"session_id": "s1",
		"message": {
			"role": "user",
			"content": [{"type": "text", "text": "Tool result"}]
		},
		"parent_tool_use_id": null,
		"subagent_type": "general-purpose",
		"task_description": "Inspect repo"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	userMsg, ok := msg.(UserMessage)
	require.True(t, ok, "expected UserMessage")

	assert.Equal(t, "general-purpose", userMsg.SubagentType)
	assert.Equal(t, "Inspect repo", userMsg.TaskDescription)
}

func TestParseMessageUserMessageSenderTaskID(t *testing.T) {
	input := `{
		"type": "user",
		"session_id": "s1",
		"message": {
			"role": "user",
			"content": [{"type": "text", "text": "from a bg subagent"}]
		},
		"parent_tool_use_id": null,
		"senderTaskId": "task_abc123"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	userMsg, ok := msg.(UserMessage)
	require.True(t, ok, "expected UserMessage")
	assert.Equal(t, "task_abc123", userMsg.SenderTaskID)
}

func TestUserMessageSubagentFieldsOmitEmpty(t *testing.T) {
	msg := UserMessage{Type: "user", SessionID: "s1"}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))

	assert.NotContains(t, got, "subagent_type")
	assert.NotContains(t, got, "task_description")
	assert.NotContains(t, got, "senderTaskId")
}

func TestUserMessageSubagentFieldsRoundTrip(t *testing.T) {
	msg := UserMessage{
		Type:            "user",
		SessionID:       "s1",
		SubagentType:    "code-reviewer",
		TaskDescription: "Review changes",
		Message: APIUserMessage{
			Role:    "user",
			Content: []UserContentBlock{{Type: "text", Text: "Tool result"}},
		},
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	parsed, err := ParseMessage(data)
	require.NoError(t, err)

	got, ok := parsed.(UserMessage)
	require.True(t, ok, "expected UserMessage")

	assert.Equal(t, msg.SubagentType, got.SubagentType)
	assert.Equal(t, msg.TaskDescription, got.TaskDescription)
}

// TestParseMessageAssistantMessage tests parsing assistant messages.
func TestParseMessageAssistantMessage(t *testing.T) {
	input := `{
		"type": "assistant",
		"message": {
			"role": "assistant",
			"content": [
				{
					"type": "text",
					"text": "The weather is sunny."
				},
				{
					"type": "thinking",
					"text": "Let me check the current conditions..."
				}
			]
		},
		"usage": {
			"input_tokens": 100,
			"output_tokens": 50,
			"total_tokens": 150,
			"cost": 0.0025
		}
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	assistantMsg, ok := msg.(AssistantMessage)
	require.True(t, ok, "expected AssistantMessage")

	assert.Equal(t, "assistant", assistantMsg.MessageType())
	assert.Equal(t, "assistant", assistantMsg.Message.Role)
	assert.Len(t, assistantMsg.Message.Content, 2)

	// Check text block
	textBlock := assistantMsg.Message.Content[0]
	assert.Equal(t, "text", textBlock.Type)
	assert.Equal(t, "The weather is sunny.", textBlock.Text)

	// Check thinking block
	thinkingBlock := assistantMsg.Message.Content[1]
	assert.Equal(t, "thinking", thinkingBlock.Type)
	assert.Equal(t, "Let me check the current conditions...", thinkingBlock.Text)

	// Check usage
	require.NotNil(t, assistantMsg.Usage)
	assert.Equal(t, 100, assistantMsg.Usage.InputTokens)
	assert.Equal(t, 50, assistantMsg.Usage.OutputTokens)
	assert.Equal(t, 150, assistantMsg.Usage.TotalTokens)
	assert.Equal(t, 0.0025, assistantMsg.Usage.Cost)
}

func TestMessageAgentID(t *testing.T) {
	msg, err := ParseMessage([]byte(`{"type":"assistant","agent_id":"a1",` +
		`"message":{"role":"assistant","content":[]},` +
		`"parent_tool_use_id":"tu","uuid":"u","session_id":"s"}`))
	require.NoError(t, err)
	assistant, ok := msg.(AssistantMessage)
	require.True(t, ok)
	assert.Equal(t, "a1", assistant.AgentID)

	msg, err = ParseMessage([]byte(`{"type":"user","agent_id":"a1",` +
		`"message":{"role":"user","content":[{"type":"text","text":"hi"}]},` +
		`"parent_tool_use_id":"tu","session_id":"s"}`))
	require.NoError(t, err)
	user, ok := msg.(UserMessage)
	require.True(t, ok)
	assert.Equal(t, "a1", user.AgentID)

	// Main-thread messages carry no agent_id and must not grow one.
	for _, v := range []interface{}{AssistantMessage{}, UserMessage{}} {
		data, err := json.Marshal(v)
		require.NoError(t, err)
		assert.NotContains(t, string(data), `"agent_id"`, "%T", v)
	}
}

func TestParseMessageAssistantMessageSubagentFields(t *testing.T) {
	input := `{
		"type": "assistant",
		"message": {
			"role": "assistant",
			"content": [
				{
					"type": "text",
					"text": "Subagent response."
				}
			]
		},
		"usage": {
			"input_tokens": 12,
			"output_tokens": 8,
			"total_tokens": 20
		},
		"request_id": "req_123",
		"resumed_from_incomplete_thinking": true,
		"aborted": true,
		"subagent_type": "general-purpose",
		"task_description": "Inspect repository state",
		"timestamp": "2026-07-20T16:07:00.000Z"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	assistantMsg, ok := msg.(AssistantMessage)
	require.True(t, ok, "expected AssistantMessage")

	assert.Equal(t, "req_123", assistantMsg.RequestID)
	assert.True(t, assistantMsg.ResumedFromIncompleteThinking)
	assert.True(t, assistantMsg.Aborted)
	assert.Equal(t, "general-purpose", assistantMsg.SubagentType)
	assert.Equal(t, "Inspect repository state", assistantMsg.TaskDescription)
	assert.Equal(t, "2026-07-20T16:07:00.000Z", assistantMsg.Timestamp)
}

func TestParseMessageAssistantMessageError(t *testing.T) {
	input := `{
		"type": "assistant",
		"message": {
			"role": "assistant",
			"content": [
				{
					"type": "text",
					"text": "Authentication failed."
				}
			]
		},
		"error": "oauth_org_not_allowed"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	assistantMsg, ok := msg.(AssistantMessage)
	require.True(t, ok, "expected AssistantMessage")

	assert.Equal(t, AssistantMessageErrorOAuthOrgNotAllowed, assistantMsg.Error)
}

func TestAssistantMessageFieldsOmitEmpty(t *testing.T) {
	msg := AssistantMessage{Type: "assistant"}
	msg.Message.Role = "assistant"

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))

	assert.NotContains(t, got, "request_id")
	assert.NotContains(t, got, "resumed_from_incomplete_thinking")
	assert.NotContains(t, got, "aborted")
	assert.NotContains(t, got, "subagent_type")
	assert.NotContains(t, got, "task_description")
	assert.NotContains(t, got, "timestamp")
	assert.NotContains(t, got, "context_usage")
}

func TestParseMessageAssistantContextUsage(t *testing.T) {
	input := `{
		"type": "assistant",
		"message": {
			"role": "assistant",
			"content": [{"type": "text", "text": "| Category | Tokens |"}]
		},
		"context_usage": {
			"model": "claude-opus-4-8",
			"total_tokens": 214000,
			"raw_max_tokens": 200000,
			"percentage": 107,
			"over_limit": {
				"tokens_over": 14000,
				"kind": "compaction_window"
			},
			"categories": [
				{"id": "messages", "name": "Messages", "tokens": 180000, "kind": "used"},
				{"name": "Free space", "tokens": 0, "kind": "free"},
				{"name": "Autocompact buffer", "tokens": 20000, "kind": "buffer"},
				{"name": "MCP tools (deferred)", "tokens": 9000, "kind": "deferred"}
			],
			"mcp_tools": [
				{"name": "mcp__linear__create_issue", "server_name": "linear", "tokens": 900}
			],
			"memory_files": [
				{"path": "/repo/CLAUDE.md", "type": "Project", "tokens": 1200}
			],
			"agents": [
				{"agent_type": "code-reviewer", "source": "projectSettings", "tokens": 800}
			],
			"skills": [
				{"name": "roasbeef-prose", "source": "plugin", "plugin_name": "openclaw-skills", "tokens": 400}
			]
		}
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	assistantMsg, ok := msg.(AssistantMessage)
	require.True(t, ok, "expected AssistantMessage")

	usage := assistantMsg.ContextUsage
	require.NotNil(t, usage)
	assert.Equal(t, "claude-opus-4-8", usage.Model)
	assert.Equal(t, 214000, usage.TotalTokens)
	assert.Equal(t, 200000, usage.RawMaxTokens)
	assert.Equal(t, float64(107), usage.Percentage)

	require.NotNil(t, usage.OverLimit)
	assert.Equal(t, 14000, usage.OverLimit.TokensOver)
	assert.Equal(t, ContextWindowCompaction, usage.OverLimit.Kind)

	require.Len(t, usage.Categories, 4)
	assert.Equal(t, "Messages", usage.Categories[0].Name)
	assert.Equal(t, 180000, usage.Categories[0].Tokens)
	assert.Equal(t, ContextUsageUsed, usage.Categories[0].Kind)
	assert.Equal(t, ContextUsageCategoryMessages, usage.Categories[0].ID)
	assert.Empty(t, usage.Categories[1].ID, "older CLIs omit id")
	assert.Equal(t, ContextUsageFree, usage.Categories[1].Kind)
	assert.Equal(t, ContextUsageBuffer, usage.Categories[2].Kind)
	assert.Equal(t, ContextUsageDeferred, usage.Categories[3].Kind)

	require.Len(t, usage.McpTools, 1)
	assert.Equal(t, "mcp__linear__create_issue", usage.McpTools[0].Name)
	assert.Equal(t, "linear", usage.McpTools[0].ServerName)
	assert.Equal(t, 900, usage.McpTools[0].Tokens)

	require.Len(t, usage.MemoryFiles, 1)
	assert.Equal(t, "/repo/CLAUDE.md", usage.MemoryFiles[0].Path)
	assert.Equal(t, "Project", usage.MemoryFiles[0].Type)

	require.Len(t, usage.Agents, 1)
	assert.Equal(t, "code-reviewer", usage.Agents[0].AgentType)
	assert.Equal(t, "projectSettings", usage.Agents[0].Source)

	require.Len(t, usage.Skills, 1)
	assert.Equal(t, "roasbeef-prose", usage.Skills[0].Name)
	assert.Equal(t, "openclaw-skills", usage.Skills[0].PluginName)
	assert.Equal(t, 400, usage.Skills[0].Tokens)
}

// Older CLIs attach no context_usage at all, and a within-limit report carries
// neither over_limit nor skills.
func TestParseMessageAssistantContextUsageOptionalFields(t *testing.T) {
	t.Run("absent", func(t *testing.T) {
		msg, err := ParseMessage([]byte(`{
			"type": "assistant",
			"message": {"role": "assistant", "content": []}
		}`))
		require.NoError(t, err)

		assistantMsg, ok := msg.(AssistantMessage)
		require.True(t, ok)
		assert.Nil(t, assistantMsg.ContextUsage)
	})

	t.Run("within limit", func(t *testing.T) {
		msg, err := ParseMessage([]byte(`{
			"type": "assistant",
			"message": {"role": "assistant", "content": []},
			"context_usage": {
				"model": "claude-sonnet-4-6",
				"total_tokens": 42000,
				"raw_max_tokens": 200000,
				"percentage": 21,
				"categories": [{"name": "Messages", "tokens": 42000, "kind": "used"}],
				"mcp_tools": [],
				"memory_files": [],
				"agents": []
			}
		}`))
		require.NoError(t, err)

		assistantMsg, ok := msg.(AssistantMessage)
		require.True(t, ok)
		require.NotNil(t, assistantMsg.ContextUsage)
		assert.Nil(t, assistantMsg.ContextUsage.OverLimit)
		assert.Empty(t, assistantMsg.ContextUsage.Skills)
	})
}

func TestAssistantContextUsageOmitEmpty(t *testing.T) {
	usage := AssistantContextUsage{Model: "claude-opus-4-8"}

	data, err := json.Marshal(usage)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))

	assert.NotContains(t, got, "over_limit")
	assert.NotContains(t, got, "skills")
}

func TestAssistantMessageErrorOmitEmpty(t *testing.T) {
	msg := AssistantMessage{Type: "assistant"}
	msg.Message.Role = "assistant"

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))

	assert.NotContains(t, got, "error")
}

func TestAssistantMessageJSONRoundTrip(t *testing.T) {
	msg := AssistantMessage{
		Type:                          "assistant",
		RequestID:                     "req_456",
		ResumedFromIncompleteThinking: true,
		Aborted:                       true,
		SubagentType:                  "code-reviewer",
		TaskDescription:               "Review assistant message fields",
		Timestamp:                     "2026-07-20T16:07:00.000Z",
	}
	msg.Message.Role = "assistant"
	msg.Message.Content = []ContentBlock{{Type: "text", Text: "Done."}}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var got AssistantMessage
	require.NoError(t, json.Unmarshal(data, &got))

	assert.Equal(t, msg.RequestID, got.RequestID)
	assert.Equal(t, msg.ResumedFromIncompleteThinking, got.ResumedFromIncompleteThinking)
	assert.Equal(t, msg.Aborted, got.Aborted)
	assert.Equal(t, msg.SubagentType, got.SubagentType)
	assert.Equal(t, msg.TaskDescription, got.TaskDescription)
	assert.Equal(t, msg.Timestamp, got.Timestamp)
}

func TestAssistantMessageErrorRoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		error AssistantMessageError
	}{
		{
			name:  "model_not_found",
			error: AssistantMessageErrorModelNotFound,
		},
		{
			name:  "overloaded",
			error: AssistantMessageErrorOverloaded,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := AssistantMessage{
				Type:  "assistant",
				Error: tt.error,
			}
			msg.Message.Role = "assistant"
			msg.Message.Content = []ContentBlock{{Type: "text", Text: "Model unavailable."}}

			data, err := json.Marshal(msg)
			require.NoError(t, err)

			var got AssistantMessage
			require.NoError(t, json.Unmarshal(data, &got))

			assert.Equal(t, msg.Error, got.Error)
		})
	}
}

// TestParseMessageToolUseBlock tests parsing tool use requests.
func TestParseMessageToolUseBlock(t *testing.T) {
	inputJSON := `{
		"type": "assistant",
		"message": {
			"role": "assistant",
			"content": [
				{
					"type": "text",
					"text": "Let me fetch the quote for AAPL."
				},
				{
					"type": "tool_use",
					"id": "toolu_123",
					"name": "fetch_quote",
					"input": {"symbol": "AAPL"}
				}
			]
		}
	}`

	msg, err := ParseMessage([]byte(inputJSON))
	require.NoError(t, err)

	assistantMsg, ok := msg.(AssistantMessage)
	require.True(t, ok)

	require.Len(t, assistantMsg.Message.Content, 2)

	// Check tool use block
	toolBlock := assistantMsg.Message.Content[1]
	assert.Equal(t, "tool_use", toolBlock.Type)
	assert.Equal(t, "toolu_123", toolBlock.ID)
	assert.Equal(t, "fetch_quote", toolBlock.Name)

	// Parse input
	var toolInput map[string]interface{}
	err = json.Unmarshal(toolBlock.Input, &toolInput)
	require.NoError(t, err)
	assert.Equal(t, "AAPL", toolInput["symbol"])
}

// TestParseMessageResultMessage tests parsing result messages.
func TestParseMessageResultMessage(t *testing.T) {
	tests := []struct {
		name           string
		input          string
		expectedStatus string
		expectedResult string
	}{
		{
			name: "success result",
			input: `{
				"type": "result",
				"status": "success",
				"result": "Query completed successfully"
			}`,
			expectedStatus: "success",
			expectedResult: "Query completed successfully",
		},
		{
			name: "error result",
			input: `{
				"type": "result",
				"status": "error",
				"result": "API key not found"
			}`,
			expectedStatus: "error",
			expectedResult: "API key not found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)

			resultMsg, ok := msg.(ResultMessage)
			require.True(t, ok)

			assert.Equal(t, "result", resultMsg.MessageType())
			assert.Equal(t, tt.expectedStatus, resultMsg.Status)
			assert.Equal(t, tt.expectedResult, resultMsg.Result)
		})
	}
}

// TestParseMessageResultPermissionDenials covers SDKPermissionDenial's
// tool_use_id (sdk.d.ts v0.3.337 L6349) and the auto_mode_unchecked marker
// (L6351), including v0.3.346's nobody_to_ask (L6513).
func TestParseMessageResultPermissionDenials(t *testing.T) {
	msg, err := ParseMessage([]byte(`{
		"type": "result",
		"subtype": "success",
		"result": "done",
		"permission_denials": [
			{"tool_name": "Bash", "tool_use_id": "toolu_1",
			 "tool_input": {"command": "rm -rf build"},
			 "auto_mode_unchecked": "no_verdict"},
			{"tool_name": "Write", "tool_use_id": "toolu_2",
			 "tool_input": {"file_path": "/etc/hosts"}},
			{"tool_name": "Edit", "tool_use_id": "toolu_3",
			 "tool_input": {}, "auto_mode_unchecked": "nobody_to_ask"}
		]
	}`))
	require.NoError(t, err)
	result, ok := msg.(ResultMessage)
	require.True(t, ok)
	require.Len(t, result.PermissionDenials, 3)

	first := result.PermissionDenials[0]
	assert.Equal(t, "Bash", first.ToolName)
	assert.Equal(t, "toolu_1", first.ToolUseID)
	assert.JSONEq(t, `{"command": "rm -rf build"}`, string(first.ToolInput))
	assert.Equal(t, AutoModeUncheckedNoVerdict, first.AutoModeUnchecked)

	second := result.PermissionDenials[1]
	assert.Equal(t, "toolu_2", second.ToolUseID)
	assert.Empty(t, second.AutoModeUnchecked)

	assert.Equal(t, AutoModeUncheckedNobodyToAsk,
		result.PermissionDenials[2].AutoModeUnchecked)
}

func TestParseMessageResultMessageOriginPeer(t *testing.T) {
	input := []byte(`{
		"type": "result",
		"status": "success",
		"subtype": "success",
		"result": "done",
		"origin": {
			"kind": "peer",
			"from": "agent-42",
			"name": "reviewer",
			"body": "please take a look",
			"fromSession": "local_abc",
			"fromMode": "bypass",
			"verifiedPeerPid": 4242
		}
	}`)

	msg, err := ParseMessage(input)
	require.NoError(t, err)

	resultMsg, ok := msg.(ResultMessage)
	require.True(t, ok)
	require.NotNil(t, resultMsg.Origin)
	assert.Equal(t, MessageOriginKindPeer, resultMsg.Origin.Kind)
	assert.Equal(t, "agent-42", resultMsg.Origin.From)
	assert.Equal(t, "reviewer", resultMsg.Origin.Name)
	assert.Equal(t, "please take a look", resultMsg.Origin.Body)
	assert.Equal(t, "local_abc", resultMsg.Origin.FromSession)
	assert.Equal(t, PeerFromModeBypass, resultMsg.Origin.FromMode)
	require.NotNil(t, resultMsg.Origin.VerifiedPeerPid)
	assert.Equal(t, 4242, *resultMsg.Origin.VerifiedPeerPid)

	// All three are omitempty; a peer origin without them stays lean on the
	// wire. An undeclared fromMode is "hold", not a default class, so it must
	// not marshal as one.
	out, err := json.Marshal(MessageOrigin{Kind: MessageOriginKindPeer, From: "a"})
	require.NoError(t, err)
	assert.NotContains(t, string(out), "fromSession")
	assert.NotContains(t, string(out), "verifiedPeerPid")
	assert.NotContains(t, string(out), "fromMode")
}

func TestParseMessageResultMessageOriginPeerFromModePrompting(t *testing.T) {
	input := []byte(`{
		"type": "result",
		"status": "success",
		"subtype": "success",
		"result": "done",
		"origin": {
			"kind": "peer",
			"from": "agent-7",
			"fromMode": "prompting"
		}
	}`)

	msg, err := ParseMessage(input)
	require.NoError(t, err)

	resultMsg, ok := msg.(ResultMessage)
	require.True(t, ok)
	require.NotNil(t, resultMsg.Origin)
	assert.Equal(t, PeerFromModePrompting, resultMsg.Origin.FromMode)
}

func TestParseMessageResultMessageOriginProjectsRelay(t *testing.T) {
	input := []byte(`{
		"type": "result",
		"status": "success",
		"subtype": "success",
		"result": "done",
		"origin": {
			"kind": "task-notification",
			"subkind": "projects-relay"
		}
	}`)

	msg, err := ParseMessage(input)
	require.NoError(t, err)

	resultMsg, ok := msg.(ResultMessage)
	require.True(t, ok)
	require.NotNil(t, resultMsg.Origin)
	assert.Equal(t, MessageOriginKindTaskNotification, resultMsg.Origin.Kind)
	assert.Equal(t, MessageOriginSubkindProjectsRelay, resultMsg.Origin.Subkind)
}

func TestParseMessageResultMessageOriginHuman(t *testing.T) {
	input := []byte(`{
		"type": "result",
		"status": "success",
		"subtype": "success",
		"result": "done",
		"origin": {
			"kind": "human"
		}
	}`)

	msg, err := ParseMessage(input)
	require.NoError(t, err)

	resultMsg, ok := msg.(ResultMessage)
	require.True(t, ok)
	require.NotNil(t, resultMsg.Origin)
	assert.Equal(t, MessageOriginKindHuman, resultMsg.Origin.Kind)
	assert.Empty(t, resultMsg.Origin.From)
	assert.Empty(t, resultMsg.Origin.Server)
	assert.Empty(t, resultMsg.Origin.Name)
}

func TestParseMessageResultMessageTTFT(t *testing.T) {
	input := []byte(`{
		"type": "result",
		"status": "success",
		"subtype": "success",
		"result": "done",
		"ttft_ms": 137
	}`)

	msg, err := ParseMessage(input)
	require.NoError(t, err)

	resultMsg, ok := msg.(ResultMessage)
	require.True(t, ok)
	assert.Equal(t, int64(137), resultMsg.TTFTMs)
}

func TestParseResultMessageTimingFields(t *testing.T) {
	input := []byte(`{
		"type": "result",
		"status": "success",
		"subtype": "success",
		"result": "done",
		"ttft_stream_ms": 42,
		"time_to_request_ms": 84,
		"time_to_request_from_spawn_ms": 126,
		"warm_spare_claimed": true,
		"time_origin_ms": 1763856000000
	}`)

	msg, err := ParseMessage(input)
	require.NoError(t, err)

	resultMsg, ok := msg.(ResultMessage)
	require.True(t, ok)
	require.NotNil(t, resultMsg.TTFTStreamMs)
	assert.Equal(t, int64(42), *resultMsg.TTFTStreamMs)
	require.NotNil(t, resultMsg.TimeToRequestMs)
	assert.Equal(t, int64(84), *resultMsg.TimeToRequestMs)
	require.NotNil(t, resultMsg.TimeToRequestFromSpawnMs)
	assert.Equal(t, int64(126), *resultMsg.TimeToRequestFromSpawnMs)
	require.NotNil(t, resultMsg.WarmSpareClaimed)
	assert.True(t, *resultMsg.WarmSpareClaimed)
	require.NotNil(t, resultMsg.TimeOriginMs)
	assert.Equal(t, int64(1763856000000), *resultMsg.TimeOriginMs)
}

func TestResultMessageTimingFieldsOmitempty(t *testing.T) {
	msg := ResultMessage{
		Type:    "result",
		Subtype: "success",
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))
	assert.NotContains(t, got, "ttft_stream_ms")
	assert.NotContains(t, got, "time_to_request_ms")
	assert.NotContains(t, got, "time_to_request_from_spawn_ms")
	assert.NotContains(t, got, "warm_spare_claimed")
	assert.NotContains(t, got, "time_origin_ms")
	assert.NotContains(t, got, "first_content_frame_ms")
	assert.NotContains(t, got, "first_stream_post_ms")
	assert.NotContains(t, got, "first_stream_post_ack_ms")
	assert.NotContains(t, got, "first_stream_post_wall_ms")
}

// TestParseResultMessageFirstFrameTimings covers the v0.3.263 first-frame
// timings. They ride the success result only, alongside RequestSentWallMs, and
// are pointers so a genuine 0ms reading stays distinguishable from a producer
// that never reported one.
func TestParseResultMessageFirstFrameTimings(t *testing.T) {
	input := []byte(`{
		"type": "result",
		"status": "success",
		"subtype": "success",
		"result": "done",
		"time_origin_ms": 1763856000000,
		"first_content_frame_ms": 0,
		"first_stream_post_ms": 91,
		"first_stream_post_ack_ms": 118,
		"first_stream_post_wall_ms": 1763856000091
	}`)

	msg, err := ParseMessage(input)
	require.NoError(t, err)

	resultMsg, ok := msg.(ResultMessage)
	require.True(t, ok)

	require.NotNil(t, resultMsg.FirstContentFrameMs)
	assert.Equal(t, int64(0), *resultMsg.FirstContentFrameMs)
	require.NotNil(t, resultMsg.FirstStreamPostMs)
	assert.Equal(t, int64(91), *resultMsg.FirstStreamPostMs)
	require.NotNil(t, resultMsg.FirstStreamPostAckMs)
	assert.Equal(t, int64(118), *resultMsg.FirstStreamPostAckMs)

	// The wall variant is an absolute epoch stamp, not an offset, so it does
	// not shrink to the same scale as the three relative readings.
	require.NotNil(t, resultMsg.FirstStreamPostWallMs)
	assert.Equal(t, int64(1763856000091), *resultMsg.FirstStreamPostWallMs)
}

// TestParseResultMessageFirstFrameTimingsAbsent pins the error-result shape:
// upstream declares these on the success variant only, and Go models both as
// one struct, so a caller must be able to tell absent from zero.
func TestParseResultMessageFirstFrameTimingsAbsent(t *testing.T) {
	input := []byte(`{
		"type": "result",
		"subtype": "error_during_execution",
		"is_error": true
	}`)

	msg, err := ParseMessage(input)
	require.NoError(t, err)

	resultMsg, ok := msg.(ResultMessage)
	require.True(t, ok)
	assert.Nil(t, resultMsg.FirstContentFrameMs)
	assert.Nil(t, resultMsg.FirstStreamPostMs)
	assert.Nil(t, resultMsg.FirstStreamPostAckMs)
	assert.Nil(t, resultMsg.FirstStreamPostWallMs)
}

func TestResultMessageTimingFieldsExplicitFalse(t *testing.T) {
	msg := ResultMessage{
		Type:             "result",
		Subtype:          "success",
		WarmSpareClaimed: boolPtr(false),
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))
	assert.Contains(t, got, "warm_spare_claimed")
	assert.Equal(t, false, got["warm_spare_claimed"])

	var decoded ResultMessage
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.NotNil(t, decoded.WarmSpareClaimed)
	assert.False(t, *decoded.WarmSpareClaimed)
}

func TestResultMessageTimingFieldsRoundTrip(t *testing.T) {
	msg := ResultMessage{
		Type:                     "result",
		Status:                   "success",
		Subtype:                  "success",
		Result:                   "done",
		TTFTStreamMs:             int64Ptr(7),
		TimeToRequestMs:          int64Ptr(11),
		TimeToRequestFromSpawnMs: int64Ptr(13),
		WarmSpareClaimed:         boolPtr(true),
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var decoded ResultMessage
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.NotNil(t, decoded.TTFTStreamMs)
	assert.Equal(t, int64(7), *decoded.TTFTStreamMs)
	require.NotNil(t, decoded.TimeToRequestMs)
	assert.Equal(t, int64(11), *decoded.TimeToRequestMs)
	require.NotNil(t, decoded.TimeToRequestFromSpawnMs)
	assert.Equal(t, int64(13), *decoded.TimeToRequestFromSpawnMs)
	require.NotNil(t, decoded.WarmSpareClaimed)
	assert.True(t, *decoded.WarmSpareClaimed)
}

// TestParseMessageStreamEvent tests parsing stream events.
func TestParseMessageStreamEvent(t *testing.T) {
	input := `{
		"type": "stream_event",
		"event": "delta",
		"delta": "The ",
		"timestamp": "2025-10-22T10:30:00Z"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	streamEvent, ok := msg.(StreamEvent)
	require.True(t, ok)

	assert.Equal(t, "stream_event", streamEvent.MessageType())
	assert.Equal(t, "delta", streamEvent.Event)
	assert.Equal(t, "The ", streamEvent.Delta)
	assert.False(t, streamEvent.Timestamp.IsZero())
}

// TestParseMessagePartialAssistantParentToolUseID exercises the
// parent_tool_use_id wire-shape contract on PartialAssistantMessage:
// the key is always present (string or null), never omitted.
func TestParseMessagePartialAssistantParentToolUseID(t *testing.T) {
	t.Run("parses string value", func(t *testing.T) {
		input := `{
			"type": "stream_event",
			"event": {"type":"text_delta","delta":"hi"},
			"parent_tool_use_id": "toolu_parent",
			"uuid": "550e8400-e29b-41d4-a716-446655440301",
			"session_id": "sess_partial_001"
		}`

		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)

		partial, ok := msg.(PartialAssistantMessage)
		require.True(t, ok)
		require.NotNil(t, partial.ParentToolUseID)
		assert.Equal(t, "toolu_parent", *partial.ParentToolUseID)
	})

	t.Run("parses null value", func(t *testing.T) {
		input := `{
			"type": "stream_event",
			"event": {"type":"text_delta","delta":"hi"},
			"parent_tool_use_id": null,
			"uuid": "550e8400-e29b-41d4-a716-446655440302",
			"session_id": "sess_partial_002"
		}`

		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)

		partial, ok := msg.(PartialAssistantMessage)
		require.True(t, ok)
		assert.Nil(t, partial.ParentToolUseID)
	})

	t.Run("nil marshals as explicit null (not omitted)", func(t *testing.T) {
		in := PartialAssistantMessage{
			Type:            "stream_event",
			Event:           json.RawMessage(`{"type":"text_delta","delta":"hi"}`),
			ParentToolUseID: nil,
			UUID:            "550e8400-e29b-41d4-a716-446655440303",
			SessionID:       "sess_partial_003",
		}

		data, err := json.Marshal(in)
		require.NoError(t, err)

		assert.Contains(t, string(data), `"parent_tool_use_id":null`)
	})

	t.Run("string round-trip", func(t *testing.T) {
		parent := "toolu_parent_roundtrip"
		in := PartialAssistantMessage{
			Type:            "stream_event",
			Event:           json.RawMessage(`{"type":"text_delta","delta":"hi"}`),
			ParentToolUseID: &parent,
			UUID:            "550e8400-e29b-41d4-a716-446655440304",
			SessionID:       "sess_partial_004",
		}

		data, err := json.Marshal(in)
		require.NoError(t, err)

		parsed, err := ParseMessage(data)
		require.NoError(t, err)

		out, ok := parsed.(PartialAssistantMessage)
		require.True(t, ok)
		require.NotNil(t, out.ParentToolUseID)
		assert.Equal(t, parent, *out.ParentToolUseID)
	})
}

// TestParseMessageTodoUpdate tests parsing todo updates.
func TestParseMessageTodoUpdate(t *testing.T) {
	input := `{
		"type": "todo_update",
		"items": [
			{
				"content": "Run tests",
				"activeForm": "Running tests",
				"status": "in_progress"
			},
			{
				"content": "Build project",
				"activeForm": "Building project",
				"status": "pending"
			},
			{
				"content": "Deploy to staging",
				"activeForm": "Deploying to staging",
				"status": "completed"
			}
		]
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	todoMsg, ok := msg.(TodoUpdateMessage)
	require.True(t, ok)

	assert.Equal(t, "todo_update", todoMsg.MessageType())
	assert.Len(t, todoMsg.Items, 3)

	// Check in_progress item
	item0 := todoMsg.Items[0]
	assert.Equal(t, "Run tests", item0.Content)
	assert.Equal(t, "Running tests", item0.ActiveForm)
	assert.Equal(t, TodoStatusInProgress, item0.Status)

	// Check pending item
	item1 := todoMsg.Items[1]
	assert.Equal(t, TodoStatusPending, item1.Status)

	// Check completed item
	item2 := todoMsg.Items[2]
	assert.Equal(t, TodoStatusCompleted, item2.Status)
}

// TestParseMessageSubagentResult tests parsing subagent results.
func TestParseMessageSubagentResult(t *testing.T) {
	input := `{
		"type": "subagent_result",
		"agent_name": "research",
		"status": "success",
		"result": "Analysis complete: AAPL shows strong fundamentals"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	subagentMsg, ok := msg.(SubagentResultMessage)
	require.True(t, ok)

	assert.Equal(t, "subagent_result", subagentMsg.MessageType())
	assert.Equal(t, "research", subagentMsg.AgentName)
	assert.Equal(t, "success", subagentMsg.Status)
	assert.Contains(t, subagentMsg.Result, "strong fundamentals")
}

func int64Ptr(v int64) *int64       { return &v }
func float64Ptr(v float64) *float64 { return &v }
func boolPtr(v bool) *bool          { return &v }

func terminalReasonPtr(v TerminalReason) *TerminalReason { return &v }
func fastModeStatePtr(v FastModeState) *FastModeState    { return &v }
func userMessagePriorityPtr(v UserMessagePriority) *UserMessagePriority {
	return &v
}

func rateLimitTypePtr(v RateLimitType) *RateLimitType       { return &v }
func rateLimitStatusPtr(v RateLimitStatus) *RateLimitStatus { return &v }
func rateLimitOverageDisabledReasonPtr(v RateLimitOverageDisabledReason) *RateLimitOverageDisabledReason {
	return &v
}

func TestToolUseSummaryMessageRoundTripAndParse(t *testing.T) {
	msg := ToolUseSummaryMessage{
		Type:                "tool_use_summary",
		Summary:             "Read and Edit completed",
		PrecedingToolUseIDs: []string{"toolu_read", "toolu_edit"},
		UUID:                "550e8400-e29b-41d4-a716-446655440030",
		SessionID:           "sess_top_123",
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"type": "tool_use_summary",
		"summary": "Read and Edit completed",
		"preceding_tool_use_ids": ["toolu_read", "toolu_edit"],
		"uuid": "550e8400-e29b-41d4-a716-446655440030",
		"session_id": "sess_top_123"
	}`, string(data))

	parsed, err := ParseMessage(data)
	require.NoError(t, err)
	summaryMsg, ok := parsed.(ToolUseSummaryMessage)
	require.True(t, ok, "expected ToolUseSummaryMessage")
	assert.Equal(t, msg, summaryMsg)
}

func TestPromptSuggestionMessageRoundTripAndParse(t *testing.T) {
	msg := PromptSuggestionMessage{
		Type:       "prompt_suggestion",
		Suggestion: "Run the test suite",
		UUID:       "550e8400-e29b-41d4-a716-446655440031",
		SessionID:  "sess_top_123",
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"type": "prompt_suggestion",
		"suggestion": "Run the test suite",
		"uuid": "550e8400-e29b-41d4-a716-446655440031",
		"session_id": "sess_top_123"
	}`, string(data))

	parsed, err := ParseMessage(data)
	require.NoError(t, err)
	suggestionMsg, ok := parsed.(PromptSuggestionMessage)
	require.True(t, ok, "expected PromptSuggestionMessage")
	assert.Equal(t, msg, suggestionMsg)
}

func TestRateLimitEventMessageRoundTripAndParse(t *testing.T) {
	t.Run("minimal", func(t *testing.T) {
		msg := RateLimitEventMessage{
			Type: "rate_limit_event",
			RateLimitInfo: RateLimitInfo{
				Status: RateLimitStatusAllowed,
			},
			UUID:      "550e8400-e29b-41d4-a716-446655440032",
			SessionID: "sess_top_123",
		}

		data, err := json.Marshal(msg)
		require.NoError(t, err)
		assert.JSONEq(t, `{
			"type": "rate_limit_event",
			"rate_limit_info": {
				"status": "allowed"
			},
			"uuid": "550e8400-e29b-41d4-a716-446655440032",
			"session_id": "sess_top_123"
		}`, string(data))

		var got map[string]interface{}
		require.NoError(t, json.Unmarshal(data, &got))
		info, ok := got["rate_limit_info"].(map[string]interface{})
		require.True(t, ok)
		for _, key := range []string{
			"resetsAt",
			"rateLimitType",
			"utilization",
			"overageStatus",
			"overageResetsAt",
			"overageDisabledReason",
			"isUsingOverage",
			"overageInUse",
			"surpassedThreshold",
			"overageEnabled",
			"limitScope",
		} {
			assert.NotContains(t, info, key)
		}

		parsed, err := ParseMessage(data)
		require.NoError(t, err)
		rateLimitMsg, ok := parsed.(RateLimitEventMessage)
		require.True(t, ok, "expected RateLimitEventMessage")
		assert.Equal(t, msg, rateLimitMsg)
	})

	t.Run("populated", func(t *testing.T) {
		msg := RateLimitEventMessage{
			Type: "rate_limit_event",
			RateLimitInfo: RateLimitInfo{
				Status:                RateLimitStatusAllowedWarning,
				ResetsAt:              int64Ptr(1763856000),
				RateLimitType:         rateLimitTypePtr(RateLimitTypeSevenDaySonnet),
				Utilization:           float64Ptr(0.87),
				OverageStatus:         rateLimitStatusPtr(RateLimitStatusRejected),
				OverageResetsAt:       int64Ptr(1763942400),
				OverageDisabledReason: rateLimitOverageDisabledReasonPtr(RateLimitOverageDisabledReasonOutOfCredits),
				IsUsingOverage:        boolPtr(true),
				OverageInUse:          boolPtr(true),
				OverageEnabled:        boolPtr(true),
				SurpassedThreshold:    float64Ptr(0.8),
			},
			UUID:      "550e8400-e29b-41d4-a716-446655440033",
			SessionID: "sess_top_123",
		}

		data, err := json.Marshal(msg)
		require.NoError(t, err)
		assert.JSONEq(t, `{
			"type": "rate_limit_event",
			"rate_limit_info": {
				"status": "allowed_warning",
				"resetsAt": 1763856000,
				"rateLimitType": "seven_day_sonnet",
				"utilization": 0.87,
				"overageStatus": "rejected",
				"overageResetsAt": 1763942400,
				"overageDisabledReason": "out_of_credits",
				"isUsingOverage": true,
				"overageInUse": true,
				"overageEnabled": true,
				"surpassedThreshold": 0.8
			},
			"uuid": "550e8400-e29b-41d4-a716-446655440033",
			"session_id": "sess_top_123"
		}`, string(data))

		parsed, err := ParseMessage(data)
		require.NoError(t, err)
		rateLimitMsg, ok := parsed.(RateLimitEventMessage)
		require.True(t, ok, "expected RateLimitEventMessage")
		assert.Equal(t, msg, rateLimitMsg)
	})

	t.Run("unknown enum values parse", func(t *testing.T) {
		input := []byte(`{
			"type": "rate_limit_event",
			"rate_limit_info": {
				"status": "future_status",
				"rateLimitType": "future_limit",
				"overageStatus": "future_overage_status",
				"overageDisabledReason": "future_reason"
			},
			"uuid": "550e8400-e29b-41d4-a716-446655440034",
			"session_id": "sess_top_123"
		}`)

		parsed, err := ParseMessage(input)
		require.NoError(t, err)
		rateLimitMsg, ok := parsed.(RateLimitEventMessage)
		require.True(t, ok, "expected RateLimitEventMessage")
		assert.Equal(t, RateLimitStatus("future_status"), rateLimitMsg.RateLimitInfo.Status)
		require.NotNil(t, rateLimitMsg.RateLimitInfo.RateLimitType)
		assert.Equal(t, RateLimitType("future_limit"), *rateLimitMsg.RateLimitInfo.RateLimitType)
		require.NotNil(t, rateLimitMsg.RateLimitInfo.OverageStatus)
		assert.Equal(t, RateLimitStatus("future_overage_status"), *rateLimitMsg.RateLimitInfo.OverageStatus)
		require.NotNil(t, rateLimitMsg.RateLimitInfo.OverageDisabledReason)
		assert.Equal(t, RateLimitOverageDisabledReason("future_reason"), *rateLimitMsg.RateLimitInfo.OverageDisabledReason)
	})

	t.Run("credit fields round-trip", func(t *testing.T) {
		msg := RateLimitEventMessage{
			Type: "rate_limit_event",
			RateLimitInfo: RateLimitInfo{
				Status:                          RateLimitStatusRejected,
				ErrorCode:                       RateLimitErrorCodeCreditsRequired,
				CanUserPurchaseCredits:          boolPtr(true),
				HasChargeableSavedPaymentMethod: boolPtr(false),
			},
			UUID:      "550e8400-e29b-41d4-a716-446655440036",
			SessionID: "sess_top_123",
		}

		data, err := json.Marshal(msg)
		require.NoError(t, err)

		var got map[string]interface{}
		require.NoError(t, json.Unmarshal(data, &got))
		info := got["rate_limit_info"].(map[string]interface{})
		assert.Equal(t, "credits_required", info["errorCode"])
		assert.Equal(t, true, info["canUserPurchaseCredits"])
		assert.Equal(t, false, info["hasChargeableSavedPaymentMethod"])

		parsed, err := ParseMessage(data)
		require.NoError(t, err)
		rateLimitMsg, ok := parsed.(RateLimitEventMessage)
		require.True(t, ok, "expected RateLimitEventMessage")
		assert.Equal(t, msg, rateLimitMsg)
	})

	t.Run("credit fields omitted when unset", func(t *testing.T) {
		data, err := json.Marshal(RateLimitInfo{Status: RateLimitStatusAllowed})
		require.NoError(t, err)

		var got map[string]interface{}
		require.NoError(t, json.Unmarshal(data, &got))
		assert.NotContains(t, got, "errorCode")
		assert.NotContains(t, got, "canUserPurchaseCredits")
		assert.NotContains(t, got, "hasChargeableSavedPaymentMethod")
	})
}

func TestToolProgressMessageTaskIDRoundTrip(t *testing.T) {
	t.Run("with task id", func(t *testing.T) {
		parentID := "toolu_parent"
		msg := ToolProgressMessage{
			Type:               "tool_progress",
			ToolUseID:          "toolu_child",
			ToolName:           "Bash",
			ParentToolUseID:    &parentID,
			ElapsedTimeSeconds: 1.25,
			TaskID:             stringPtr("task_123"),
			UUID:               "550e8400-e29b-41d4-a716-446655440035",
			SessionID:          "sess_top_123",
		}

		data, err := json.Marshal(msg)
		require.NoError(t, err)
		assert.JSONEq(t, `{
			"type": "tool_progress",
			"tool_use_id": "toolu_child",
			"tool_name": "Bash",
			"parent_tool_use_id": "toolu_parent",
			"elapsed_time_seconds": 1.25,
			"task_id": "task_123",
			"uuid": "550e8400-e29b-41d4-a716-446655440035",
			"session_id": "sess_top_123"
		}`, string(data))

		parsed, err := ParseMessage(data)
		require.NoError(t, err)
		progressMsg, ok := parsed.(ToolProgressMessage)
		require.True(t, ok, "expected ToolProgressMessage")
		require.NotNil(t, progressMsg.TaskID)
		assert.Equal(t, "task_123", *progressMsg.TaskID)
	})

	t.Run("without task id", func(t *testing.T) {
		msg := ToolProgressMessage{
			Type:               "tool_progress",
			ToolUseID:          "toolu_child",
			ToolName:           "Bash",
			ElapsedTimeSeconds: 1.25,
			UUID:               "550e8400-e29b-41d4-a716-446655440036",
			SessionID:          "sess_top_123",
		}

		data, err := json.Marshal(msg)
		require.NoError(t, err)

		var got map[string]interface{}
		require.NoError(t, json.Unmarshal(data, &got))
		assert.NotContains(t, got, "task_id")

		parsed, err := ParseMessage(data)
		require.NoError(t, err)
		progressMsg, ok := parsed.(ToolProgressMessage)
		require.True(t, ok, "expected ToolProgressMessage")
		assert.Nil(t, progressMsg.TaskID)
	})
}

func TestToolProgressMessageSubagentFieldsRoundTrip(t *testing.T) {
	t.Run("with retry", func(t *testing.T) {
		input := `{
			"type": "tool_progress",
			"tool_use_id": "toolu_child",
			"tool_name": "Task",
			"parent_tool_use_id": null,
			"elapsed_time_seconds": 2.5,
			"heartbeat": true,
			"subagent_type": "code-reviewer",
			"subagent_retry": {
				"agent_id": "agent_7",
				"attempt": 2,
				"max_retries": 3,
				"retry_delay_ms": 500,
				"error_status": 529,
				"error_category": "overloaded"
			},
			"uuid": "550e8400-e29b-41d4-a716-446655440037",
			"session_id": "sess_top_123"
		}`

		parsed, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		progressMsg, ok := parsed.(ToolProgressMessage)
		require.True(t, ok, "expected ToolProgressMessage")
		assert.True(t, progressMsg.Heartbeat)
		assert.Equal(t, "code-reviewer", progressMsg.SubagentType)
		require.NotNil(t, progressMsg.SubagentRetry)
		assert.Equal(t, "agent_7", progressMsg.SubagentRetry.AgentID)
		assert.Equal(t, 2, progressMsg.SubagentRetry.Attempt)
		assert.Equal(t, 3, progressMsg.SubagentRetry.MaxRetries)
		assert.Equal(t, 500, progressMsg.SubagentRetry.RetryDelayMs)
		require.NotNil(t, progressMsg.SubagentRetry.ErrorStatus)
		assert.Equal(t, 529, *progressMsg.SubagentRetry.ErrorStatus)
		assert.Equal(t, "overloaded", progressMsg.SubagentRetry.ErrorCategory)
	})

	t.Run("connection error has null error_status", func(t *testing.T) {
		input := `{
			"type": "tool_progress",
			"tool_use_id": "toolu_child",
			"tool_name": "Task",
			"parent_tool_use_id": null,
			"elapsed_time_seconds": 2.5,
			"subagent_retry": {
				"agent_id": "agent_7",
				"attempt": 1,
				"max_retries": 3,
				"retry_delay_ms": 500,
				"error_status": null,
				"error_category": "connection"
			},
			"uuid": "550e8400-e29b-41d4-a716-446655440038",
			"session_id": "sess_top_123"
		}`

		parsed, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		progressMsg, ok := parsed.(ToolProgressMessage)
		require.True(t, ok, "expected ToolProgressMessage")
		require.NotNil(t, progressMsg.SubagentRetry)
		assert.Nil(t, progressMsg.SubagentRetry.ErrorStatus)
		assert.Equal(t, "connection", progressMsg.SubagentRetry.ErrorCategory)
	})

	t.Run("subagent fields omitted", func(t *testing.T) {
		msg := ToolProgressMessage{
			Type:               "tool_progress",
			ToolUseID:          "toolu_child",
			ToolName:           "Bash",
			ElapsedTimeSeconds: 1.0,
			UUID:               "550e8400-e29b-41d4-a716-446655440039",
			SessionID:          "sess_top_123",
		}

		data, err := json.Marshal(msg)
		require.NoError(t, err)

		var got map[string]interface{}
		require.NoError(t, json.Unmarshal(data, &got))
		assert.NotContains(t, got, "heartbeat")
		assert.NotContains(t, got, "subagent_type")
		assert.NotContains(t, got, "subagent_retry")
	})
}

func TestResultMessageFieldAdditionsRoundTrip(t *testing.T) {
	stopReason := "stop_sequence"
	msg := ResultMessage{
		Type:              "result",
		Status:            "success",
		Subtype:           "success",
		UUID:              "550e8400-e29b-41d4-a716-446655440040",
		SessionID:         "sess_result_123",
		Result:            "done",
		StructuredOutput:  map[string]interface{}{"ok": true},
		StopReason:        &stopReason,
		TerminalReason:    terminalReasonPtr(TerminalReasonHookStopped),
		FastModeState:     fastModeStatePtr(FastModeStateCooldown),
		UserMessageUUID:   "550e8400-e29b-41d4-a716-446655440099",
		RequestSentWallMs: int64Ptr(1753632000000),
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var decoded ResultMessage
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.NotNil(t, decoded.StopReason)
	assert.Equal(t, stopReason, *decoded.StopReason)
	require.NotNil(t, decoded.TerminalReason)
	assert.Equal(t, TerminalReasonHookStopped, *decoded.TerminalReason)
	require.NotNil(t, decoded.FastModeState)
	assert.Equal(t, FastModeStateCooldown, *decoded.FastModeState)
	assert.Equal(t, "550e8400-e29b-41d4-a716-446655440099", decoded.UserMessageUUID)
	require.NotNil(t, decoded.RequestSentWallMs)
	assert.Equal(t, int64(1753632000000), *decoded.RequestSentWallMs)

	// Both are omitempty; a result without them stays lean on the wire.
	out, err := json.Marshal(ResultMessage{Type: "result", SessionID: "s"})
	require.NoError(t, err)
	assert.NotContains(t, string(out), "user_message_uuid")
	assert.NotContains(t, string(out), "request_sent_wall_ms")
}

func TestFastModeDisabledReasonRoundTrip(t *testing.T) {
	t.Run("result", func(t *testing.T) {
		var decoded ResultMessage
		require.NoError(t, json.Unmarshal([]byte(`{
			"type": "result",
			"subtype": "success",
			"session_id": "sess_1",
			"fast_mode_state": "off",
			"fast_mode_disabled_reason": "model_not_allowed"
		}`), &decoded))
		require.NotNil(t, decoded.FastModeDisabledReason)
		assert.Equal(t, FastModeDisabledReasonModelNotAllowed, *decoded.FastModeDisabledReason)
	})

	t.Run("system", func(t *testing.T) {
		var decoded SystemMessage
		require.NoError(t, json.Unmarshal([]byte(`{
			"type": "system",
			"subtype": "init",
			"session_id": "sess_1",
			"fast_mode_state": "off",
			"fast_mode_disabled_reason": "sdk_opt_in_required"
		}`), &decoded))
		require.NotNil(t, decoded.FastModeDisabledReason)
		assert.Equal(t, FastModeDisabledReasonSDKOptInRequired, *decoded.FastModeDisabledReason)
	})

	t.Run("initialize", func(t *testing.T) {
		var decoded SDKControlInitializeResponse
		require.NoError(t, json.Unmarshal([]byte(`{
			"commands": [], "agents": [], "output_style": "", "available_output_styles": [],
			"models": [], "account": {}, "fast_mode_state": "off",
			"fast_mode_disabled_reason": "extra_usage_disabled"
		}`), &decoded))
		assert.Equal(t, FastModeDisabledReasonExtraUsageDisabled, decoded.FastModeDisabledReason)
	})

	t.Run("absent", func(t *testing.T) {
		var decoded ResultMessage
		require.NoError(t, json.Unmarshal([]byte(`{"type":"result","subtype":"success","session_id":"s"}`), &decoded))
		assert.Nil(t, decoded.FastModeDisabledReason)

		out, err := json.Marshal(ResultMessage{Type: "result", SessionID: "s"})
		require.NoError(t, err)
		assert.NotContains(t, string(out), "fast_mode_disabled_reason")
	})
}

func TestResultMessageStopReasonNullRoundTrip(t *testing.T) {
	msg := ResultMessage{
		Type:       "result",
		Status:     "error",
		Subtype:    "error_during_execution",
		SessionID:  "sess_result_123",
		StopReason: nil,
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var got map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &got))
	assert.JSONEq(t, `null`, string(got["stop_reason"]))

	var decoded ResultMessage
	require.NoError(t, json.Unmarshal(data, &decoded))
	assert.Nil(t, decoded.StopReason)
}

func TestResultMessageOriginTTFTOmitEmpty(t *testing.T) {
	msg := ResultMessage{
		Type:    "result",
		Subtype: "success",
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))
	assert.NotContains(t, got, "origin")
	assert.NotContains(t, got, "ttft_ms")
}

func TestResultMessageOriginRoundTrip(t *testing.T) {
	msg := ResultMessage{
		Type:    "result",
		Subtype: "success",
		Origin: &MessageOrigin{
			Kind:   MessageOriginKindChannel,
			Server: "gateway-prod",
		},
		TTFTMs: 250,
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var decoded ResultMessage
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.NotNil(t, decoded.Origin)
	assert.Equal(t, MessageOriginKindChannel, decoded.Origin.Kind)
	assert.Equal(t, "gateway-prod", decoded.Origin.Server)
	assert.Equal(t, int64(250), decoded.TTFTMs)
}

func TestMessageOriginAutoContinuationRoundTrip(t *testing.T) {
	msg := ResultMessage{
		Type:    "result",
		Subtype: "success",
		Origin:  &MessageOrigin{Kind: MessageOriginKindAutoContinuation},
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &raw))
	origin, ok := raw["origin"].(map[string]interface{})
	require.True(t, ok, "origin must marshal to an object")
	assert.Equal(t, "auto-continuation", origin["kind"])
	assert.NotContains(t, origin, "server")
	assert.NotContains(t, origin, "from")
	assert.NotContains(t, origin, "name")

	var decoded ResultMessage
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.NotNil(t, decoded.Origin)
	assert.Equal(t, MessageOriginKindAutoContinuation, decoded.Origin.Kind)
	assert.Empty(t, decoded.Origin.Server)
	assert.Empty(t, decoded.Origin.From)
	assert.Empty(t, decoded.Origin.Name)
}

func TestMessageOriginObserverRoundTrip(t *testing.T) {
	msg := ResultMessage{
		Type:    "result",
		Subtype: "success",
		Origin: &MessageOrigin{
			Kind:         MessageOriginKindObserver,
			From:         "security-reviewer",
			SenderTaskID: "task-abc123",
		},
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &raw))
	origin, ok := raw["origin"].(map[string]interface{})
	require.True(t, ok, "origin must marshal to an object")
	assert.Equal(t, "observer", origin["kind"])
	assert.Equal(t, "security-reviewer", origin["from"])
	assert.Equal(t, "task-abc123", origin["senderTaskId"])

	var decoded ResultMessage
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.NotNil(t, decoded.Origin)
	assert.Equal(t, MessageOriginKindObserver, decoded.Origin.Kind)
	assert.Equal(t, "security-reviewer", decoded.Origin.From)
	assert.Equal(t, "task-abc123", decoded.Origin.SenderTaskID)
}

func TestMessageOriginScheduledTriggerRoundTrip(t *testing.T) {
	msg := ResultMessage{
		Type:    "result",
		Subtype: "success",
		Origin: &MessageOrigin{
			Kind:    MessageOriginKindTaskNotification,
			Subkind: MessageOriginSubkindScheduledTrigger,
		},
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &raw))
	origin, ok := raw["origin"].(map[string]interface{})
	require.True(t, ok, "origin must marshal to an object")
	assert.Equal(t, "task-notification", origin["kind"])
	assert.Equal(t, "scheduled-trigger", origin["subkind"])

	var decoded ResultMessage
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.NotNil(t, decoded.Origin)
	assert.Equal(t, MessageOriginKindTaskNotification, decoded.Origin.Kind)
	assert.Equal(t, MessageOriginSubkindScheduledTrigger, decoded.Origin.Subkind)
}

// A plain task-notification origin (no scheduled prompt) must omit subkind.
func TestMessageOriginTaskNotificationSubkindOmitEmpty(t *testing.T) {
	msg := ResultMessage{
		Type:    "result",
		Subtype: "success",
		Origin:  &MessageOrigin{Kind: MessageOriginKindTaskNotification},
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &raw))
	origin, ok := raw["origin"].(map[string]interface{})
	require.True(t, ok, "origin must marshal to an object")
	assert.NotContains(t, origin, "subkind")
}

func TestMessageOriginObserverActivityRoundTrip(t *testing.T) {
	msg := ResultMessage{
		Type:    "result",
		Subtype: "success",
		Origin:  &MessageOrigin{Kind: MessageOriginKindObserverActivity},
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &raw))
	origin, ok := raw["origin"].(map[string]interface{})
	require.True(t, ok, "origin must marshal to an object")
	assert.Equal(t, "observer-activity", origin["kind"])
	assert.NotContains(t, origin, "senderTaskId")

	var decoded ResultMessage
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.NotNil(t, decoded.Origin)
	assert.Equal(t, MessageOriginKindObserverActivity, decoded.Origin.Kind)
	assert.Empty(t, decoded.Origin.SenderTaskID)
}

func TestMessageOriginPeerSendMessageRoundTrip(t *testing.T) {
	msg := ResultMessage{
		Type:    "result",
		Subtype: "success",
		Origin: &MessageOrigin{
			Kind:    MessageOriginKindTaskNotification,
			Subkind: MessageOriginSubkindPeerSendMessage,
		},
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &raw))
	origin, ok := raw["origin"].(map[string]interface{})
	require.True(t, ok, "origin must marshal to an object")
	assert.Equal(t, "task-notification", origin["kind"])
	assert.Equal(t, "peer-send-message", origin["subkind"])

	var decoded ResultMessage
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.NotNil(t, decoded.Origin)
	assert.Equal(t, MessageOriginKindTaskNotification, decoded.Origin.Kind)
	assert.Equal(t, MessageOriginSubkindPeerSendMessage, decoded.Origin.Subkind)
}

func TestMessageOriginUnclassifiedRoundTrip(t *testing.T) {
	msg := ResultMessage{
		Type:    "result",
		Subtype: "success",
		Origin:  &MessageOrigin{Kind: MessageOriginKindUnclassified},
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &raw))
	origin, ok := raw["origin"].(map[string]interface{})
	require.True(t, ok, "origin must marshal to an object")
	assert.Equal(t, "unclassified", origin["kind"])
	assert.NotContains(t, origin, "from")
	assert.NotContains(t, origin, "subkind")

	var decoded ResultMessage
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.NotNil(t, decoded.Origin)
	assert.Equal(t, MessageOriginKindUnclassified, decoded.Origin.Kind)
}

func TestResultMessageFieldAdditionsBackwardCompat(t *testing.T) {
	input := []byte(`{
		"type": "result",
		"status": "success",
		"subtype": "success",
		"session_id": "sess_result_123",
		"result": "done"
	}`)

	var decoded ResultMessage
	require.NoError(t, json.Unmarshal(input, &decoded))
	assert.Nil(t, decoded.StopReason)
	assert.Nil(t, decoded.TerminalReason)
	assert.Nil(t, decoded.FastModeState)
}

func TestSystemMessageFieldAdditionsRoundTrip(t *testing.T) {
	msg := SystemMessage{
		Type:              "system",
		Subtype:           "init",
		UUID:              "550e8400-e29b-41d4-a716-446655440041",
		SessionID:         "sess_system_123",
		APIKeySource:      "env",
		Cwd:               "/workspace/project",
		Tools:             []string{"Read", "Edit"},
		MCPServers:        []MCPServerInfo{{Name: "github", Status: "connected"}},
		Model:             "claude-opus-4-5-20250929",
		PermissionMode:    PermissionModeAcceptEdits,
		SlashCommands:     []string{"/help"},
		OutputStyle:       "default",
		ClaudeCodeVersion: "2.0.0",
		Skills:            []string{"go", "review"},
		Plugins:           []SystemPlugin{{Name: "github", Path: "/plugins/github"}},
		Agents:            []string{"reviewer"},
		Betas:             []string{"beta-flag"},
		FastModeState:     fastModeStatePtr(FastModeStateOn),
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var decoded SystemMessage
	require.NoError(t, json.Unmarshal(data, &decoded))
	assert.Equal(t, msg, decoded)
}

func TestSystemMessageMinimalModernPayload(t *testing.T) {
	msg := SystemMessage{
		Type:              "system",
		Subtype:           "init",
		UUID:              "550e8400-e29b-41d4-a716-446655440042",
		SessionID:         "sess_system_123",
		APIKeySource:      "env",
		Cwd:               "/workspace/project",
		Tools:             []string{},
		MCPServers:        []MCPServerInfo{},
		Model:             "claude-sonnet-4-5-20250929",
		PermissionMode:    PermissionModeDefault,
		SlashCommands:     []string{},
		OutputStyle:       "default",
		ClaudeCodeVersion: "2.0.0",
		Skills:            []string{},
		Plugins:           []SystemPlugin{},
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))
	assert.Contains(t, got, "claude_code_version")
	assert.Contains(t, got, "skills")
	assert.Contains(t, got, "plugins")
	for _, key := range []string{"agents", "betas", "fast_mode_state"} {
		assert.NotContains(t, got, key)
	}

	var decoded SystemMessage
	require.NoError(t, json.Unmarshal(data, &decoded))
	assert.Nil(t, decoded.FastModeState)
	assert.Nil(t, decoded.Agents)
	assert.Nil(t, decoded.Betas)
}

func TestSystemMessageFieldAdditionsBackwardCompat(t *testing.T) {
	input := []byte(`{
		"type": "system",
		"subtype": "init",
		"uuid": "550e8400-e29b-41d4-a716-446655440043",
		"session_id": "sess_system_123",
		"apiKeySource": "env",
		"cwd": "/workspace/project",
		"tools": ["Read"],
		"mcp_servers": [],
		"model": "claude-sonnet-4-5-20250929",
		"permissionMode": "default",
		"slash_commands": [],
		"output_style": "default"
	}`)

	var decoded SystemMessage
	require.NoError(t, json.Unmarshal(input, &decoded))
	assert.Empty(t, decoded.ClaudeCodeVersion)
	assert.Nil(t, decoded.Skills)
	assert.Nil(t, decoded.Plugins)
	assert.Nil(t, decoded.Agents)
	assert.Nil(t, decoded.Betas)
	assert.Nil(t, decoded.FastModeState)
}

func TestModelUsageMaxOutputTokensRoundTrip(t *testing.T) {
	usage := ModelUsage{
		InputTokens:              10,
		OutputTokens:             20,
		CacheReadInputTokens:     3,
		CacheCreationInputTokens: 4,
		WebSearchRequests:        1,
		CostUSD:                  0.25,
		ContextWindow:            200000,
		MaxOutputTokens:          32000,
	}

	data, err := json.Marshal(usage)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"inputTokens": 10,
		"outputTokens": 20,
		"cacheReadInputTokens": 3,
		"cacheCreationInputTokens": 4,
		"webSearchRequests": 1,
		"costUSD": 0.25,
		"contextWindow": 200000,
		"maxOutputTokens": 32000
	}`, string(data))

	var decoded ModelUsage
	require.NoError(t, json.Unmarshal(data, &decoded))
	assert.Equal(t, usage, decoded)
}

func TestUserMessagePriorityRoundTrip(t *testing.T) {
	for _, priority := range []UserMessagePriority{
		UserMessagePriorityNow,
		UserMessagePriorityNext,
		UserMessagePriorityLater,
	} {
		t.Run(string(priority), func(t *testing.T) {
			msg := UserMessage{
				Type:            "user",
				SessionID:       "sess_user_123",
				ParentToolUseID: nil,
				Message: APIUserMessage{
					Role:    "user",
					Content: []UserContentBlock{{Type: "text", Text: "hello"}},
				},
				Priority: userMessagePriorityPtr(priority),
			}

			data, err := json.Marshal(msg)
			require.NoError(t, err)

			var decoded UserMessage
			require.NoError(t, json.Unmarshal(data, &decoded))
			require.NotNil(t, decoded.Priority)
			assert.Equal(t, priority, *decoded.Priority)
		})
	}

	data, err := json.Marshal(UserMessage{Type: "user", SessionID: "sess_user_123"})
	require.NoError(t, err)
	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))
	assert.NotContains(t, got, "priority")
}

func TestUserMessageReplayPriorityRoundTrip(t *testing.T) {
	for _, priority := range []UserMessagePriority{
		UserMessagePriorityNow,
		UserMessagePriorityNext,
		UserMessagePriorityLater,
	} {
		t.Run(string(priority), func(t *testing.T) {
			msg := UserMessageReplay{
				Type:            "user",
				UUID:            "550e8400-e29b-41d4-a716-446655440044",
				SessionID:       "sess_user_123",
				ParentToolUseID: nil,
				IsReplay:        true,
				Message: APIUserMessage{
					Role:    "user",
					Content: []UserContentBlock{{Type: "text", Text: "hello"}},
				},
				Priority: userMessagePriorityPtr(priority),
			}

			data, err := json.Marshal(msg)
			require.NoError(t, err)

			var decoded UserMessageReplay
			require.NoError(t, json.Unmarshal(data, &decoded))
			require.NotNil(t, decoded.Priority)
			assert.Equal(t, priority, *decoded.Priority)
		})
	}

	data, err := json.Marshal(UserMessageReplay{Type: "user", UUID: "uuid", SessionID: "sess_user_123"})
	require.NoError(t, err)
	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))
	assert.NotContains(t, got, "priority")
}

func TestParseMessageDispatchWithFieldAdditions(t *testing.T) {
	tests := []struct {
		name  string
		input string
		check func(t *testing.T, msg Message)
	}{
		{
			name: "result",
			input: `{
				"type": "result",
				"status": "success",
				"subtype": "success",
				"session_id": "sess_result_123",
				"result": "done",
				"stop_reason": "end_turn",
				"terminal_reason": "completed",
				"fast_mode_state": "cooldown"
			}`,
			check: func(t *testing.T, msg Message) {
				t.Helper()
				resultMsg, ok := msg.(ResultMessage)
				require.True(t, ok, "expected ResultMessage")
				require.NotNil(t, resultMsg.StopReason)
				assert.Equal(t, "end_turn", *resultMsg.StopReason)
				require.NotNil(t, resultMsg.TerminalReason)
				assert.Equal(t, TerminalReasonCompleted, *resultMsg.TerminalReason)
				require.NotNil(t, resultMsg.FastModeState)
				assert.Equal(t, FastModeStateCooldown, *resultMsg.FastModeState)
			},
		},
		{
			name: "system",
			input: `{
				"type": "system",
				"subtype": "init",
				"uuid": "550e8400-e29b-41d4-a716-446655440045",
				"session_id": "sess_system_123",
				"apiKeySource": "env",
				"cwd": "/workspace/project",
				"tools": ["Read"],
				"mcp_servers": [],
				"model": "claude-sonnet-4-5-20250929",
				"permissionMode": "default",
				"slash_commands": [],
				"output_style": "default",
				"claude_code_version": "2.0.0",
				"skills": ["go"],
				"plugins": [{"name": "github", "path": "/plugins/github"}],
				"agents": ["reviewer"],
				"betas": ["beta-flag"],
				"fast_mode_state": "on"
			}`,
			check: func(t *testing.T, msg Message) {
				t.Helper()
				systemMsg, ok := msg.(SystemMessage)
				require.True(t, ok, "expected SystemMessage")
				assert.Equal(t, "2.0.0", systemMsg.ClaudeCodeVersion)
				assert.Equal(t, []string{"go"}, systemMsg.Skills)
				assert.Equal(t, []SystemPlugin{{Name: "github", Path: "/plugins/github"}}, systemMsg.Plugins)
				assert.Equal(t, []string{"reviewer"}, systemMsg.Agents)
				assert.Equal(t, []string{"beta-flag"}, systemMsg.Betas)
				require.NotNil(t, systemMsg.FastModeState)
				assert.Equal(t, FastModeStateOn, *systemMsg.FastModeState)
			},
		},
		{
			name: "user",
			input: `{
				"type": "user",
				"session_id": "sess_user_123",
				"parent_tool_use_id": null,
				"message": {
					"role": "user",
					"content": [{"type": "text", "text": "hello"}]
				},
				"priority": "later"
			}`,
			check: func(t *testing.T, msg Message) {
				t.Helper()
				userMsg, ok := msg.(UserMessage)
				require.True(t, ok, "expected UserMessage")
				require.NotNil(t, userMsg.Priority)
				assert.Equal(t, UserMessagePriorityLater, *userMsg.Priority)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)
			tt.check(t, msg)
		})
	}
}

func TestParseMessageSystemInit(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "init",
		"uuid": "550e8400-e29b-41d4-a716-446655440000",
		"session_id": "sess_hook_123",
		"apiKeySource": "env",
		"cwd": "/workspace/project",
		"tools": ["Read", "Edit"],
		"mcp_servers": [{"name": "github", "status": "connected"}],
		"model": "claude-opus-4-5-20250929",
		"permissionMode": "acceptEdits",
		"slash_commands": ["/help"],
		"output_style": "default"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	systemMsg, ok := msg.(SystemMessage)
	require.True(t, ok, "expected SystemMessage")

	assert.Equal(t, "system", systemMsg.MessageType())
	assert.Equal(t, "init", systemMsg.Subtype)
	assert.Equal(t, "550e8400-e29b-41d4-a716-446655440000", systemMsg.UUID)
	assert.Equal(t, "sess_hook_123", systemMsg.SessionID)
	assert.Equal(t, "env", systemMsg.APIKeySource)
	assert.Equal(t, "/workspace/project", systemMsg.Cwd)
	assert.Equal(t, []string{"Read", "Edit"}, systemMsg.Tools)
	require.Len(t, systemMsg.MCPServers, 1)
	assert.Equal(t, "github", systemMsg.MCPServers[0].Name)
	assert.Equal(t, "connected", systemMsg.MCPServers[0].Status)
	assert.Equal(t, "claude-opus-4-5-20250929", systemMsg.Model)
	assert.Equal(t, PermissionModeAcceptEdits, systemMsg.PermissionMode)
	assert.Equal(t, []string{"/help"}, systemMsg.SlashCommands)
	assert.Equal(t, "default", systemMsg.OutputStyle)
	assert.Empty(t, systemMsg.Capabilities, "capabilities absent on older CLIs")
	assert.Empty(t, systemMsg.TerminalSlashCommands,
		"terminal_slash_commands absent on older CLIs")
	assert.False(t, systemMsg.Effort.Present, "effort absent on hosts that omit it")
}

func TestParseMessageSystemInitEffort(t *testing.T) {
	tests := []struct {
		name      string
		field     string
		wantSet   bool
		wantLevel *EffortLevel
	}{
		{
			name:    "absent",
			field:   "",
			wantSet: false,
		},
		{
			name:    "explicit null",
			field:   `"effort": null,`,
			wantSet: true,
		},
		{
			name:      "level",
			field:     `"effort": "xhigh",`,
			wantSet:   true,
			wantLevel: effortPtr(EffortXHigh),
		},
		{
			name:      "max",
			field:     `"effort": "max",`,
			wantSet:   true,
			wantLevel: effortPtr(EffortMax),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := fmt.Sprintf(`{
				"type": "system",
				"subtype": "init",
				"uuid": "550e8400-e29b-41d4-a716-446655440900",
				"session_id": "sess_effort_001",
				"apiKeySource": "none",
				"cwd": "/workspace/project",
				"tools": ["Read"],
				"mcp_servers": [],
				"model": "claude-opus-4-5-20250929",
				"permissionMode": "default",
				"slash_commands": ["/help"],
				%s
				"output_style": "default"
			}`, tc.field)

			msg, err := ParseMessage([]byte(input))
			require.NoError(t, err)

			systemMsg, ok := msg.(SystemMessage)
			require.True(t, ok, "expected SystemMessage")

			assert.Equal(t, tc.wantSet, systemMsg.Effort.Present,
				"an explicit null must stay distinguishable from an absent key")
			assert.Equal(t, tc.wantLevel, systemMsg.Effort.Level)
		})
	}
}

func TestSystemMessageEffortRoundTrip(t *testing.T) {
	tests := []struct {
		name   string
		effort NullableEffortLevel
		want   string
	}{
		{
			name:   "absent omits the key",
			effort: NullableEffortLevel{},
		},
		{
			name:   "explicit null",
			effort: NullableEffortLevel{Present: true},
			want:   "null",
		},
		{
			name:   "level",
			effort: NullableEffortLevel{Present: true, Level: effortPtr(EffortLow)},
			want:   `"low"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(SystemMessage{
				Type:    "system",
				Subtype: "init",
				Effort:  tc.effort,
			})
			require.NoError(t, err)

			var raw map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(data, &raw))

			if tc.want == "" {
				assert.NotContains(t, raw, "effort")
				return
			}
			require.Contains(t, raw, "effort")
			assert.JSONEq(t, tc.want, string(raw["effort"]))

			var back SystemMessage
			require.NoError(t, json.Unmarshal(data, &back))
			assert.Equal(t, tc.effort, back.Effort)
		})
	}
}

func effortPtr(l EffortLevel) *EffortLevel { return &l }

func TestParseMessageSystemInitTerminalSlashCommands(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "init",
		"uuid": "550e8400-e29b-41d4-a716-446655440800",
		"session_id": "sess_term_001",
		"apiKeySource": "env",
		"cwd": "/workspace/project",
		"tools": ["Read"],
		"mcp_servers": [],
		"model": "claude-opus-4-5-20250929",
		"permissionMode": "default",
		"slash_commands": ["/help", "/exit", "/statusline"],
		"terminal_slash_commands": ["/exit", "/statusline"],
		"output_style": "default"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	systemMsg, ok := msg.(SystemMessage)
	require.True(t, ok, "expected SystemMessage")

	assert.Equal(t, []string{"/exit", "/statusline"},
		systemMsg.TerminalSlashCommands)
	assert.Subset(t, systemMsg.SlashCommands, systemMsg.TerminalSlashCommands,
		"terminal commands must also be advertised in slash_commands")
}

func TestSystemMessageTerminalSlashCommandsOmitEmpty(t *testing.T) {
	data, err := json.Marshal(SystemMessage{Type: "system", Subtype: "init"})
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))

	assert.NotContains(t, got, "terminal_slash_commands")
}

func TestParseMessageSystemInitCapabilities(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "init",
		"uuid": "550e8400-e29b-41d4-a716-446655440700",
		"session_id": "sess_caps_001",
		"apiKeySource": "env",
		"cwd": "/workspace/project",
		"tools": ["Read"],
		"mcp_servers": [],
		"model": "claude-opus-4-8",
		"permissionMode": "default",
		"slash_commands": [],
		"output_style": "default",
		"capabilities": ["interrupt_receipt_v1", "some_future_cap"]
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	systemMsg, ok := msg.(SystemMessage)
	require.True(t, ok, "expected SystemMessage")
	assert.Equal(t, []string{"interrupt_receipt_v1", "some_future_cap"}, systemMsg.Capabilities)
}

func TestParseMessageSystemInitPluginErrors(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "init",
		"uuid": "550e8400-e29b-41d4-a716-446655440701",
		"session_id": "sess_plugins_001",
		"apiKeySource": "env",
		"cwd": "/workspace/project",
		"tools": [],
		"mcp_servers": [],
		"model": "claude-opus-4-8",
		"permissionMode": "default",
		"slash_commands": [],
		"output_style": "default",
		"plugins": [{"name": "lint", "path": "/plugins/lint", "version": "1.2.0"}],
		"plugin_errors": [
			{"plugin": "inline[1]", "type": "path-not-found",
			 "message": "no such directory", "path": "/workspace/project/missing"},
			{"plugin": "lint@local", "type": "hook-load-failed",
			 "message": "hooks.json is not valid JSON"}
		]
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	init := msg.(SystemMessage)
	require.Len(t, init.Plugins, 1)
	assert.Equal(t, "1.2.0", init.Plugins[0].Version)

	require.Len(t, init.PluginErrors, 2)
	assert.Equal(t, SystemPluginError{
		Plugin:  "inline[1]",
		Type:    "path-not-found",
		Message: "no such directory",
		Path:    "/workspace/project/missing",
	}, init.PluginErrors[0])
	assert.Empty(t, init.PluginErrors[1].Path,
		"a plugin that loaded with a broken component carries no path")
}

func TestParseMessageCompactBoundary(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "compact_boundary",
		"uuid": "550e8400-e29b-41d4-a716-446655440010",
		"session_id": "sess_compact_123",
		"compact_metadata": {
			"trigger": "auto",
			"pre_tokens": 198732
		}
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	compactMsg, ok := msg.(CompactBoundaryMessage)
	require.True(t, ok, "expected CompactBoundaryMessage")

	assert.Equal(t, "system", compactMsg.MessageType())
	assert.Equal(t, "system", compactMsg.Type)
	assert.Equal(t, "compact_boundary", compactMsg.Subtype)
	assert.Equal(t, "550e8400-e29b-41d4-a716-446655440010", compactMsg.UUID)
	assert.Equal(t, "sess_compact_123", compactMsg.SessionID)
	assert.Equal(t, "auto", compactMsg.CompactMetadata.Trigger)
	assert.Equal(t, 198732, compactMsg.CompactMetadata.PreTokens)
}

func TestParseMessageCompactBoundaryPreservedMessages(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "compact_boundary",
		"uuid": "550e8400-e29b-41d4-a716-446655440010",
		"session_id": "sess_compact_123",
		"compact_metadata": {
			"trigger": "auto",
			"pre_tokens": 198732,
			"preserved_messages": {
				"anchor_uuid": "550e8400-e29b-41d4-a716-446655440100",
				"uuids": [
					"550e8400-e29b-41d4-a716-446655440101",
					"550e8400-e29b-41d4-a716-446655440102"
				]
			}
		}
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	compactMsg, ok := msg.(CompactBoundaryMessage)
	require.True(t, ok, "expected CompactBoundaryMessage")

	require.NotNil(t, compactMsg.CompactMetadata.PreservedMessages)
	assert.Equal(t, "550e8400-e29b-41d4-a716-446655440100", compactMsg.CompactMetadata.PreservedMessages.AnchorUUID)
	require.Len(t, compactMsg.CompactMetadata.PreservedMessages.UUIDs, 2)
	assert.Equal(t, "550e8400-e29b-41d4-a716-446655440101", compactMsg.CompactMetadata.PreservedMessages.UUIDs[0])
	assert.Equal(t, "550e8400-e29b-41d4-a716-446655440102", compactMsg.CompactMetadata.PreservedMessages.UUIDs[1])
}

func TestCompactBoundaryPreservedMessagesOmitEmpty(t *testing.T) {
	compactMsg := CompactBoundaryMessage{
		Type:      "system",
		Subtype:   "compact_boundary",
		UUID:      "550e8400-e29b-41d4-a716-446655440010",
		SessionID: "sess_compact_123",
		CompactMetadata: CompactMetadata{
			Trigger:   "auto",
			PreTokens: 100,
		},
	}

	data, err := json.Marshal(compactMsg)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))

	metadata, ok := got["compact_metadata"].(map[string]interface{})
	require.True(t, ok, "expected compact_metadata object")
	assert.NotContains(t, metadata, "preserved_messages")
}

func TestCompactBoundaryPreservedMessagesRoundTrip(t *testing.T) {
	compactMsg := CompactBoundaryMessage{
		Type:      "system",
		Subtype:   "compact_boundary",
		UUID:      "550e8400-e29b-41d4-a716-446655440010",
		SessionID: "sess_compact_123",
		CompactMetadata: CompactMetadata{
			Trigger:   "manual",
			PreTokens: 100,
			PreservedMessages: &PreservedMessages{
				AnchorUUID: "anchor-uuid-1",
				UUIDs:      []string{"u-1", "u-2", "u-3"},
			},
		},
	}

	data, err := json.Marshal(compactMsg)
	require.NoError(t, err)

	msg, err := ParseMessage(data)
	require.NoError(t, err)

	got, ok := msg.(CompactBoundaryMessage)
	require.True(t, ok, "expected CompactBoundaryMessage")
	require.NotNil(t, got.CompactMetadata.PreservedMessages)
	assert.Equal(t, compactMsg.CompactMetadata.PreservedMessages.AnchorUUID, got.CompactMetadata.PreservedMessages.AnchorUUID)
	assert.Equal(t, compactMsg.CompactMetadata.PreservedMessages.UUIDs, got.CompactMetadata.PreservedMessages.UUIDs)
}

func TestParseMessageCommandsChanged(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "commands_changed",
		"commands": [
			{
				"name": "review",
				"description": "Review current changes",
				"argumentHint": "<path>",
				"aliases": ["inspect", "critique"]
			},
			{
				"name": "fix",
				"description": "Apply a focused fix",
				"argumentHint": ""
			}
		],
		"uuid": "550e8400-e29b-41d4-a716-446655440011",
		"session_id": "sess_commands_123"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	commandsMsg, ok := msg.(CommandsChangedMessage)
	require.True(t, ok, "expected CommandsChangedMessage")

	assert.Equal(t, "system", commandsMsg.MessageType())
	assert.Equal(t, "system", commandsMsg.Type)
	assert.Equal(t, "commands_changed", commandsMsg.Subtype)
	assert.Equal(t, "550e8400-e29b-41d4-a716-446655440011", commandsMsg.UUID)
	assert.Equal(t, "sess_commands_123", commandsMsg.SessionID)
	require.Len(t, commandsMsg.Commands, 2)
	assert.Equal(t, SlashCommand{
		Name:         "review",
		Description:  "Review current changes",
		ArgumentHint: "<path>",
		Aliases:      []string{"inspect", "critique"},
	}, commandsMsg.Commands[0])
	assert.Equal(t, SlashCommand{
		Name:         "fix",
		Description:  "Apply a focused fix",
		ArgumentHint: "",
	}, commandsMsg.Commands[1])
}

func TestCommandsChangedMessageRoundTrip(t *testing.T) {
	commandsMsg := CommandsChangedMessage{
		Type:    "system",
		Subtype: "commands_changed",
		Commands: []SlashCommand{
			{
				Name:         "review",
				Description:  "Review current changes",
				ArgumentHint: "<path>",
				Aliases:      []string{"inspect"},
			},
		},
		UUID:      "550e8400-e29b-41d4-a716-446655440011",
		SessionID: "sess_commands_123",
	}

	data, err := json.Marshal(commandsMsg)
	require.NoError(t, err)

	msg, err := ParseMessage(data)
	require.NoError(t, err)

	got, ok := msg.(CommandsChangedMessage)
	require.True(t, ok, "expected CommandsChangedMessage")
	assert.Equal(t, commandsMsg, got)
}

func TestParseMessageCommandsChangedEmptyList(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "commands_changed",
		"commands": [],
		"uuid": "550e8400-e29b-41d4-a716-446655440012",
		"session_id": "sess_commands_empty"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	commandsMsg, ok := msg.(CommandsChangedMessage)
	require.True(t, ok, "expected CommandsChangedMessage")
	require.NotNil(t, commandsMsg.Commands)
	assert.Empty(t, commandsMsg.Commands)

	data, err := json.Marshal(commandsMsg)
	require.NoError(t, err)

	var got CommandsChangedMessage
	require.NoError(t, json.Unmarshal(data, &got))
	require.NotNil(t, got.Commands)
	assert.Empty(t, got.Commands)
}

func TestParseMessageHookStarted(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "hook_started",
		"hook_id": "hook_01J8Z8Y2X3K4M5N6P7Q8R9S0T1",
		"hook_name": "format-go",
		"hook_event": "PostToolUse",
		"uuid": "550e8400-e29b-41d4-a716-446655440001",
		"session_id": "sess_hook_123"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	hookMsg, ok := msg.(HookStartedMessage)
	require.True(t, ok, "expected HookStartedMessage")

	assert.Equal(t, "system", hookMsg.MessageType())
	assert.Equal(t, "system", hookMsg.Type)
	assert.Equal(t, "hook_started", hookMsg.Subtype)
	assert.Equal(t, "hook_01J8Z8Y2X3K4M5N6P7Q8R9S0T1", hookMsg.HookID)
	assert.Equal(t, "format-go", hookMsg.HookName)
	assert.Equal(t, "PostToolUse", hookMsg.HookEvent)
	assert.Equal(t, "550e8400-e29b-41d4-a716-446655440001", hookMsg.UUID)
	assert.Equal(t, "sess_hook_123", hookMsg.SessionID)
}

func TestParseMessageHookProgress(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "hook_progress",
		"hook_id": "hook_01J8Z8Y2X3K4M5N6P7Q8R9S0T2",
		"hook_name": "format-go",
		"hook_event": "PostToolUse",
		"stdout": "gofmt messages.go\n",
		"stderr": "",
		"output": "gofmt messages.go\n",
		"uuid": "550e8400-e29b-41d4-a716-446655440002",
		"session_id": "sess_hook_123"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	hookMsg, ok := msg.(HookProgressMessage)
	require.True(t, ok, "expected HookProgressMessage")

	assert.Equal(t, "system", hookMsg.MessageType())
	assert.Equal(t, "system", hookMsg.Type)
	assert.Equal(t, "hook_progress", hookMsg.Subtype)
	assert.Equal(t, "hook_01J8Z8Y2X3K4M5N6P7Q8R9S0T2", hookMsg.HookID)
	assert.Equal(t, "format-go", hookMsg.HookName)
	assert.Equal(t, "PostToolUse", hookMsg.HookEvent)
	assert.Equal(t, "gofmt messages.go\n", hookMsg.Stdout)
	assert.Empty(t, hookMsg.Stderr)
	assert.Equal(t, "gofmt messages.go\n", hookMsg.Output)
	assert.Equal(t, "550e8400-e29b-41d4-a716-446655440002", hookMsg.UUID)
	assert.Equal(t, "sess_hook_123", hookMsg.SessionID)
}

func TestParseMessageHookResponse(t *testing.T) {
	tests := []struct {
		name         string
		input        string
		wantOutcome  HookOutcome
		wantExitCode *int
	}{
		{
			name: "success with exit code",
			input: `{
				"type": "system",
				"subtype": "hook_response",
				"hook_id": "hook_01J8Z8Y2X3K4M5N6P7Q8R9S0T3",
				"hook_name": "format-go",
				"hook_event": "PostToolUse",
				"output": "formatted files\n",
				"stdout": "formatted files\n",
				"stderr": "",
				"exit_code": 0,
				"outcome": "success",
				"uuid": "550e8400-e29b-41d4-a716-446655440003",
				"session_id": "sess_hook_123"
			}`,
			wantOutcome:  HookOutcomeSuccess,
			wantExitCode: intPtr(0),
		},
		{
			name: "error without exit code",
			input: `{
				"type": "system",
				"subtype": "hook_response",
				"hook_id": "hook_01J8Z8Y2X3K4M5N6P7Q8R9S0T4",
				"hook_name": "lint-go",
				"hook_event": "PostToolUse",
				"output": "lint failed\n",
				"stdout": "",
				"stderr": "lint failed\n",
				"outcome": "error",
				"uuid": "550e8400-e29b-41d4-a716-446655440004",
				"session_id": "sess_hook_123"
			}`,
			wantOutcome: HookOutcomeError,
		},
		{
			name: "canceled without exit code",
			input: `{
				"type": "system",
				"subtype": "hook_response",
				"hook_id": "hook_01J8Z8Y2X3K4M5N6P7Q8R9S0T5",
				"hook_name": "slow-check",
				"hook_event": "PreToolUse",
				"output": "canceled by user\n",
				"stdout": "",
				"stderr": "",
				"outcome": "cancelled",
				"uuid": "550e8400-e29b-41d4-a716-446655440005",
				"session_id": "sess_hook_123"
			}`, //nolint:misspell // upstream wire format spelling
			wantOutcome: HookOutcomeCanceled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)

			hookMsg, ok := msg.(HookResponseMessage)
			require.True(t, ok, "expected HookResponseMessage")

			assert.Equal(t, "system", hookMsg.MessageType())
			assert.Equal(t, "system", hookMsg.Type)
			assert.Equal(t, "hook_response", hookMsg.Subtype)
			assert.NotEmpty(t, hookMsg.HookID)
			assert.NotEmpty(t, hookMsg.HookName)
			assert.NotEmpty(t, hookMsg.HookEvent)
			assert.NotEmpty(t, hookMsg.Output)
			assert.Equal(t, tt.wantOutcome, hookMsg.Outcome)
			if tt.wantExitCode == nil {
				assert.Nil(t, hookMsg.ExitCode)
			} else {
				require.NotNil(t, hookMsg.ExitCode)
				assert.Equal(t, *tt.wantExitCode, *hookMsg.ExitCode)
			}
			assert.NotEmpty(t, hookMsg.UUID)
			assert.Equal(t, "sess_hook_123", hookMsg.SessionID)
		})
	}
}

func TestParseMessageTaskStarted(t *testing.T) {
	tests := []struct {
		name  string
		input string
		check func(t *testing.T, msg TaskStartedMessage)
	}{
		{
			name: "all fields populated",
			input: `{
				"type": "system",
				"subtype": "task_started",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0T6",
				"tool_use_id": "toolu_01J8Z8Y2X3K4M5N6P7Q8R9S0T7",
				"description": "Run repository checks",
				"task_type": "local_workflow",
				"workflow_name": "ci-checks",
				"prompt": "Run the Go validation workflow",
				"skip_transcript": false,
				"uuid": "550e8400-e29b-41d4-a716-446655440011",
				"session_id": "sess_task_123"
			}`,
			check: func(t *testing.T, taskMsg TaskStartedMessage) {
				t.Helper()
				assert.Equal(t, "task_01J8Z8Y2X3K4M5N6P7Q8R9S0T6", taskMsg.TaskID)
				assert.Equal(t, "toolu_01J8Z8Y2X3K4M5N6P7Q8R9S0T7", taskMsg.ToolUseID)
				assert.Equal(t, "Run repository checks", taskMsg.Description)
				assert.Equal(t, "local_workflow", taskMsg.TaskType)
				assert.Equal(t, "ci-checks", taskMsg.WorkflowName)
				assert.Equal(t, "Run the Go validation workflow", taskMsg.Prompt)
				require.NotNil(t, taskMsg.SkipTranscript)
				assert.False(t, *taskMsg.SkipTranscript)
			},
		},
		{
			name: "minimum required fields",
			input: `{
				"type": "system",
				"subtype": "task_started",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0T8",
				"description": "Summarize repository status",
				"uuid": "550e8400-e29b-41d4-a716-446655440012",
				"session_id": "sess_task_123"
			}`,
			check: func(t *testing.T, taskMsg TaskStartedMessage) {
				t.Helper()
				assert.Equal(t, "task_01J8Z8Y2X3K4M5N6P7Q8R9S0T8", taskMsg.TaskID)
				assert.Equal(t, "Summarize repository status", taskMsg.Description)
				assert.Empty(t, taskMsg.ToolUseID)
				assert.Empty(t, taskMsg.TaskType)
				assert.Empty(t, taskMsg.WorkflowName)
				assert.Empty(t, taskMsg.Prompt)
				assert.Nil(t, taskMsg.SkipTranscript)
				assert.Nil(t, taskMsg.IsBackgrounded)
				assert.Nil(t, taskMsg.SpawnDepth)
			},
		},
		{
			name: "foreground subagent spawn",
			input: `{
				"type": "system",
				"subtype": "task_started",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0T9",
				"description": "Search the repo",
				"task_type": "local_agent",
				"subagent_type": "Explore",
				"is_backgrounded": false,
				"spawn_depth": 1,
				"uuid": "550e8400-e29b-41d4-a716-446655440013",
				"session_id": "sess_task_123"
			}`,
			check: func(t *testing.T, taskMsg TaskStartedMessage) {
				t.Helper()
				assert.Equal(t, "local_agent", taskMsg.TaskType)
				assert.Equal(t, "Explore", taskMsg.SubagentType)
				// false is a meaningful value here, not an absent
				// field: the spawning tool call is blocking on it.
				require.NotNil(t, taskMsg.IsBackgrounded)
				assert.False(t, *taskMsg.IsBackgrounded)
				require.NotNil(t, taskMsg.SpawnDepth)
				assert.Equal(t, 1, *taskMsg.SpawnDepth)
			},
		},
		{
			name: "nested background subagent spawn",
			input: `{
				"type": "system",
				"subtype": "task_started",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0TA",
				"description": "Verify a finding",
				"task_type": "local_agent",
				"subagent_type": "general-purpose",
				"is_backgrounded": true,
				"spawn_depth": 2,
				"uuid": "550e8400-e29b-41d4-a716-446655440014",
				"session_id": "sess_task_123"
			}`,
			check: func(t *testing.T, taskMsg TaskStartedMessage) {
				t.Helper()
				require.NotNil(t, taskMsg.IsBackgrounded)
				assert.True(t, *taskMsg.IsBackgrounded)
				require.NotNil(t, taskMsg.SpawnDepth)
				assert.Equal(t, 2, *taskMsg.SpawnDepth,
					"a spawn from inside a depth-1 agent is depth 2")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)

			taskMsg, ok := msg.(TaskStartedMessage)
			require.True(t, ok, "expected TaskStartedMessage")

			assert.Equal(t, "system", taskMsg.MessageType())
			assert.Equal(t, "system", taskMsg.Type)
			assert.Equal(t, "task_started", taskMsg.Subtype)
			assert.NotEmpty(t, taskMsg.UUID)
			assert.Equal(t, "sess_task_123", taskMsg.SessionID)
			tt.check(t, taskMsg)
		})
	}
}

func TestParseMessageTaskStartedSubagentType(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "task_started",
		"task_id": "t1",
		"description": "Review changes",
		"subagent_type": "reviewer",
		"uuid": "u1",
		"session_id": "s1"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	taskMsg, ok := msg.(TaskStartedMessage)
	require.True(t, ok, "expected TaskStartedMessage")
	assert.Equal(t, "reviewer", taskMsg.SubagentType)
}

// TestParseMessageTaskRunIDs covers run_id on every task_* event, the
// parent_task_id on task_started, and the three new background_tasks_changed
// entry fields (sdk.d.ts v0.3.296).
func TestParseMessageTaskRunIDs(t *testing.T) {
	tests := []struct {
		name  string
		input string
		check func(t *testing.T, msg Message)
	}{
		{
			name: "task_started",
			input: `{"type":"system","subtype":"task_started","task_id":"t1",` +
				`"run_id":"r1","parent_task_id":"t0","description":"d",` +
				`"uuid":"u","session_id":"s"}`,
			check: func(t *testing.T, msg Message) {
				m, ok := msg.(TaskStartedMessage)
				require.True(t, ok)
				assert.Equal(t, "r1", m.RunID)
				assert.Equal(t, "t0", m.ParentTaskID)
			},
		},
		{
			name: "task_progress",
			input: `{"type":"system","subtype":"task_progress","task_id":"t1",` +
				`"run_id":"r1","description":"d","usage":{},` +
				`"uuid":"u","session_id":"s"}`,
			check: func(t *testing.T, msg Message) {
				m, ok := msg.(TaskProgressMessage)
				require.True(t, ok)
				assert.Equal(t, "r1", m.RunID)
			},
		},
		{
			name: "task_updated",
			input: `{"type":"system","subtype":"task_updated","task_id":"t1",` +
				`"run_id":"r1","patch":{},"uuid":"u","session_id":"s"}`,
			check: func(t *testing.T, msg Message) {
				m, ok := msg.(TaskUpdatedMessage)
				require.True(t, ok)
				assert.Equal(t, "r1", m.RunID)
			},
		},
		{
			name: "task_notification",
			input: `{"type":"system","subtype":"task_notification",` +
				`"task_id":"t1","run_id":"r1","status":"completed",` +
				`"output_file":"","summary":"","uuid":"u","session_id":"s"}`,
			check: func(t *testing.T, msg Message) {
				m, ok := msg.(TaskNotificationMessage)
				require.True(t, ok)
				assert.Equal(t, "r1", m.RunID)
			},
		},
		{
			name: "background_tasks_changed",
			input: `{"type":"system","subtype":"background_tasks_changed",` +
				`"tasks":[{"task_id":"t1","run_id":"r1",` +
				`"task_type":"local_agent","subagent_type":"general-purpose",` +
				`"description":"d","parent_task_id":"t0"}],` +
				`"uuid":"u","session_id":"s"}`,
			check: func(t *testing.T, msg Message) {
				m, ok := msg.(BackgroundTasksChangedMessage)
				require.True(t, ok)
				require.Len(t, m.Tasks, 1)
				assert.Equal(t, BackgroundTask{
					TaskID:       "t1",
					RunID:        "r1",
					TaskType:     "local_agent",
					SubagentType: "general-purpose",
					Description:  "d",
					ParentTaskID: "t0",
				}, m.Tasks[0])
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tc.input))
			require.NoError(t, err)
			tc.check(t, msg)
		})
	}
}

// TestTaskRunIDsOmitEmpty pins that older-CLI frames re-marshal without the
// new keys.
func TestTaskRunIDsOmitEmpty(t *testing.T) {
	for _, v := range []interface{}{
		TaskStartedMessage{}, TaskProgressMessage{}, TaskUpdatedMessage{},
		TaskNotificationMessage{}, BackgroundTask{}, MessageOrigin{},
	} {
		data, err := json.Marshal(v)
		require.NoError(t, err)
		for _, key := range []string{
			`"run_id"`, `"runId"`, `"parent_task_id"`, `"subagent_type"`,
		} {
			assert.NotContains(t, string(data), key, "%T", v)
		}
	}
}

func TestMessageOriginRunIDRoundTrip(t *testing.T) {
	var origin MessageOrigin
	require.NoError(t, json.Unmarshal(
		[]byte(`{"kind":"task-notification","runId":"r1"}`), &origin,
	))
	assert.Equal(t, "r1", origin.RunID)

	data, err := json.Marshal(origin)
	require.NoError(t, err)
	assert.JSONEq(t, `{"kind":"task-notification","runId":"r1"}`, string(data))
}

func TestTaskStartedSubagentTypeOmitEmpty(t *testing.T) {
	msg := TaskStartedMessage{
		Type:        "system",
		Subtype:     "task_started",
		TaskID:      "t1",
		Description: "d",
		UUID:        "u",
		SessionID:   "s",
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))
	assert.NotContains(t, got, "subagent_type")
}

func TestTaskStartedSubagentTypeRoundTrip(t *testing.T) {
	want := TaskStartedMessage{
		Type:         "system",
		Subtype:      "task_started",
		TaskID:       "t1",
		Description:  "d",
		SubagentType: "explorer",
		UUID:         "u",
		SessionID:    "s",
	}

	data, err := json.Marshal(want)
	require.NoError(t, err)

	var got TaskStartedMessage
	require.NoError(t, json.Unmarshal(data, &got))
	assert.Equal(t, want.SubagentType, got.SubagentType)
}

func TestParseMessageTaskProgress(t *testing.T) {
	tests := []struct {
		name  string
		input string
		check func(t *testing.T, msg TaskProgressMessage)
	}{
		{
			name: "with optional progress fields",
			input: `{
				"type": "system",
				"subtype": "task_progress",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0T9",
				"tool_use_id": "toolu_01J8Z8Y2X3K4M5N6P7Q8R9S0TA",
				"description": "Run repository checks",
				"usage": {
					"total_tokens": 1200,
					"tool_uses": 3,
					"duration_ms": 4500
				},
				"last_tool_name": "Bash",
				"summary": "Tests are still running",
				"uuid": "550e8400-e29b-41d4-a716-446655440013",
				"session_id": "sess_task_123"
			}`,
			check: func(t *testing.T, taskMsg TaskProgressMessage) {
				t.Helper()
				assert.Equal(t, "toolu_01J8Z8Y2X3K4M5N6P7Q8R9S0TA", taskMsg.ToolUseID)
				assert.Equal(t, "Bash", taskMsg.LastToolName)
				assert.Equal(t, "Tests are still running", taskMsg.Summary)
			},
		},
		{
			name: "required usage only",
			input: `{
				"type": "system",
				"subtype": "task_progress",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0TB",
				"description": "Collect task output",
				"usage": {
					"total_tokens": 12,
					"tool_uses": 1,
					"duration_ms": 80
				},
				"uuid": "550e8400-e29b-41d4-a716-446655440014",
				"session_id": "sess_task_123"
			}`,
			check: func(t *testing.T, taskMsg TaskProgressMessage) {
				t.Helper()
				assert.Empty(t, taskMsg.ToolUseID)
				assert.Empty(t, taskMsg.LastToolName)
				assert.Empty(t, taskMsg.Summary)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)

			taskMsg, ok := msg.(TaskProgressMessage)
			require.True(t, ok, "expected TaskProgressMessage")

			assert.Equal(t, "system", taskMsg.MessageType())
			assert.Equal(t, "system", taskMsg.Type)
			assert.Equal(t, "task_progress", taskMsg.Subtype)
			assert.NotEmpty(t, taskMsg.TaskID)
			assert.NotEmpty(t, taskMsg.Description)
			assert.NotEmpty(t, taskMsg.UUID)
			assert.Equal(t, "sess_task_123", taskMsg.SessionID)
			assert.NotZero(t, taskMsg.Usage.TotalTokens)
			assert.NotZero(t, taskMsg.Usage.ToolUses)
			assert.NotZero(t, taskMsg.Usage.DurationMS)
			tt.check(t, taskMsg)
		})
	}
}

func TestParseMessageTaskProgressSubagentType(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "task_progress",
		"task_id": "t1",
		"description": "Review changes",
		"subagent_type": "reviewer",
		"usage": {
			"total_tokens": 12,
			"tool_uses": 1,
			"duration_ms": 80
		},
		"uuid": "u1",
		"session_id": "s1"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	taskMsg, ok := msg.(TaskProgressMessage)
	require.True(t, ok, "expected TaskProgressMessage")
	assert.Equal(t, "reviewer", taskMsg.SubagentType)
}

func TestTaskProgressSubagentTypeOmitEmpty(t *testing.T) {
	msg := TaskProgressMessage{
		Type:        "system",
		Subtype:     "task_progress",
		TaskID:      "t1",
		Description: "d",
		Usage:       TaskUsage{},
		UUID:        "u",
		SessionID:   "s",
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))
	assert.NotContains(t, got, "subagent_type")
}

func TestTaskProgressSubagentTypeRoundTrip(t *testing.T) {
	want := TaskProgressMessage{
		Type:         "system",
		Subtype:      "task_progress",
		TaskID:       "t1",
		Description:  "d",
		SubagentType: "explorer",
		Usage:        TaskUsage{},
		UUID:         "u",
		SessionID:    "s",
	}

	data, err := json.Marshal(want)
	require.NoError(t, err)

	var got TaskProgressMessage
	require.NoError(t, json.Unmarshal(data, &got))
	assert.Equal(t, want.SubagentType, got.SubagentType)
}

func TestParseMessageTaskUpdated(t *testing.T) {
	tests := []struct {
		name  string
		input string
		check func(t *testing.T, msg TaskUpdatedMessage)
	}{
		{
			name: "status only",
			input: `{
				"type": "system",
				"subtype": "task_updated",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0TC",
				"patch": {
					"status": "running"
				},
				"uuid": "550e8400-e29b-41d4-a716-446655440015",
				"session_id": "sess_task_123"
			}`,
			check: func(t *testing.T, taskMsg TaskUpdatedMessage) {
				t.Helper()
				assert.Equal(t, TaskRunStatusRunning, taskMsg.Patch.Status)
				assert.Empty(t, taskMsg.Patch.Error)
				assert.Nil(t, taskMsg.Patch.EndTime)
				assert.Nil(t, taskMsg.Patch.TotalPausedMS)
				assert.Nil(t, taskMsg.Patch.IsBackgrounded)
			},
		},
		{
			name: "error only",
			input: `{
				"type": "system",
				"subtype": "task_updated",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0TD",
				"patch": {
					"error": "workflow exited with status 1"
				},
				"uuid": "550e8400-e29b-41d4-a716-446655440016",
				"session_id": "sess_task_123"
			}`,
			check: func(t *testing.T, taskMsg TaskUpdatedMessage) {
				t.Helper()
				assert.Empty(t, taskMsg.Patch.Status)
				assert.Equal(t, "workflow exited with status 1", taskMsg.Patch.Error)
				assert.Nil(t, taskMsg.Patch.EndTime)
				assert.Nil(t, taskMsg.Patch.TotalPausedMS)
				assert.Nil(t, taskMsg.Patch.IsBackgrounded)
			},
		},
		{
			name: "populated patch",
			input: `{
				"type": "system",
				"subtype": "task_updated",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0TE",
				"patch": {
					"status": "completed",
					"description": "Repository checks completed",
					"end_time": 1763856000123,
					"total_paused_ms": 250,
					"is_backgrounded": true
				},
				"uuid": "550e8400-e29b-41d4-a716-446655440017",
				"session_id": "sess_task_123"
			}`,
			check: func(t *testing.T, taskMsg TaskUpdatedMessage) {
				t.Helper()
				assert.Equal(t, TaskRunStatusCompleted, taskMsg.Patch.Status)
				assert.Equal(t, "Repository checks completed", taskMsg.Patch.Description)
				require.NotNil(t, taskMsg.Patch.EndTime)
				assert.Equal(t, int64(1763856000123), *taskMsg.Patch.EndTime)
				require.NotNil(t, taskMsg.Patch.TotalPausedMS)
				assert.Equal(t, int64(250), *taskMsg.Patch.TotalPausedMS)
				require.NotNil(t, taskMsg.Patch.IsBackgrounded)
				assert.True(t, *taskMsg.Patch.IsBackgrounded)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)

			taskMsg, ok := msg.(TaskUpdatedMessage)
			require.True(t, ok, "expected TaskUpdatedMessage")

			assert.Equal(t, "system", taskMsg.MessageType())
			assert.Equal(t, "system", taskMsg.Type)
			assert.Equal(t, "task_updated", taskMsg.Subtype)
			assert.NotEmpty(t, taskMsg.TaskID)
			assert.NotEmpty(t, taskMsg.UUID)
			assert.Equal(t, "sess_task_123", taskMsg.SessionID)
			tt.check(t, taskMsg)
		})
	}
}

func TestParseMessageTaskUpdatedPausedStatus(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "task_updated",
		"task_id": "t1",
		"patch": {
			"status": "paused"
		},
		"uuid": "u",
		"session_id": "s"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	taskMsg, ok := msg.(TaskUpdatedMessage)
	require.True(t, ok, "expected TaskUpdatedMessage")
	assert.Equal(t, TaskRunStatusPaused, taskMsg.Patch.Status)
}

func TestUserMessagePastedContent(t *testing.T) {
	t.Run("submit path emits the union", func(t *testing.T) {
		msg := UserMessage{
			Type: "user",
			Message: APIUserMessage{
				Role:    "user",
				Content: []UserContentBlock{{Type: "text", Text: "explain this"}},
			},
			PastedContent: []PastedContentEntry{
				{Text: "line one\nline two"},
				{Blocks: []UserContentBlock{{Type: "text", Text: "block text"}}},
			},
		}

		data, err := json.Marshal(msg)
		require.NoError(t, err)

		var got map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(data, &got))
		require.Contains(t, got, "pasted_content")
		// First entry is a bare string, second is an array of blocks.
		assert.JSONEq(t,
			`["line one\nline two",[{"type":"text","text":"block text"}]]`,
			string(got["pasted_content"]))
	})

	t.Run("omitted when empty", func(t *testing.T) {
		data, err := json.Marshal(UserMessage{Type: "user"})
		require.NoError(t, err)
		var got map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(data, &got))
		assert.NotContains(t, got, "pasted_content")
	})

	t.Run("unmarshal accepts both forms", func(t *testing.T) {
		var got UserMessage
		require.NoError(t, json.Unmarshal([]byte(`{
			"type": "user",
			"message": {"role": "user", "content": []},
			"parent_tool_use_id": null,
			"pasted_content": ["typed paste", [{"type": "text", "text": "b"}]]
		}`), &got))

		require.Len(t, got.PastedContent, 2)
		assert.Equal(t, "typed paste", got.PastedContent[0].Text)
		assert.Nil(t, got.PastedContent[0].Blocks)
		assert.Empty(t, got.PastedContent[1].Text)
		require.Len(t, got.PastedContent[1].Blocks, 1)
		assert.Equal(t, "b", got.PastedContent[1].Blocks[0].Text)
	})
}

func TestParseMessageTaskNotification(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantStatus TaskNotificationStatus
		check      func(t *testing.T, msg TaskNotificationMessage)
	}{
		{
			name: "completed with usage",
			input: `{
				"type": "system",
				"subtype": "task_notification",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0TF",
				"tool_use_id": "toolu_01J8Z8Y2X3K4M5N6P7Q8R9S0TG",
				"status": "completed",
				"output_file": "/tmp/claude-task-output.md",
				"summary": "Checks completed successfully",
				"usage": {
					"total_tokens": 2400,
					"tool_uses": 4,
					"duration_ms": 9100
				},
				"skip_transcript": true,
				"uuid": "550e8400-e29b-41d4-a716-446655440018",
				"session_id": "sess_task_123"
			}`,
			wantStatus: TaskNotificationStatusCompleted,
			check: func(t *testing.T, taskMsg TaskNotificationMessage) {
				t.Helper()
				assert.Equal(t, "toolu_01J8Z8Y2X3K4M5N6P7Q8R9S0TG", taskMsg.ToolUseID)
				require.NotNil(t, taskMsg.Usage)
				assert.Equal(t, 2400, taskMsg.Usage.TotalTokens)
				assert.Equal(t, 4, taskMsg.Usage.ToolUses)
				assert.Equal(t, 9100, taskMsg.Usage.DurationMS)
				require.NotNil(t, taskMsg.SkipTranscript)
				assert.True(t, *taskMsg.SkipTranscript)
			},
		},
		{
			name: "mcp_task with resource_links",
			input: `{
				"type": "system",
				"subtype": "task_notification",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0TJ",
				"tool_use_id": "toolu_01J8Z8Y2X3K4M5N6P7Q8R9S0TK",
				"status": "completed",
				"output_file": "/tmp/claude-task-output.md",
				"summary": "Export finished",
				"resource_links": [
					{
						"uri": "file:///tmp/report.pdf",
						"name": "report.pdf",
						"title": "Q3 Report",
						"description": "Quarterly numbers",
						"mimeType": "application/pdf",
						"size": 20481,
						"annotations": {"audience": ["user"]}
					},
					{
						"uri": "file:///tmp/empty.txt",
						"name": "empty.txt",
						"size": 0
					}
				],
				"uuid": "550e8400-e29b-41d4-a716-446655440021",
				"session_id": "sess_task_123"
			}`,
			wantStatus: TaskNotificationStatusCompleted,
			check: func(t *testing.T, taskMsg TaskNotificationMessage) {
				t.Helper()
				require.Len(t, taskMsg.ResourceLinks, 2)

				first := taskMsg.ResourceLinks[0]
				assert.Equal(t, "file:///tmp/report.pdf", first.URI)
				assert.Equal(t, "report.pdf", first.Name)
				assert.Equal(t, "Q3 Report", first.Title)
				assert.Equal(t, "Quarterly numbers", first.Description)
				assert.Equal(t, "application/pdf", first.MimeType)
				require.NotNil(t, first.Size)
				assert.Equal(t, 20481, *first.Size)
				assert.Equal(t, []interface{}{"user"},
					first.Annotations["audience"])

				// A zero-byte link must stay distinguishable from an absent
				// size, which is why Size is a pointer.
				second := taskMsg.ResourceLinks[1]
				require.NotNil(t, second.Size)
				assert.Equal(t, 0, *second.Size)
				assert.Empty(t, second.Title)
			},
		},
		{
			name: "failed without usage",
			input: `{
				"type": "system",
				"subtype": "task_notification",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0TH",
				"status": "failed",
				"output_file": "/tmp/claude-task-output-failed.md",
				"summary": "Checks failed",
				"uuid": "550e8400-e29b-41d4-a716-446655440019",
				"session_id": "sess_task_123"
			}`,
			wantStatus: TaskNotificationStatusFailed,
			check: func(t *testing.T, taskMsg TaskNotificationMessage) {
				t.Helper()
				assert.Empty(t, taskMsg.ToolUseID)
				assert.Nil(t, taskMsg.Usage)
				assert.Nil(t, taskMsg.SkipTranscript)
				assert.Nil(t, taskMsg.ResourceLinks)
			},
		},
		{
			name: "stopped without usage",
			input: `{
				"type": "system",
				"subtype": "task_notification",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0TI",
				"status": "stopped",
				"output_file": "/tmp/claude-task-output-stopped.md",
				"summary": "Task stopped by request",
				"uuid": "550e8400-e29b-41d4-a716-446655440020",
				"session_id": "sess_task_123"
			}`,
			wantStatus: TaskNotificationStatusStopped,
			check: func(t *testing.T, taskMsg TaskNotificationMessage) {
				t.Helper()
				assert.Empty(t, taskMsg.ToolUseID)
				assert.Nil(t, taskMsg.Usage)
				assert.Nil(t, taskMsg.SkipTranscript)
				// An ordinary stop carries no machine-readable reason.
				assert.Empty(t, taskMsg.Reason)
			},
		},
		{
			name: "stopped by worker restart",
			input: `{
				"type": "system",
				"subtype": "task_notification",
				"task_id": "task_01J8Z8Y2X3K4M5N6P7Q8R9S0TL",
				"status": "stopped",
				"reason": "worker_restart",
				"output_file": "/tmp/claude-task-output-orphaned.md",
				"summary": "Task orphaned by a worker restart",
				"uuid": "550e8400-e29b-41d4-a716-446655440022",
				"session_id": "sess_task_123"
			}`,
			wantStatus: TaskNotificationStatusStopped,
			check: func(t *testing.T, taskMsg TaskNotificationMessage) {
				t.Helper()
				assert.Equal(t, TaskEndReasonWorkerRestart, taskMsg.Reason)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)

			taskMsg, ok := msg.(TaskNotificationMessage)
			require.True(t, ok, "expected TaskNotificationMessage")

			assert.Equal(t, "system", taskMsg.MessageType())
			assert.Equal(t, "system", taskMsg.Type)
			assert.Equal(t, "task_notification", taskMsg.Subtype)
			assert.NotEmpty(t, taskMsg.TaskID)
			assert.Equal(t, tt.wantStatus, taskMsg.Status)
			assert.NotEmpty(t, taskMsg.OutputFile)
			assert.NotEmpty(t, taskMsg.Summary)
			assert.NotEmpty(t, taskMsg.UUID)
			assert.Equal(t, "sess_task_123", taskMsg.SessionID)
			tt.check(t, taskMsg)
		})
	}
}

func TestParseMessageAPIRetry(t *testing.T) {
	tests := []struct {
		name            string
		input           string
		wantErrorStatus *int
		wantError       APIRetryError
		wantNoResponse  *APIRetryNoResponse
		wantUsageLimit  *APIRetryUsageLimit
	}{
		{
			name: "rate limit with HTTP status",
			input: `{
				"type": "system",
				"subtype": "api_retry",
				"attempt": 2,
				"max_retries": 5,
				"retry_delay_ms": 1500,
				"error_status": 429,
				"error": "rate_limit",
				"uuid": "550e8400-e29b-41d4-a716-446655440200",
				"session_id": "sess_misc_001"
			}`,
			wantErrorStatus: intPtr(429),
			wantError:       APIRetryErrorRateLimit,
		},
		{
			name: "connection error with null status",
			input: `{
				"type": "system",
				"subtype": "api_retry",
				"attempt": 1,
				"max_retries": 3,
				"retry_delay_ms": 250,
				"error_status": null,
				"error": "server_error",
				"uuid": "550e8400-e29b-41d4-a716-446655440201",
				"session_id": "sess_misc_001"
			}`,
			wantError: APIRetryErrorServerError,
		},
		{
			// A first-byte timeout. max_retries reads as this cause's own cap
			// (one retry) rather than the session budget the cases above
			// report, which is the reason the field exists.
			name: "no response within the first-byte window",
			input: `{
				"type": "system",
				"subtype": "api_retry",
				"attempt": 1,
				"max_retries": 1,
				"retry_delay_ms": 0,
				"error_status": null,
				"error": "server_error",
				"no_response": {
					"waited_ms": 60000,
					"retry_wait_ms": 120000
				},
				"uuid": "550e8400-e29b-41d4-a716-446655440202",
				"session_id": "sess_misc_001"
			}`,
			wantError: APIRetryErrorServerError,
			wantNoResponse: &APIRetryNoResponse{
				WaitedMs:    60000,
				RetryWaitMs: 120000,
			},
		},
		{
			name: "waiting on the usage limit to reset",
			input: `{
				"type": "system",
				"subtype": "api_retry",
				"attempt": 1,
				"max_retries": 10,
				"retry_delay_ms": 21600000,
				"error_status": 429,
				"error": "rate_limit",
				"usage_limit": {
					"rate_limit_type": "five_hour",
					"resets_at": 1797872972
				},
				"uuid": "550e8400-e29b-41d4-a716-446655440203",
				"session_id": "sess_misc_001"
			}`,
			wantErrorStatus: intPtr(429),
			wantError:       APIRetryErrorRateLimit,
			wantUsageLimit: &APIRetryUsageLimit{
				RateLimitType: RateLimitTypeFiveHour,
				ResetsAt:      1797872972,
			},
		},
		{
			// rate_limit_type is absent when the API didn't name a limit.
			name: "usage limit with no named limit",
			input: `{
				"type": "system",
				"subtype": "api_retry",
				"attempt": 1,
				"max_retries": 10,
				"retry_delay_ms": 60000,
				"error_status": 429,
				"error": "rate_limit",
				"usage_limit": {"resets_at": 1797872972},
				"uuid": "550e8400-e29b-41d4-a716-446655440204",
				"session_id": "sess_misc_001"
			}`,
			wantErrorStatus: intPtr(429),
			wantError:       APIRetryErrorRateLimit,
			wantUsageLimit:  &APIRetryUsageLimit{ResetsAt: 1797872972},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)

			retryMsg, ok := msg.(APIRetryMessage)
			require.True(t, ok, "expected APIRetryMessage")

			assert.Equal(t, "system", retryMsg.MessageType())
			assert.Equal(t, "api_retry", retryMsg.Subtype)
			assert.Equal(t, tt.wantError, retryMsg.Error)

			if tt.wantErrorStatus == nil {
				assert.Nil(t, retryMsg.ErrorStatus)
			} else {
				require.NotNil(t, retryMsg.ErrorStatus)
				assert.Equal(t, *tt.wantErrorStatus, *retryMsg.ErrorStatus)
			}

			// Absent for every retry cause but the first-byte timeout, so
			// nil is the signal that max_retries means the session budget.
			if tt.wantNoResponse == nil {
				assert.Nil(t, retryMsg.NoResponse)
			} else {
				require.NotNil(t, retryMsg.NoResponse)
				assert.Equal(t, *tt.wantNoResponse, *retryMsg.NoResponse)
			}
			assert.Equal(t, tt.wantUsageLimit, retryMsg.UsageLimit)
		})
	}
}

func TestParseMessageModelRefusalFallback(t *testing.T) {
	t.Run("full payload", func(t *testing.T) {
		input := `{
			"type": "system",
			"subtype": "model_refusal_fallback",
			"trigger": "refusal",
			"direction": "retry",
			"scope": "session",
			"original_model": "claude-opus-4-8",
			"fallback_model": "claude-sonnet-4-6",
			"request_id": "req_01HXYZ",
			"api_refusal_category": "cyber",
			"api_refusal_explanation": "declined for safety",
			"retracted_message_uuids": ["550e8400-e29b-41d4-a716-446655440300"],
			"refused_user_message_uuid": "550e8400-e29b-41d4-a716-446655440310",
			"content": "Retried on a fallback model.",
			"uuid": "550e8400-e29b-41d4-a716-446655440301",
			"session_id": "sess_refusal_001"
		}`

		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)

		fb, ok := msg.(ModelRefusalFallbackMessage)
		require.True(t, ok, "expected ModelRefusalFallbackMessage")
		assert.Equal(t, "system", fb.MessageType())
		assert.Equal(t, "model_refusal_fallback", fb.Subtype)
		assert.Equal(t, "refusal", fb.Trigger)
		assert.Equal(t, "retry", fb.Direction)
		assert.Equal(t, ModelRefusalFallbackScopeSession, fb.Scope)
		assert.Equal(t, "claude-opus-4-8", fb.OriginalModel)
		assert.Equal(t, "claude-sonnet-4-6", fb.FallbackModel)
		require.NotNil(t, fb.RequestID)
		assert.Equal(t, "req_01HXYZ", *fb.RequestID)
		require.NotNil(t, fb.APIRefusalCategory)
		assert.Equal(t, "cyber", *fb.APIRefusalCategory)
		require.NotNil(t, fb.APIRefusalExplanation)
		assert.Equal(t, "declined for safety", *fb.APIRefusalExplanation)
		assert.Equal(t, []string{"550e8400-e29b-41d4-a716-446655440300"}, fb.RetractedMessageUUIDs)
		require.NotNil(t, fb.RefusedUserMessageUUID)
		assert.Equal(t, "550e8400-e29b-41d4-a716-446655440310", *fb.RefusedUserMessageUUID)
	})

	t.Run("older CLI: null request_id, optional fields absent", func(t *testing.T) {
		input := `{
			"type": "system",
			"subtype": "model_refusal_fallback",
			"trigger": "refusal",
			"direction": "retry",
			"original_model": "claude-opus-4-8",
			"fallback_model": "claude-sonnet-4-6",
			"request_id": null,
			"content": "Retried on a fallback model.",
			"uuid": "550e8400-e29b-41d4-a716-446655440302",
			"session_id": "sess_refusal_002"
		}`

		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)

		fb, ok := msg.(ModelRefusalFallbackMessage)
		require.True(t, ok, "expected ModelRefusalFallbackMessage")
		assert.Nil(t, fb.RequestID)
		assert.Nil(t, fb.APIRefusalCategory)
		assert.Nil(t, fb.APIRefusalExplanation)
		assert.Nil(t, fb.RetractedMessageUUIDs)
		assert.Nil(t, fb.RefusedUserMessageUUID)
		assert.Empty(t, fb.Scope, "absent scope must stay empty so callers can apply the session default")
	})

	t.Run("local scope: subagent fallback leaves the session model alone", func(t *testing.T) {
		input := `{
			"type": "system",
			"subtype": "model_refusal_fallback",
			"trigger": "refusal",
			"direction": "retry",
			"scope": "local",
			"original_model": "claude-opus-4-8",
			"fallback_model": "claude-sonnet-4-6",
			"request_id": "req_01HXYZ2",
			"content": "Retried on a fallback model.",
			"uuid": "550e8400-e29b-41d4-a716-446655440303",
			"session_id": "sess_refusal_003"
		}`

		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)

		fb, ok := msg.(ModelRefusalFallbackMessage)
		require.True(t, ok, "expected ModelRefusalFallbackMessage")
		assert.Equal(t, ModelRefusalFallbackScopeLocal, fb.Scope)
	})
}

func TestParseMessageModelRefusalNoFallback(t *testing.T) {
	t.Run("full payload", func(t *testing.T) {
		input := `{
			"type": "system",
			"subtype": "model_refusal_no_fallback",
			"original_model": "claude-opus-4-8",
			"request_id": "req_01NOFB",
			"api_refusal_category": "cyber",
			"api_refusal_explanation": "declined for safety",
			"refused_user_message_uuid": "550e8400-e29b-41d4-a716-446655440500",
			"content": "The model declined and no fallback was configured.",
			"uuid": "550e8400-e29b-41d4-a716-446655440501",
			"session_id": "sess_nofb_001"
		}`

		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)

		nf, ok := msg.(ModelRefusalNoFallbackMessage)
		require.True(t, ok, "expected ModelRefusalNoFallbackMessage")
		assert.Equal(t, "system", nf.MessageType())
		assert.Equal(t, "model_refusal_no_fallback", nf.Subtype)
		assert.Equal(t, "claude-opus-4-8", nf.OriginalModel)
		require.NotNil(t, nf.RequestID)
		assert.Equal(t, "req_01NOFB", *nf.RequestID)
		require.NotNil(t, nf.APIRefusalCategory)
		assert.Equal(t, "cyber", *nf.APIRefusalCategory)
		require.NotNil(t, nf.APIRefusalExplanation)
		assert.Equal(t, "declined for safety", *nf.APIRefusalExplanation)
		require.NotNil(t, nf.RefusedUserMessageUUID)
		assert.Equal(t, "550e8400-e29b-41d4-a716-446655440500", *nf.RefusedUserMessageUUID)
		assert.Equal(t, "sess_nofb_001", nf.SessionID)
	})

	t.Run("older CLI: null request_id, optional fields absent", func(t *testing.T) {
		input := `{
			"type": "system",
			"subtype": "model_refusal_no_fallback",
			"original_model": "claude-opus-4-8",
			"request_id": null,
			"content": "The model declined and no fallback was configured.",
			"uuid": "550e8400-e29b-41d4-a716-446655440502",
			"session_id": "sess_nofb_002"
		}`

		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)

		nf, ok := msg.(ModelRefusalNoFallbackMessage)
		require.True(t, ok, "expected ModelRefusalNoFallbackMessage")
		assert.Nil(t, nf.RequestID)
		assert.Nil(t, nf.APIRefusalCategory)
		assert.Nil(t, nf.APIRefusalExplanation)
		assert.Nil(t, nf.RefusedUserMessageUUID)
	})
}

func TestParseMessageAssistantSupersedes(t *testing.T) {
	input := `{
		"type": "assistant",
		"uuid": "550e8400-e29b-41d4-a716-446655440400",
		"session_id": "sess_refusal_003",
		"message": {"role": "assistant", "content": []},
		"parent_tool_use_id": null,
		"supersedes": ["550e8400-e29b-41d4-a716-446655440401", "550e8400-e29b-41d4-a716-446655440402"]
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	am, ok := msg.(AssistantMessage)
	require.True(t, ok, "expected AssistantMessage")
	assert.Equal(t, []string{
		"550e8400-e29b-41d4-a716-446655440401",
		"550e8400-e29b-41d4-a716-446655440402",
	}, am.Supersedes)
}

func TestParseMessageElicitationComplete(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "elicitation_complete",
		"mcp_server_name": "github",
		"elicitation_id": "elic_01HXYZ",
		"uuid": "550e8400-e29b-41d4-a716-446655440210",
		"session_id": "sess_misc_002"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	elicMsg, ok := msg.(ElicitationCompleteMessage)
	require.True(t, ok, "expected ElicitationCompleteMessage")

	assert.Equal(t, "system", elicMsg.MessageType())
	assert.Equal(t, "elicitation_complete", elicMsg.Subtype)
	assert.Equal(t, "github", elicMsg.MCPServerName)
	assert.Equal(t, "elic_01HXYZ", elicMsg.ElicitationID)
	assert.Equal(t, "sess_misc_002", elicMsg.SessionID)
}

func TestParseMessageFilesPersisted(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantFiles  int
		wantFailed int
	}{
		{
			name: "successes and failures",
			input: `{
				"type": "system",
				"subtype": "files_persisted",
				"files": [
					{ "filename": "a.txt", "file_id": "file_001" },
					{ "filename": "b.txt", "file_id": "file_002" }
				],
				"failed": [
					{ "filename": "c.txt", "error": "io error" }
				],
				"processed_at": "2026-04-25T18:30:00Z",
				"uuid": "550e8400-e29b-41d4-a716-446655440220",
				"session_id": "sess_misc_003"
			}`,
			wantFiles:  2,
			wantFailed: 1,
		},
		{
			name: "only successes",
			input: `{
				"type": "system",
				"subtype": "files_persisted",
				"files": [
					{ "filename": "only.txt", "file_id": "file_010" }
				],
				"failed": [],
				"processed_at": "2026-04-25T18:31:00Z",
				"uuid": "550e8400-e29b-41d4-a716-446655440221",
				"session_id": "sess_misc_003"
			}`,
			wantFiles:  1,
			wantFailed: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)

			fpMsg, ok := msg.(FilesPersistedEvent)
			require.True(t, ok, "expected FilesPersistedEvent")

			assert.Equal(t, "system", fpMsg.MessageType())
			assert.Equal(t, "files_persisted", fpMsg.Subtype)
			assert.Len(t, fpMsg.Files, tt.wantFiles)
			assert.Len(t, fpMsg.Failed, tt.wantFailed)
			assert.NotEmpty(t, fpMsg.ProcessedAt)
			if tt.wantFiles > 0 {
				assert.NotEmpty(t, fpMsg.Files[0].Filename)
				assert.NotEmpty(t, fpMsg.Files[0].FileID)
			}
			if tt.wantFailed > 0 {
				assert.NotEmpty(t, fpMsg.Failed[0].Filename)
				assert.NotEmpty(t, fpMsg.Failed[0].Error)
			}
		})
	}
}

func TestParseMessageLocalCommandOutput(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "local_command_output",
		"content": "Usage: 1234 tokens this turn",
		"uuid": "550e8400-e29b-41d4-a716-446655440230",
		"session_id": "sess_misc_004"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	cmdMsg, ok := msg.(LocalCommandOutputMessage)
	require.True(t, ok, "expected LocalCommandOutputMessage")

	assert.Equal(t, "system", cmdMsg.MessageType())
	assert.Equal(t, "local_command_output", cmdMsg.Subtype)
	assert.Equal(t, "Usage: 1234 tokens this turn", cmdMsg.Content)
	assert.Equal(t, "sess_misc_004", cmdMsg.SessionID)
}

func TestParseMessageMemoryRecall(t *testing.T) {
	tests := []struct {
		name             string
		input            string
		wantMode         MemoryRecallMode
		wantEntries      int
		wantContentEntry int // index of entry expected to have non-empty content; -1 = none
	}{
		{
			name: "select mode without content",
			input: `{
				"type": "system",
				"subtype": "memory_recall",
				"mode": "select",
				"memories": [
					{ "path": "/memo/a.md", "scope": "personal" },
					{ "path": "/memo/b.md", "scope": "team" }
				],
				"uuid": "550e8400-e29b-41d4-a716-446655440240",
				"session_id": "sess_misc_005"
			}`,
			wantMode:         MemoryRecallModeSelect,
			wantEntries:      2,
			wantContentEntry: -1,
		},
		{
			name: "synthesize mode with content",
			input: `{
				"type": "system",
				"subtype": "memory_recall",
				"mode": "synthesize",
				"memories": [
					{ "path": "<synthesis:/memo>", "scope": "team", "content": "Distilled paragraph." }
				],
				"uuid": "550e8400-e29b-41d4-a716-446655440241",
				"session_id": "sess_misc_005"
			}`,
			wantMode:         MemoryRecallModeSynthesize,
			wantEntries:      1,
			wantContentEntry: 0,
		},
		{
			name: "select mode with organization scope",
			input: `{
				"type": "system",
				"subtype": "memory_recall",
				"mode": "select",
				"memories": [
					{ "path": "https://memories.example.com/org/policy.md", "scope": "organization", "content": "Org-wide policy body." }
				],
				"uuid": "550e8400-e29b-41d4-a716-446655440242",
				"session_id": "sess_misc_005"
			}`,
			wantMode:         MemoryRecallModeSelect,
			wantEntries:      1,
			wantContentEntry: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)

			recallMsg, ok := msg.(MemoryRecallMessage)
			require.True(t, ok, "expected MemoryRecallMessage")

			assert.Equal(t, "system", recallMsg.MessageType())
			assert.Equal(t, "memory_recall", recallMsg.Subtype)
			assert.Equal(t, tt.wantMode, recallMsg.Mode)
			assert.Len(t, recallMsg.Memories, tt.wantEntries)

			for i, entry := range recallMsg.Memories {
				assert.NotEmpty(t, entry.Path)
				assert.NotEmpty(t, string(entry.Scope))
				if i == tt.wantContentEntry {
					assert.NotEmpty(t, entry.Content)
				} else {
					assert.Empty(t, entry.Content)
				}
			}
		})
	}
}

func TestMemoryRecallEntryOrganizationScopeRoundTrip(t *testing.T) {
	in := MemoryRecallMessage{
		Type:      "system",
		Subtype:   "memory_recall",
		Mode:      MemoryRecallModeSelect,
		Memories:  []MemoryRecallEntry{{Path: "https://memories.example.com/org/policy.md", Scope: MemoryScopeOrganization, Content: "Org-wide policy body."}},
		UUID:      "550e8400-e29b-41d4-a716-446655440243",
		SessionID: "sess_misc_006",
	}

	data, err := json.Marshal(in)
	require.NoError(t, err)

	parsed, err := ParseMessage(data)
	require.NoError(t, err)

	out, ok := parsed.(MemoryRecallMessage)
	require.True(t, ok)
	require.Len(t, out.Memories, 1)
	assert.Equal(t, MemoryScopeOrganization, out.Memories[0].Scope)
	assert.Equal(t, "organization", string(out.Memories[0].Scope))
	assert.Equal(t, "https://memories.example.com/org/policy.md", out.Memories[0].Path)
	assert.Equal(t, "Org-wide policy body.", out.Memories[0].Content)
}

func TestParseMessageMirrorError(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		wantSubpath string
	}{
		{
			name: "with subpath",
			input: `{
				"type": "system",
				"subtype": "mirror_error",
				"error": "store unavailable",
				"key": {
					"projectKey": "proj_001",
					"sessionId": "sess_xyz",
					"subpath": "transcript/v1"
				},
				"uuid": "550e8400-e29b-41d4-a716-446655440250",
				"session_id": "sess_misc_006"
			}`,
			wantSubpath: "transcript/v1",
		},
		{
			name: "without subpath",
			input: `{
				"type": "system",
				"subtype": "mirror_error",
				"error": "timeout after 3 retries",
				"key": {
					"projectKey": "proj_002",
					"sessionId": "sess_uvw"
				},
				"uuid": "550e8400-e29b-41d4-a716-446655440251",
				"session_id": "sess_misc_006"
			}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)

			mirMsg, ok := msg.(MirrorErrorMessage)
			require.True(t, ok, "expected MirrorErrorMessage")

			assert.Equal(t, "system", mirMsg.MessageType())
			assert.Equal(t, "mirror_error", mirMsg.Subtype)
			assert.NotEmpty(t, mirMsg.Error)
			assert.NotEmpty(t, mirMsg.Key.ProjectKey)
			assert.NotEmpty(t, mirMsg.Key.SessionID)
			assert.Equal(t, tt.wantSubpath, mirMsg.Key.Subpath)
		})
	}
}

func TestParseMessagePermissionDenied(t *testing.T) {
	t.Run("all optional fields present", func(t *testing.T) {
		input := `{
			"type": "system",
			"subtype": "permission_denied",
			"tool_name": "Bash",
			"tool_use_id": "toolu_01abc",
			"agent_id": "agent_123",
			"decision_reason_type": "classifier",
			"decision_reason": "Command accesses a protected path",
			"message": "Permission denied",
			"uuid": "550e8400-e29b-41d4-a716-446655440252",
			"session_id": "sess_misc_007"
		}`

		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)

		deniedMsg, ok := msg.(PermissionDeniedMessage)
		require.True(t, ok, "expected PermissionDeniedMessage")

		assert.Equal(t, "system", deniedMsg.MessageType())
		assert.Equal(t, "permission_denied", deniedMsg.Subtype)
		assert.Equal(t, "Bash", deniedMsg.ToolName)
		assert.Equal(t, "toolu_01abc", deniedMsg.ToolUseID)
		assert.Equal(t, "agent_123", deniedMsg.AgentID)
		assert.Equal(t, "classifier", deniedMsg.DecisionReasonType)
		assert.Equal(t, "Command accesses a protected path", deniedMsg.DecisionReason)
		assert.Equal(t, "Permission denied", deniedMsg.Message)
	})

	t.Run("optionals omitted for top-level call", func(t *testing.T) {
		input := `{
			"type": "system",
			"subtype": "permission_denied",
			"tool_name": "Read",
			"tool_use_id": "toolu_02def",
			"message": "Tool use denied",
			"uuid": "550e8400-e29b-41d4-a716-446655440253",
			"session_id": "sess_misc_008"
		}`

		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)

		deniedMsg, ok := msg.(PermissionDeniedMessage)
		require.True(t, ok, "expected PermissionDeniedMessage")

		assert.Equal(t, "system", deniedMsg.MessageType())
		assert.Equal(t, "permission_denied", deniedMsg.Subtype)
		assert.Equal(t, "Read", deniedMsg.ToolName)
		assert.Equal(t, "toolu_02def", deniedMsg.ToolUseID)
		assert.Empty(t, deniedMsg.AgentID)
		assert.Empty(t, deniedMsg.DecisionReasonType)
		assert.Empty(t, deniedMsg.DecisionReason)
		assert.Equal(t, "Tool use denied", deniedMsg.Message)
		assert.Equal(t, "550e8400-e29b-41d4-a716-446655440253", deniedMsg.UUID)
		assert.Equal(t, "sess_misc_008", deniedMsg.SessionID)
	})

	t.Run("marshal back omits absent optionals", func(t *testing.T) {
		msg := PermissionDeniedMessage{
			Type:      "system",
			Subtype:   "permission_denied",
			ToolName:  "Bash",
			ToolUseID: "toolu_03ghi",
			Message:   "Permission denied",
			UUID:      "550e8400-e29b-41d4-a716-446655440254",
			SessionID: "sess_misc_009",
		}

		data, err := json.Marshal(msg)
		require.NoError(t, err)

		assert.NotContains(t, string(data), `"agent_id"`)
		assert.NotContains(t, string(data), `"decision_reason_type"`)
		assert.NotContains(t, string(data), `"decision_reason"`)
	})
}

func TestParseMessageNotification(t *testing.T) {
	tests := []struct {
		name          string
		input         string
		wantPriority  NotificationPriority
		wantColor     string
		wantTimeoutMS *int
	}{
		{
			name: "low with no optional fields",
			input: `{
				"type": "system",
				"subtype": "notification",
				"key": "low_test",
				"text": "low priority message",
				"priority": "low",
				"uuid": "550e8400-e29b-41d4-a716-446655440260",
				"session_id": "sess_misc_007"
			}`,
			wantPriority: NotificationPriorityLow,
		},
		{
			name: "medium with color and timeout",
			input: `{
				"type": "system",
				"subtype": "notification",
				"key": "medium_test",
				"text": "medium priority message",
				"priority": "medium",
				"color": "#ffaa00",
				"timeout_ms": 5000,
				"uuid": "550e8400-e29b-41d4-a716-446655440261",
				"session_id": "sess_misc_007"
			}`,
			wantPriority:  NotificationPriorityMedium,
			wantColor:     "#ffaa00",
			wantTimeoutMS: intPtr(5000),
		},
		{
			name: "high",
			input: `{
				"type": "system",
				"subtype": "notification",
				"key": "high_test",
				"text": "high priority",
				"priority": "high",
				"uuid": "550e8400-e29b-41d4-a716-446655440262",
				"session_id": "sess_misc_007"
			}`,
			wantPriority: NotificationPriorityHigh,
		},
		{
			name: "immediate",
			input: `{
				"type": "system",
				"subtype": "notification",
				"key": "immediate_test",
				"text": "act now",
				"priority": "immediate",
				"uuid": "550e8400-e29b-41d4-a716-446655440263",
				"session_id": "sess_misc_007"
			}`,
			wantPriority: NotificationPriorityImmediate,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)

			notifMsg, ok := msg.(NotificationMessage)
			require.True(t, ok, "expected NotificationMessage")

			assert.Equal(t, "system", notifMsg.MessageType())
			assert.Equal(t, "notification", notifMsg.Subtype)
			assert.NotEmpty(t, notifMsg.Key)
			assert.NotEmpty(t, notifMsg.Text)
			assert.Equal(t, tt.wantPriority, notifMsg.Priority)
			assert.Equal(t, tt.wantColor, notifMsg.Color)

			if tt.wantTimeoutMS == nil {
				assert.Nil(t, notifMsg.TimeoutMS)
			} else {
				require.NotNil(t, notifMsg.TimeoutMS)
				assert.Equal(t, *tt.wantTimeoutMS, *notifMsg.TimeoutMS)
			}
		})
	}
}

func TestParseMessagePluginInstall(t *testing.T) {
	cases := []struct {
		status PluginInstallStatus
		name   string
		err    string
	}{
		{status: PluginInstallStatusStarted},
		{status: PluginInstallStatusInstalled, name: "marketplace-foo"},
		{status: PluginInstallStatusFailed, name: "marketplace-bar", err: "checksum mismatch"},
		{status: PluginInstallStatusCompleted},
	}

	for i, c := range cases {
		t.Run(string(c.status), func(t *testing.T) {
			body := `"status":"` + string(c.status) + `"`
			if c.name != "" {
				body += `,"name":"` + c.name + `"`
			}
			if c.err != "" {
				body += `,"error":"` + c.err + `"`
			}
			input := `{
				"type": "system",
				"subtype": "plugin_install",
				` + body + `,
				"uuid": "550e8400-e29b-41d4-a716-44665544027` + string(rune('0'+i)) + `",
				"session_id": "sess_misc_008"
			}`

			msg, err := ParseMessage([]byte(input))
			require.NoError(t, err)

			plugMsg, ok := msg.(PluginInstallMessage)
			require.True(t, ok, "expected PluginInstallMessage")

			assert.Equal(t, "system", plugMsg.MessageType())
			assert.Equal(t, "plugin_install", plugMsg.Subtype)
			assert.Equal(t, c.status, plugMsg.Status)
			assert.Equal(t, c.name, plugMsg.Name)
			assert.Equal(t, c.err, plugMsg.Error)
		})
	}
}

func TestParseMessageSessionStateChanged(t *testing.T) {
	for _, state := range []SessionState{SessionStateIdle, SessionStateRunning, SessionStateRequiresAction} {
		t.Run(string(state), func(t *testing.T) {
			input := `{
				"type": "system",
				"subtype": "session_state_changed",
				"state": "` + string(state) + `",
				"uuid": "550e8400-e29b-41d4-a716-446655440290",
				"session_id": "sess_misc_009"
			}`

			msg, err := ParseMessage([]byte(input))
			require.NoError(t, err)

			stateMsg, ok := msg.(SessionStateChangedMessage)
			require.True(t, ok, "expected SessionStateChangedMessage")

			assert.Equal(t, "system", stateMsg.MessageType())
			assert.Equal(t, "session_state_changed", stateMsg.Subtype)
			assert.Equal(t, state, stateMsg.State)
		})
	}
}

func TestParseMessageConversationReset(t *testing.T) {
	input := `{
		"type": "conversation_reset",
		"new_conversation_id": "conv_9f00",
		"uuid": "550e8400-e29b-41d4-a716-446655440600",
		"session_id": "sess_reset_001"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	reset, ok := msg.(ConversationResetMessage)
	require.True(t, ok, "expected ConversationResetMessage")

	assert.Equal(t, "conversation_reset", reset.MessageType())
	assert.Equal(t, "conv_9f00", reset.NewConversationID)
	assert.Equal(t, "sess_reset_001", reset.SessionID)
}

func TestParseMessageConversationResetTrigger(t *testing.T) {
	msg, err := ParseMessage([]byte(`{
		"type": "conversation_reset",
		"new_conversation_id": "conv_9f01",
		"uuid": "550e8400-e29b-41d4-a716-446655440601",
		"session_id": "sess_reset_002",
		"trigger": "clear",
		"user_message_uuid": "550e8400-e29b-41d4-a716-446655440602",
		"timestamp": "2026-10-05T18:15:52.814Z"
	}`))
	require.NoError(t, err)

	reset := msg.(ConversationResetMessage)
	assert.Equal(t, ConversationResetTriggerClear, reset.Trigger)
	assert.Equal(t, "550e8400-e29b-41d4-a716-446655440602", reset.UserMessageUUID)
	assert.Equal(t, "2026-10-05T18:15:52.814Z", reset.Timestamp)

	// An unknown trigger from a newer CLI must still decode.
	msg, err = ParseMessage([]byte(`{
		"type": "conversation_reset",
		"new_conversation_id": "conv_9f02",
		"uuid": "550e8400-e29b-41d4-a716-446655440603",
		"session_id": "sess_reset_002",
		"trigger": "some_future_flow"
	}`))
	require.NoError(t, err)
	reset = msg.(ConversationResetMessage)
	assert.Equal(t, ConversationResetTrigger("some_future_flow"), reset.Trigger)
	assert.Empty(t, reset.UserMessageUUID)
}

func TestParseMessageActiveGoal(t *testing.T) {
	input := `{
		"type": "active_goal",
		"value": {
			"condition": "all tests pass",
			"iterations": 3,
			"set_at": 1710000000,
			"tokens_at_start": 4096,
			"last_reason": "two tests still red"
		},
		"uuid": "550e8400-e29b-41d4-a716-446655440300",
		"session_id": "sess_goal_001"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	goalMsg, ok := msg.(ActiveGoalMessage)
	require.True(t, ok, "expected ActiveGoalMessage")

	assert.Equal(t, "active_goal", goalMsg.MessageType())
	require.NotNil(t, goalMsg.Value)
	assert.Equal(t, "all tests pass", goalMsg.Value.Condition)
	assert.Equal(t, 3, goalMsg.Value.Iterations)
	assert.Equal(t, int64(1710000000), goalMsg.Value.SetAt)
	assert.Equal(t, 4096, goalMsg.Value.TokensAtStart)
	assert.Equal(t, "two tests still red", goalMsg.Value.LastReason)
	assert.Equal(t, "sess_goal_001", goalMsg.SessionID)
}

func TestParseMessageActiveGoalCleared(t *testing.T) {
	input := `{
		"type": "active_goal",
		"value": null,
		"uuid": "550e8400-e29b-41d4-a716-446655440301",
		"session_id": "sess_goal_002"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	goalMsg, ok := msg.(ActiveGoalMessage)
	require.True(t, ok, "expected ActiveGoalMessage")
	assert.Nil(t, goalMsg.Value, "cleared goal carries a null value")
}

func TestParseMessageControlRequestProgressStarted(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "control_request_progress",
		"request_id": "req_42",
		"status": "started",
		"uuid": "550e8400-e29b-41d4-a716-446655440500",
		"session_id": "sess_crp_001"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	prog, ok := msg.(ControlRequestProgressMessage)
	require.True(t, ok, "expected ControlRequestProgressMessage")

	assert.Equal(t, "system", prog.MessageType())
	assert.Equal(t, "control_request_progress", prog.Subtype)
	assert.Equal(t, "req_42", prog.RequestID)
	assert.Equal(t, ControlRequestProgressStarted, prog.Status)
	assert.Nil(t, prog.Attempt, "started carries no retry counters")
	assert.Nil(t, prog.ErrorStatus)
}

func TestParseMessageControlRequestProgressAPIRetry(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "control_request_progress",
		"request_id": "req_42",
		"status": "api_retry",
		"attempt": 2,
		"max_retries": 5,
		"retry_delay_ms": 1000,
		"error_status": 529,
		"uuid": "550e8400-e29b-41d4-a716-446655440501",
		"session_id": "sess_crp_002"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	prog, ok := msg.(ControlRequestProgressMessage)
	require.True(t, ok, "expected ControlRequestProgressMessage")

	assert.Equal(t, ControlRequestProgressAPIRetry, prog.Status)
	require.NotNil(t, prog.Attempt)
	assert.Equal(t, 2, *prog.Attempt)
	require.NotNil(t, prog.MaxRetries)
	assert.Equal(t, 5, *prog.MaxRetries)
	require.NotNil(t, prog.RetryDelayMs)
	assert.Equal(t, 1000, *prog.RetryDelayMs)
	require.NotNil(t, prog.ErrorStatus)
	assert.Equal(t, 529, *prog.ErrorStatus)
}

func TestParseMessageBackgroundTasksChanged(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "background_tasks_changed",
		"tasks": [
			{"task_id": "t1", "task_type": "agent", "description": "run the suite"},
			{"task_id": "t2", "task_type": "shell", "description": "tail logs"}
		],
		"uuid": "550e8400-e29b-41d4-a716-446655440400",
		"session_id": "sess_bg_001"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	bgMsg, ok := msg.(BackgroundTasksChangedMessage)
	require.True(t, ok, "expected BackgroundTasksChangedMessage")

	assert.Equal(t, "system", bgMsg.MessageType())
	assert.Equal(t, "background_tasks_changed", bgMsg.Subtype)
	require.Len(t, bgMsg.Tasks, 2)
	assert.Equal(t, "t1", bgMsg.Tasks[0].TaskID)
	assert.Equal(t, "agent", bgMsg.Tasks[0].TaskType)
	assert.Equal(t, "run the suite", bgMsg.Tasks[0].Description)
	assert.Equal(t, "t2", bgMsg.Tasks[1].TaskID)
	assert.Equal(t, "sess_bg_001", bgMsg.SessionID)
}

func TestParseMessageBackgroundTasksChangedEmpty(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "background_tasks_changed",
		"tasks": [],
		"uuid": "550e8400-e29b-41d4-a716-446655440401",
		"session_id": "sess_bg_002"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	bgMsg, ok := msg.(BackgroundTasksChangedMessage)
	require.True(t, ok, "expected BackgroundTasksChangedMessage")
	assert.Empty(t, bgMsg.Tasks, "empty task set clears all background work")
}

func TestParseMessageThinkingTokens(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "thinking_tokens",
		"estimated_tokens": 1234,
		"estimated_tokens_delta": 56,
		"uuid": "550e8400-e29b-41d4-a716-4466554402B0",
		"session_id": "sess_misc_011"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	thinkingMsg, ok := msg.(ThinkingTokensMessage)
	require.True(t, ok, "expected ThinkingTokensMessage")

	assert.Equal(t, "system", thinkingMsg.MessageType())
	assert.Equal(t, "system", thinkingMsg.Type)
	assert.Equal(t, "thinking_tokens", thinkingMsg.Subtype)
	assert.Equal(t, int64(1234), thinkingMsg.EstimatedTokens)
	assert.Equal(t, int64(56), thinkingMsg.EstimatedTokensDelta)
	assert.Equal(t, "550e8400-e29b-41d4-a716-4466554402B0", thinkingMsg.UUID)
	assert.Equal(t, "sess_misc_011", thinkingMsg.SessionID)
}

func TestThinkingTokensMessageRoundTrip(t *testing.T) {
	want := ThinkingTokensMessage{
		Type:                 "system",
		Subtype:              "thinking_tokens",
		EstimatedTokens:      1234,
		EstimatedTokensDelta: 56,
		UUID:                 "550e8400-e29b-41d4-a716-4466554402B1",
		SessionID:            "sess_misc_011",
	}

	data, err := json.Marshal(want)
	require.NoError(t, err)

	msg, err := ParseMessage(data)
	require.NoError(t, err)

	got, ok := msg.(ThinkingTokensMessage)
	require.True(t, ok, "expected ThinkingTokensMessage")
	assert.Equal(t, want, got)
}

func TestParseMessageWorkerShuttingDown(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "worker_shutting_down",
		"reason": "host_exit",
		"uuid": "550e8400-e29b-41d4-a716-4466554402C0",
		"session_id": "sess_misc_012"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	shutdownMsg, ok := msg.(WorkerShuttingDownMessage)
	require.True(t, ok, "expected WorkerShuttingDownMessage")

	assert.Equal(t, "system", shutdownMsg.MessageType())
	assert.Equal(t, "system", shutdownMsg.Type)
	assert.Equal(t, "worker_shutting_down", shutdownMsg.Subtype)
	assert.Equal(t, "host_exit", shutdownMsg.Reason)
	assert.Equal(t, "550e8400-e29b-41d4-a716-4466554402C0", shutdownMsg.UUID)
	assert.Equal(t, "sess_misc_012", shutdownMsg.SessionID)
}

// TestParseMessageSessionWritesLost covers the system subtype v0.3.319 adds
// (sdk.d.ts L6272). Codes and kinds are open sets, so an unknown value must
// still decode rather than fail the frame.
func TestParseMessageSessionWritesLost(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  SessionWritesLostMessage
	}{
		{
			name: "transcript and config",
			input: `{
				"type": "system",
				"subtype": "session_writes_lost",
				"error_code": "ENOSPC",
				"lost": ["transcript", "global_config"],
				"transcript_session_ids": ["sess_old", "sess_new"],
				"uuid": "550e8400-e29b-41d4-a716-4466554402D0",
				"session_id": "sess_new"
			}`,
			want: SessionWritesLostMessage{
				Type:      "system",
				Subtype:   "session_writes_lost",
				ErrorCode: SessionWritesLostENOSPC,
				Lost: []SessionWritesLostKind{
					SessionWritesLostTranscript,
					SessionWritesLostGlobalConfig,
				},
				TranscriptSessionIDs: []string{"sess_old", "sess_new"},
				UUID:                 "550e8400-e29b-41d4-a716-4466554402D0",
				SessionID:            "sess_new",
			},
		},
		{
			name: "config only, no transcript ids",
			input: `{
				"type": "system",
				"subtype": "session_writes_lost",
				"error_code": "EDQUOT",
				"lost": ["global_config"],
				"uuid": "u1",
				"session_id": "s1"
			}`,
			want: SessionWritesLostMessage{
				Type:      "system",
				Subtype:   "session_writes_lost",
				ErrorCode: SessionWritesLostEDQUOT,
				Lost:      []SessionWritesLostKind{SessionWritesLostGlobalConfig},
				UUID:      "u1",
				SessionID: "s1",
			},
		},
		{
			name: "unknown code and kind",
			input: `{
				"type": "system",
				"subtype": "session_writes_lost",
				"error_code": "EROFS",
				"lost": ["plans"],
				"uuid": "u2",
				"session_id": "s2"
			}`,
			want: SessionWritesLostMessage{
				Type:      "system",
				Subtype:   "session_writes_lost",
				ErrorCode: "EROFS",
				Lost:      []SessionWritesLostKind{"plans"},
				UUID:      "u2",
				SessionID: "s2",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)

			got, ok := msg.(SessionWritesLostMessage)
			require.True(t, ok, "expected SessionWritesLostMessage, got %T", msg)
			assert.Equal(t, "system", got.MessageType())
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParseMessageInformational(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "informational",
		"content": "hook blocked the prompt",
		"level": "warning",
		"tool_use_id": "toolu_01",
		"prevent_continuation": true,
		"uuid": "550e8400-e29b-41d4-a716-4466554402D0",
		"session_id": "sess_misc_013"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	infoMsg, ok := msg.(InformationalMessage)
	require.True(t, ok, "expected InformationalMessage")

	assert.Equal(t, "system", infoMsg.MessageType())
	assert.Equal(t, "informational", infoMsg.Subtype)
	assert.Equal(t, "hook blocked the prompt", infoMsg.Content)
	assert.Equal(t, InformationalLevelWarning, infoMsg.Level)
	assert.Equal(t, "toolu_01", infoMsg.ToolUseID)
	assert.True(t, infoMsg.PreventContinuation)
	assert.Equal(t, "550e8400-e29b-41d4-a716-4466554402D0", infoMsg.UUID)
	assert.Equal(t, "sess_misc_013", infoMsg.SessionID)
}

func TestInformationalMessageOmitempty(t *testing.T) {
	data, err := json.Marshal(InformationalMessage{
		Type:    "system",
		Subtype: "informational",
		Content: "compacting",
		Level:   InformationalLevelInfo,
	})
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))
	assert.NotContains(t, got, "tool_use_id")
	assert.NotContains(t, got, "prevent_continuation")
}

func TestParseMessageThinkingTokensZeroDelta(t *testing.T) {
	input := `{
		"type": "system",
		"subtype": "thinking_tokens",
		"estimated_tokens": 1234,
		"estimated_tokens_delta": 0,
		"uuid": "550e8400-e29b-41d4-a716-4466554402B2",
		"session_id": "sess_misc_011"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	thinkingMsg, ok := msg.(ThinkingTokensMessage)
	require.True(t, ok, "expected ThinkingTokensMessage")
	assert.Equal(t, int64(0), thinkingMsg.EstimatedTokensDelta)

	data, err := json.Marshal(thinkingMsg)
	require.NoError(t, err)

	var got map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &got))
	assert.Contains(t, got, "estimated_tokens_delta")
	assert.Equal(t, float64(0), got["estimated_tokens_delta"])
}

func TestParseMessageStatus(t *testing.T) {
	tests := []struct {
		name               string
		input              string
		wantStatusNil      bool
		wantStatus         SDKStatusValue
		wantPermissionMode PermissionMode
		wantCompactResult  CompactResult
		wantCompactError   string
	}{
		{
			name: "compacting with permission mode",
			input: `{
				"type": "system",
				"subtype": "status",
				"status": "compacting",
				"permissionMode": "acceptEdits",
				"uuid": "550e8400-e29b-41d4-a716-4466554402A0",
				"session_id": "sess_misc_010"
			}`,
			wantStatus:         SDKStatusCompacting,
			wantPermissionMode: PermissionModeAcceptEdits,
		},
		{
			name: "null status",
			input: `{
				"type": "system",
				"subtype": "status",
				"status": null,
				"uuid": "550e8400-e29b-41d4-a716-4466554402A1",
				"session_id": "sess_misc_010"
			}`,
			wantStatusNil: true,
		},
		{
			name: "compact failed with error",
			input: `{
				"type": "system",
				"subtype": "status",
				"status": "requesting",
				"compact_result": "failed",
				"compact_error": "context too large",
				"uuid": "550e8400-e29b-41d4-a716-4466554402A2",
				"session_id": "sess_misc_010"
			}`,
			wantStatus:        SDKStatusRequesting,
			wantCompactResult: CompactResultFailed,
			wantCompactError:  "context too large",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseMessage([]byte(tt.input))
			require.NoError(t, err)

			statusMsg, ok := msg.(StatusMessage)
			require.True(t, ok, "expected StatusMessage")

			assert.Equal(t, "system", statusMsg.MessageType())
			assert.Equal(t, "status", statusMsg.Subtype)

			if tt.wantStatusNil {
				assert.Nil(t, statusMsg.Status)
			} else {
				require.NotNil(t, statusMsg.Status)
				assert.Equal(t, tt.wantStatus, *statusMsg.Status)
			}
			assert.Equal(t, tt.wantPermissionMode, statusMsg.PermissionMode)
			assert.Equal(t, tt.wantCompactResult, statusMsg.CompactResult)
			assert.Equal(t, tt.wantCompactError, statusMsg.CompactError)
		})
	}
}

// TestParseMessageControlRequest tests parsing control requests.
func TestParseMessageControlRequest(t *testing.T) {
	input := `{
		"type": "control",
		"subtype": "initialize",
		"requestId": "req_1",
		"payload": {
			"hooks": {
				"PreToolUse": [{"matcher": "*"}]
			}
		}
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	ctrlReq, ok := msg.(ControlRequest)
	require.True(t, ok)

	assert.Equal(t, "control", ctrlReq.MessageType())
	assert.Equal(t, "initialize", ctrlReq.Subtype)
	assert.Equal(t, "req_1", ctrlReq.RequestID)
	assert.NotNil(t, ctrlReq.Payload)
}

// TestParseMessageControlResponse tests parsing control responses.
func TestParseMessageControlResponse(t *testing.T) {
	t.Run("success response", func(t *testing.T) {
		input := `{
			"type": "control",
			"requestId": "req_1",
			"result": {
				"status": "ok"
			}
		}`

		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)

		ctrlResp, ok := msg.(ControlResponse)
		require.True(t, ok)

		assert.Equal(t, "control", ctrlResp.MessageType())
		assert.Equal(t, "req_1", ctrlResp.RequestID)
		assert.NotNil(t, ctrlResp.Result)
		assert.Nil(t, ctrlResp.Error)
	})

	t.Run("error response", func(t *testing.T) {
		input := `{
			"type": "control",
			"requestId": "req_2",
			"error": {
				"code": "permission_denied",
				"message": "Tool execution denied"
			}
		}`

		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)

		ctrlResp, ok := msg.(ControlResponse)
		require.True(t, ok)

		require.NotNil(t, ctrlResp.Error)
		assert.Equal(t, "permission_denied", ctrlResp.Error.Code)
		assert.Equal(t, "Tool execution denied", ctrlResp.Error.Message)
	})
}

// TestParseMessageUnknownType tests handling of unknown message types.
func TestParseMessageUnknownType(t *testing.T) {
	input := `{
		"type": "unknown_type",
		"data": "something"
	}`

	msg, err := ParseMessage([]byte(input))
	assert.Error(t, err)
	assert.Nil(t, msg)

	var unknownErr *ErrUnknownMessageType
	assert.ErrorAs(t, err, &unknownErr)
	assert.Equal(t, "unknown_type", unknownErr.Type)
}

// TestParseMessageInvalidJSON tests handling of invalid JSON.
func TestParseMessageInvalidJSON(t *testing.T) {
	input := `{invalid json`

	msg, err := ParseMessage([]byte(input))
	assert.Error(t, err)
	assert.Nil(t, msg)
}

// TestAssistantMessageContentText tests content text extraction.
func TestAssistantMessageContentText(t *testing.T) {
	msg := AssistantMessage{
		Type: "assistant",
	}
	msg.Message.Content = []ContentBlock{
		{Type: "text", Text: "Hello "},
		{Type: "thinking", Text: "What should I say next?"},
		{Type: "text", Text: "world!"},
		{Type: "tool_use", ID: "toolu_123", Name: "some_tool"},
	}

	text := msg.ContentText()
	assert.Equal(t, "Hello world!", text)
}

// TestMessageRoundtrip tests serialization and parsing roundtrip.
func TestMessageRoundtrip(t *testing.T) {
	tests := []struct {
		name string
		msg  Message
	}{
		{
			name: "user message",
			msg: UserMessage{
				Type:      "user",
				SessionID: "sess_1",
			},
		},
		{
			name: "result message",
			msg: ResultMessage{
				Type:   "result",
				Status: "success",
				Result: "All done",
			},
		},
		{
			name: "stream event",
			msg: StreamEvent{
				Type:      "stream_event",
				Event:     "delta",
				Delta:     "text",
				Timestamp: time.Now(),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Serialize
			data, err := json.Marshal(tt.msg)
			require.NoError(t, err)

			// Parse
			parsed, err := ParseMessage(data)
			require.NoError(t, err)

			// Check type matches
			assert.Equal(t, tt.msg.MessageType(), parsed.MessageType())
		})
	}
}

// BenchmarkParseMessage benchmarks message parsing performance.
func BenchmarkParseMessage(b *testing.B) {
	input := []byte(`{
		"type": "assistant",
		"message": {
			"role": "assistant",
			"content": [
				{"type": "text", "text": "Hello world"}
			]
		}
	}`)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = ParseMessage(input)
	}
}

func intPtr(i int) *int { return &i }

func TestSDKControlResponseBodyPendingPermissionRequestsRoundTrip(t *testing.T) {
	pending := []SDKControlRequest{
		{
			Type:      "control_request",
			RequestID: "req-pending-1",
			Request: SDKControlRequestBody{
				Subtype:   "can_use_tool",
				ToolName:  "Bash",
				ToolUseID: "toolu_pending_1",
				Input:     map[string]interface{}{"command": "ls"},
			},
		},
		{
			Type:      "control_request",
			RequestID: "req-pending-2",
			Request: SDKControlRequestBody{
				Subtype:   "can_use_tool",
				ToolName:  "Edit",
				ToolUseID: "toolu_pending_2",
				Input:     map[string]interface{}{"file_path": "/tmp/x"},
			},
		},
	}

	for _, subtype := range []string{"success", "error"} {
		t.Run(subtype, func(t *testing.T) {
			body := SDKControlResponseBody{
				Subtype:                   subtype,
				RequestID:                 "req-init-1",
				PendingPermissionRequests: pending,
			}
			if subtype == "success" {
				body.Response = map[string]interface{}{"ok": true}
			} else {
				body.Error = "boom"
			}

			data, err := json.Marshal(body)
			require.NoError(t, err)

			var got map[string]interface{}
			require.NoError(t, json.Unmarshal(data, &got))

			assert.Equal(t, subtype, got["subtype"])
			assert.Equal(t, "req-init-1", got["request_id"])

			raw, ok := got["pending_permission_requests"].([]interface{})
			require.True(t, ok, "pending_permission_requests must be present on %q", subtype)
			require.Len(t, raw, 2)

			var decoded SDKControlResponseBody
			require.NoError(t, json.Unmarshal(data, &decoded))
			assert.Equal(t, pending, decoded.PendingPermissionRequests)
		})
	}
}

func TestSDKControlResponseBodyPendingPermissionRequestsOmitEmpty(t *testing.T) {
	for _, subtype := range []string{"success", "error"} {
		t.Run(subtype, func(t *testing.T) {
			body := SDKControlResponseBody{
				Subtype:   subtype,
				RequestID: "req-init-1",
			}
			data, err := json.Marshal(body)
			require.NoError(t, err)

			var got map[string]interface{}
			require.NoError(t, json.Unmarshal(data, &got))

			assert.NotContains(t, got, "pending_permission_requests")
			assert.NotContains(t, got, "pending_user_dialog_requests")
			assert.NotContains(t, got, "pending_elicitation_requests")
		})
	}
}

func TestSDKControlResponseBodyPendingUserDialogRequestsRoundTrip(t *testing.T) {
	pending := []SDKControlRequest{
		{
			Type:      "control_request",
			RequestID: "req-dialog-1",
			Request: SDKControlRequestBody{
				Subtype: "request_user_dialog",
			},
		},
	}

	for _, subtype := range []string{"success", "error"} {
		t.Run(subtype, func(t *testing.T) {
			body := SDKControlResponseBody{
				Subtype:                   subtype,
				RequestID:                 "req-init-1",
				PendingUserDialogRequests: pending,
			}
			if subtype == "success" {
				body.Response = map[string]interface{}{"ok": true}
			} else {
				body.Error = "boom"
			}

			data, err := json.Marshal(body)
			require.NoError(t, err)

			var got map[string]interface{}
			require.NoError(t, json.Unmarshal(data, &got))

			raw, ok := got["pending_user_dialog_requests"].([]interface{})
			require.True(t, ok, "pending_user_dialog_requests must be present on %q", subtype)
			require.Len(t, raw, 1)

			var decoded SDKControlResponseBody
			require.NoError(t, json.Unmarshal(data, &decoded))
			assert.Equal(t, pending, decoded.PendingUserDialogRequests)
		})
	}
}

// TestParseControlResponsePendingElicitationRequests feeds a control
// response listing a pending elicitation through ParseMessage. The
// elicitation's message is a string, which SDKControlRequestBody could not
// decode; the response must still parse and the question must survive.
func TestParseControlResponsePendingElicitationRequests(t *testing.T) {
	for _, subtype := range []string{"success", "error"} {
		t.Run(subtype, func(t *testing.T) {
			wire := `{"type":"control_response","response":{` +
				`"subtype":"` + subtype + `","request_id":"req-init-1",` +
				`"pending_elicitation_requests":[{"type":"control_request",` +
				`"request_id":"req-elicit-1","request":{"subtype":"elicitation",` +
				`"mcp_server_name":"forms","message":"Pick a color",` +
				`"mode":"form","url":"https://example.com/e",` +
				`"elicitation_id":"el-1","title":"Colors",` +
				`"display_name":"Forms","description":"Favorite color",` +
				`"requested_schema":{"type":"object","properties":{` +
				`"b":{"type":"string"},"a":{"type":"string"}}},` +
				`"property_order":["b","a"]}}]}}`

			msg, err := ParseMessage([]byte(wire))
			require.NoError(t, err)
			resp, ok := msg.(SDKControlResponse)
			require.True(t, ok, "got %T", msg)

			pending := resp.Response.PendingElicitationRequests
			require.Len(t, pending, 1)
			assert.Equal(t, "req-elicit-1", pending[0].RequestID)
			assert.Equal(t, "elicitation", pending[0].Request["subtype"])

			el := pending[0].Elicitation()
			assert.Equal(t, "forms", el.ServerName)
			assert.Equal(t, "Pick a color", el.Message)
			assert.Equal(t, "form", el.Mode)
			assert.Equal(t, "https://example.com/e", el.URL)
			assert.Equal(t, "el-1", el.ElicitationID)
			assert.Equal(t, "Colors", el.Title)
			assert.Equal(t, "Forms", el.DisplayName)
			assert.Equal(t, "Favorite color", el.Description)
			assert.Equal(t, []string{"b", "a"}, el.PropertyOrder)
			assert.Contains(t, el.RequestedSchema, "properties")

			data, err := json.Marshal(resp)
			require.NoError(t, err)
			assert.Contains(t, string(data), `"pending_elicitation_requests":[`)
		})
	}
}

func TestSDKControlReloadSkillsResponseJSON(t *testing.T) {
	response := SDKControlReloadSkillsResponse{
		Skills: []SlashCommand{
			{
				Name:         "review",
				Description:  "Run review",
				ArgumentHint: "[target]",
				Aliases:      []string{"inspect"},
			},
			{
				Name:         "fix",
				Description:  "Apply a focused fix",
				ArgumentHint: "",
			},
		},
	}

	data, err := json.Marshal(response)
	require.NoError(t, err)

	assert.JSONEq(t, `{
		"skills": [
			{
				"name": "review",
				"description": "Run review",
				"argumentHint": "[target]",
				"aliases": ["inspect"]
			},
			{
				"name": "fix",
				"description": "Apply a focused fix",
				"argumentHint": ""
			}
		]
	}`, string(data))

	var got SDKControlReloadSkillsResponse
	require.NoError(t, json.Unmarshal(data, &got))
	assert.Equal(t, response, got)
}

// BenchmarkContentText benchmarks content text extraction.
func BenchmarkContentText(b *testing.B) {
	msg := AssistantMessage{
		Type: "assistant",
	}
	msg.Message.Content = []ContentBlock{
		{Type: "text", Text: "Hello "},
		{Type: "text", Text: "world!"},
		{Type: "tool_use", Name: "tool"},
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = msg.ContentText()
	}
}

func TestV0195EnumWireValues(t *testing.T) {
	assert.Equal(t, "background_requested", string(TerminalReasonBackgroundRequested))
	assert.Equal(t, "seven_day_overage_included", string(RateLimitTypeSevenDayOverageIncluded))
}

func TestV0207TerminalReasonWireValues(t *testing.T) {
	assert.Equal(t, "api_error", string(TerminalReasonAPIError))
	assert.Equal(t, "malformed_tool_use_exhausted", string(TerminalReasonMalformedToolUseExhausted))
	assert.Equal(t, "budget_exhausted", string(TerminalReasonBudgetExhausted))
	assert.Equal(t, "structured_output_retry_exhausted", string(TerminalReasonStructuredOutputRetryExhausted))
	assert.Equal(t, "tool_deferred_unavailable", string(TerminalReasonToolDeferredUnavailable))
	assert.Equal(t, "turn_setup_failed", string(TerminalReasonTurnSetupFailed))
	assert.Equal(t, "five_hour_line_reached", string(TerminalReasonFiveHourLineReached))
	assert.Equal(t, "conversation_ended", string(TerminalReasonConversationEnded))
}

func TestParseMessageResultTerminalReasonV0207(t *testing.T) {
	input := `{
		"type": "result",
		"status": "error",
		"subtype": "error_during_execution",
		"terminal_reason": "budget_exhausted"
	}`

	msg, err := ParseMessage([]byte(input))
	require.NoError(t, err)

	resultMsg, ok := msg.(ResultMessage)
	require.True(t, ok)
	require.NotNil(t, resultMsg.TerminalReason)
	assert.Equal(t, TerminalReasonBudgetExhausted, *resultMsg.TerminalReason)
}

func TestModelUsagePricingProvenanceRoundTrip(t *testing.T) {
	usage := ModelUsage{
		InputTokens:              10,
		OutputTokens:             20,
		CacheReadInputTokens:     3,
		CacheCreationInputTokens: 4,
		WebSearchRequests:        1,
		CostUSD:                  0.25,
		ContextWindow:            200000,
		MaxOutputTokens:          32000,
		CanonicalModel:           "claude-opus-4-8",
		Provider:                 "bedrock",
		CostBasis:                ModelCostBasisManaged,
	}

	data, err := json.Marshal(usage)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"inputTokens": 10,
		"outputTokens": 20,
		"cacheReadInputTokens": 3,
		"cacheCreationInputTokens": 4,
		"webSearchRequests": 1,
		"costUSD": 0.25,
		"contextWindow": 200000,
		"maxOutputTokens": 32000,
		"canonicalModel": "claude-opus-4-8",
		"provider": "bedrock",
		"costBasis": "managed"
	}`, string(data))

	var decoded ModelUsage
	require.NoError(t, json.Unmarshal(data, &decoded))
	assert.Equal(t, usage, decoded)
}

// TestModelUsageCacheCreationByLifetime pins that the two lifetime tallies
// are a split of cacheCreationInputTokens, not additions to it, and that
// absent is not zero.
func TestModelUsageCacheCreationByLifetime(t *testing.T) {
	t.Run("split of cacheCreationInputTokens", func(t *testing.T) {
		var decoded ModelUsage
		require.NoError(t, json.Unmarshal([]byte(`{
			"inputTokens": 10,
			"outputTokens": 20,
			"cacheReadInputTokens": 0,
			"cacheCreationInputTokens": 1500,
			"cacheCreationEphemeral5mInputTokens": 1000,
			"cacheCreationEphemeral1hInputTokens": 400,
			"webSearchRequests": 0,
			"costUSD": 0.01,
			"contextWindow": 200000,
			"maxOutputTokens": 32000
		}`), &decoded))

		require.NotNil(t, decoded.CacheCreationEphemeral5mInputTokens)
		require.NotNil(t, decoded.CacheCreationEphemeral1hInputTokens)
		assert.Equal(t, 1000, *decoded.CacheCreationEphemeral5mInputTokens)
		assert.Equal(t, 400, *decoded.CacheCreationEphemeral1hInputTokens)

		// Writes with no reported lifetime count toward neither, so the
		// split can fall short of the total but never exceed it.
		assert.LessOrEqual(t,
			*decoded.CacheCreationEphemeral5mInputTokens+
				*decoded.CacheCreationEphemeral1hInputTokens,
			decoded.CacheCreationInputTokens)
	})

	t.Run("absent and zero", func(t *testing.T) {
		var decoded ModelUsage
		require.NoError(t, json.Unmarshal([]byte(`{
			"inputTokens": 10,
			"outputTokens": 20,
			"cacheCreationInputTokens": 0,
			"cacheCreationEphemeral1hInputTokens": 0
		}`), &decoded))

		assert.Nil(t, decoded.CacheCreationEphemeral5mInputTokens)
		require.NotNil(t, decoded.CacheCreationEphemeral1hInputTokens)
		assert.Zero(t, *decoded.CacheCreationEphemeral1hInputTokens)

		data, err := json.Marshal(decoded)
		require.NoError(t, err)
		assert.NotContains(t, string(data), "cacheCreationEphemeral5mInputTokens")
		assert.Contains(t, string(data), `"cacheCreationEphemeral1hInputTokens":0`)
	})
}

// TestModelUsageThinkingTokens pins the two things a caller can get wrong
// about the v0.3.263 field: it is contained in OutputTokens rather than
// additional to it, and absent is not zero.
func TestModelUsageThinkingTokens(t *testing.T) {
	t.Run("counted inside outputTokens", func(t *testing.T) {
		var decoded ModelUsage
		require.NoError(t, json.Unmarshal([]byte(`{
			"inputTokens": 100,
			"outputTokens": 500,
			"thinkingTokens": 320,
			"cacheReadInputTokens": 0,
			"cacheCreationInputTokens": 0,
			"webSearchRequests": 0,
			"costUSD": 0.02,
			"contextWindow": 200000,
			"maxOutputTokens": 32000
		}`), &decoded))

		require.NotNil(t, decoded.ThinkingTokens)
		assert.Equal(t, 320, *decoded.ThinkingTokens)

		// The thinking tally is a subset of the output tally, never a
		// sibling to be summed with it.
		assert.LessOrEqual(t, *decoded.ThinkingTokens, decoded.OutputTokens)
	})

	t.Run("absent when no turn recorded it", func(t *testing.T) {
		var decoded ModelUsage
		require.NoError(t, json.Unmarshal([]byte(`{
			"inputTokens": 100,
			"outputTokens": 500,
			"cacheReadInputTokens": 0,
			"cacheCreationInputTokens": 0,
			"webSearchRequests": 0,
			"costUSD": 0.02,
			"contextWindow": 200000,
			"maxOutputTokens": 32000
		}`), &decoded))

		// Nil, not zero: a model that recorded no thinking tokens and a CLI
		// that never reported them are different claims.
		assert.Nil(t, decoded.ThinkingTokens)
	})

	t.Run("zero is not absent", func(t *testing.T) {
		var decoded ModelUsage
		require.NoError(t, json.Unmarshal([]byte(`{
			"inputTokens": 100,
			"outputTokens": 500,
			"thinkingTokens": 0,
			"cacheReadInputTokens": 0,
			"cacheCreationInputTokens": 0,
			"webSearchRequests": 0,
			"costUSD": 0.02,
			"contextWindow": 200000,
			"maxOutputTokens": 32000
		}`), &decoded))

		require.NotNil(t, decoded.ThinkingTokens)
		assert.Equal(t, 0, *decoded.ThinkingTokens)
	})

	t.Run("omitted from the wire when nil", func(t *testing.T) {
		data, err := json.Marshal(ModelUsage{InputTokens: 1, OutputTokens: 2})
		require.NoError(t, err)

		var got map[string]interface{}
		require.NoError(t, json.Unmarshal(data, &got))
		assert.NotContains(t, got, "thinkingTokens")
	})
}

// A CLI that predates the field, or one that has not yet priced a request for
// the model, sends neither key. Both decode empty, and callers are told to
// read that as list pricing.
func TestModelUsagePricingProvenanceAbsent(t *testing.T) {
	var decoded ModelUsage
	require.NoError(t, json.Unmarshal([]byte(`{
		"inputTokens": 1,
		"outputTokens": 2,
		"cacheReadInputTokens": 0,
		"cacheCreationInputTokens": 0,
		"webSearchRequests": 0,
		"costUSD": 0.01,
		"contextWindow": 200000,
		"maxOutputTokens": 32000
	}`), &decoded))

	assert.Empty(t, decoded.CanonicalModel)
	assert.Empty(t, decoded.Provider)
	assert.Equal(t, ModelCostBasis(""), decoded.CostBasis)

	data, err := json.Marshal(decoded)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "costBasis")
	assert.NotContains(t, string(data), "canonicalModel")
	assert.NotContains(t, string(data), "provider")
}

// The turn-correlation uuid is stamped on the turn's first reply frame,
// whichever kind that is, so every shape that can be first has to carry it.
func TestUserMessageUUIDTurnCorrelation(t *testing.T) {
	const sendUUID = "550e8400-e29b-41d4-a716-446655441001"

	t.Run("assistant message", func(t *testing.T) {
		msg, err := ParseMessage([]byte(`{
			"type": "assistant",
			"uuid": "550e8400-e29b-41d4-a716-446655441002",
			"session_id": "sess",
			"parent_tool_use_id": null,
			"message": {"role": "assistant", "content": []},
			"user_message_uuid": "` + sendUUID + `"
		}`))
		require.NoError(t, err)
		am, ok := msg.(AssistantMessage)
		require.True(t, ok)
		assert.Equal(t, sendUUID, am.UserMessageUUID)
	})

	t.Run("partial assistant message", func(t *testing.T) {
		msg, err := ParseMessage([]byte(`{
			"type": "stream_event",
			"uuid": "550e8400-e29b-41d4-a716-446655441003",
			"session_id": "sess",
			"parent_tool_use_id": null,
			"event": {"type": "message_start"},
			"ttft_ms": 412,
			"user_message_uuid": "` + sendUUID + `"
		}`))
		require.NoError(t, err)
		pm, ok := msg.(PartialAssistantMessage)
		require.True(t, ok)
		assert.Equal(t, sendUUID, pm.UserMessageUUID)
		require.NotNil(t, pm.TTFTMs)
		assert.Equal(t, int64(412), *pm.TTFTMs)
	})

	// v0.3.251 extends the field to the error result. Go models success and
	// error as one ResultMessage, so this is the same field either way.
	t.Run("error result", func(t *testing.T) {
		msg, err := ParseMessage([]byte(`{
			"type": "result",
			"subtype": "error_during_execution",
			"uuid": "550e8400-e29b-41d4-a716-446655441004",
			"session_id": "sess",
			"is_error": true,
			"errors": ["boom"],
			"user_message_uuid": "` + sendUUID + `"
		}`))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		assert.True(t, rm.IsError)
		assert.Equal(t, sendUUID, rm.UserMessageUUID)
	})

	// Later frames of the turn, subagent frames, and older producers all send
	// nothing, which must not become an empty key on re-marshal.
	t.Run("absent stays absent", func(t *testing.T) {
		for _, m := range []interface{}{
			AssistantMessage{Type: "assistant"},
			PartialAssistantMessage{Type: "stream_event"},
			ResultMessage{Type: "result"},
		} {
			data, err := json.Marshal(m)
			require.NoError(t, err)
			assert.NotContains(t, string(data), "user_message_uuid")
		}
	})
}

func TestResultMessageQueuedTurnCount(t *testing.T) {
	t.Run("pending sends reported", func(t *testing.T) {
		msg, err := ParseMessage([]byte(`{
			"type": "result",
			"subtype": "success",
			"uuid": "550e8400-e29b-41d4-a716-446655441101",
			"session_id": "sess",
			"queued_turn_count": 3
		}`))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		require.NotNil(t, rm.QueuedTurnCount)
		assert.Equal(t, 3, *rm.QueuedTurnCount)
	})

	// An empty queue and no queue at all are different facts, so an explicit
	// zero must survive the round trip rather than being folded into nil.
	t.Run("explicit zero is not absence", func(t *testing.T) {
		msg, err := ParseMessage([]byte(`{
			"type": "result",
			"subtype": "success",
			"uuid": "550e8400-e29b-41d4-a716-446655441102",
			"session_id": "sess",
			"queued_turn_count": 0
		}`))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		require.NotNil(t, rm.QueuedTurnCount)
		assert.Equal(t, 0, *rm.QueuedTurnCount)

		data, err := json.Marshal(rm)
		require.NoError(t, err)
		assert.Contains(t, string(data), `"queued_turn_count":0`)
	})

	t.Run("absent on a queueless surface", func(t *testing.T) {
		msg, err := ParseMessage([]byte(`{
			"type": "result",
			"subtype": "error_during_execution",
			"uuid": "550e8400-e29b-41d4-a716-446655441103",
			"session_id": "sess",
			"is_error": true
		}`))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		assert.Nil(t, rm.QueuedTurnCount)

		data, err := json.Marshal(rm)
		require.NoError(t, err)
		assert.NotContains(t, string(data), "queued_turn_count")
	})
}

// ambient is broader than skip_transcript — every skip_transcript task is
// ambient, and auto-started live-update watchers are ambient without being
// skip_transcript. The two drive different consumer behavior, so both have to
// decode independently on every shape that carries them.
func TestAmbientTaskMarker(t *testing.T) {
	t.Run("task_started", func(t *testing.T) {
		msg, err := ParseMessage([]byte(`{
			"type": "system",
			"subtype": "task_started",
			"task_id": "task_watch",
			"description": "live update watcher",
			"ambient": true,
			"uuid": "550e8400-e29b-41d4-a716-446655441201",
			"session_id": "sess"
		}`))
		require.NoError(t, err)
		m, ok := msg.(TaskStartedMessage)
		require.True(t, ok)
		require.NotNil(t, m.Ambient)
		assert.True(t, *m.Ambient)
		assert.Nil(t, m.SkipTranscript,
			"a watcher is ambient without being skip_transcript")
	})

	t.Run("task_notification", func(t *testing.T) {
		msg, err := ParseMessage([]byte(`{
			"type": "system",
			"subtype": "task_notification",
			"task_id": "task_housekeeping",
			"status": "completed",
			"output_file": "/tmp/out",
			"summary": "done",
			"skip_transcript": true,
			"ambient": true,
			"uuid": "550e8400-e29b-41d4-a716-446655441202",
			"session_id": "sess"
		}`))
		require.NoError(t, err)
		m, ok := msg.(TaskNotificationMessage)
		require.True(t, ok)
		require.NotNil(t, m.Ambient)
		assert.True(t, *m.Ambient)
		require.NotNil(t, m.SkipTranscript)
		assert.True(t, *m.SkipTranscript)
	})

	t.Run("background_tasks_changed", func(t *testing.T) {
		msg, err := ParseMessage([]byte(`{
			"type": "system",
			"subtype": "background_tasks_changed",
			"tasks": [
				{
					"task_id": "task_user",
					"task_type": "local_agent",
					"description": "review the diff"
				},
				{
					"task_id": "task_watch",
					"task_type": "watcher",
					"description": "live update watcher",
					"ambient": true
				}
			],
			"uuid": "550e8400-e29b-41d4-a716-446655441203",
			"session_id": "sess"
		}`))
		require.NoError(t, err)
		m, ok := msg.(BackgroundTasksChangedMessage)
		require.True(t, ok)
		require.Len(t, m.Tasks, 2)
		assert.Nil(t, m.Tasks[0].Ambient, "real user work is unmarked")
		require.NotNil(t, m.Tasks[1].Ambient)
		assert.True(t, *m.Tasks[1].Ambient)
	})

	t.Run("absent stays absent", func(t *testing.T) {
		for _, v := range []interface{}{
			TaskStartedMessage{Type: "system", Subtype: "task_started"},
			TaskNotificationMessage{Type: "system", Subtype: "task_notification"},
			BackgroundTask{TaskID: "t"},
		} {
			data, err := json.Marshal(v)
			require.NoError(t, err)
			assert.NotContains(t, string(data), "ambient")
		}
	})
}

// TestParseMessageUserMessageUUIDs covers the v0.3.263 user_message_uuids list
// across every message that carries it, plus the singular user_message_uuid
// added to thinking_tokens. The list always contains the singular and can be
// longer on a result (queued messages folded in between tool rounds).
func TestParseMessageUserMessageUUIDs(t *testing.T) {
	t.Run("assistant first reply frame", func(t *testing.T) {
		input := `{
			"type": "assistant",
			"message": {"role":"assistant","content":[{"type":"text","text":"hi"}]},
			"user_message_uuid": "u-2",
			"user_message_uuids": ["u-1", "u-2"],
			"uuid": "550e8400-e29b-41d4-a716-446655440401",
			"session_id": "sess_uuids"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		am, ok := msg.(AssistantMessage)
		require.True(t, ok)
		assert.Equal(t, "u-2", am.UserMessageUUID)
		assert.Equal(t, []string{"u-1", "u-2"}, am.UserMessageUUIDs)
	})

	t.Run("partial assistant stream event", func(t *testing.T) {
		input := `{
			"type": "stream_event",
			"event": {"type":"text_delta","delta":"hi"},
			"user_message_uuid": "u-2",
			"user_message_uuids": ["u-1", "u-2"],
			"uuid": "550e8400-e29b-41d4-a716-446655440402",
			"session_id": "sess_uuids"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		pm, ok := msg.(PartialAssistantMessage)
		require.True(t, ok)
		assert.Equal(t, "u-2", pm.UserMessageUUID)
		assert.Equal(t, []string{"u-1", "u-2"}, pm.UserMessageUUIDs)
	})

	t.Run("result folds queued messages so the list is longer", func(t *testing.T) {
		input := `{
			"type": "result",
			"subtype": "success",
			"result": "done",
			"user_message_uuid": "u-2",
			"user_message_uuids": ["u-1", "u-2", "u-queued-3"],
			"uuid": "550e8400-e29b-41d4-a716-446655440403",
			"session_id": "sess_uuids"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		assert.Equal(t, "u-2", rm.UserMessageUUID)
		assert.Equal(t, []string{"u-1", "u-2", "u-queued-3"}, rm.UserMessageUUIDs)
		assert.Contains(t, rm.UserMessageUUIDs, rm.UserMessageUUID,
			"the list must always contain the singular")
	})

	t.Run("thinking_tokens carries only the singular", func(t *testing.T) {
		input := `{
			"type": "system",
			"subtype": "thinking_tokens",
			"estimated_tokens": 128,
			"estimated_tokens_delta": 16,
			"user_message_uuid": "u-2",
			"uuid": "550e8400-e29b-41d4-a716-446655440404",
			"session_id": "sess_uuids"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		tm, ok := msg.(ThinkingTokensMessage)
		require.True(t, ok)
		assert.Equal(t, "u-2", tm.UserMessageUUID)
	})

	t.Run("older producer omits the list", func(t *testing.T) {
		input := `{
			"type": "result",
			"subtype": "success",
			"result": "done",
			"user_message_uuid": "u-2",
			"uuid": "550e8400-e29b-41d4-a716-446655440405",
			"session_id": "sess_uuids"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		assert.Equal(t, "u-2", rm.UserMessageUUID)
		assert.Nil(t, rm.UserMessageUUIDs, "fall back to the singular field")
	})
}

// TestParseMessageResumeReason covers the v0.3.270 resume_reason sibling,
// which rides the same frames as user_message_uuid on the automatic re-run of
// a turn a worker restart interrupted.
func TestParseMessageResumeReason(t *testing.T) {
	t.Run("assistant carries the host's own reason", func(t *testing.T) {
		input := `{
			"type": "assistant",
			"message": {"role":"assistant","content":[{"type":"text","text":"hi"}]},
			"user_message_uuid": "u-interrupted",
			"resume_reason": "host_draining",
			"uuid": "550e8400-e29b-41d4-a716-446655440501",
			"session_id": "sess_resume"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		am, ok := msg.(AssistantMessage)
		require.True(t, ok)
		assert.Equal(t, ResumeReasonHostDraining, am.ResumeReason)
		assert.Equal(t, "u-interrupted", am.UserMessageUUID,
			"the re-run names the interrupted turn's own last user prompt")
	})

	t.Run("stream event carries it too", func(t *testing.T) {
		input := `{
			"type": "stream_event",
			"event": {"type":"text_delta","delta":"hi"},
			"resume_reason": "container_recreated",
			"uuid": "550e8400-e29b-41d4-a716-446655440502",
			"session_id": "sess_resume"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		pm, ok := msg.(PartialAssistantMessage)
		require.True(t, ok)
		assert.Equal(t, ResumeReasonContainerRecreated, pm.ResumeReason)
	})

	t.Run("result falls back to interrupted_turn without an echo", func(t *testing.T) {
		input := `{
			"type": "result",
			"subtype": "success",
			"result": "done",
			"resume_reason": "interrupted_turn",
			"uuid": "550e8400-e29b-41d4-a716-446655440503",
			"session_id": "sess_resume"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		assert.Equal(t, ResumeReasonInterruptedTurn, rm.ResumeReason)
		assert.Empty(t, rm.UserMessageUUID,
			"a re-run whose opener could not be vouched still carries the reason")
	})

	t.Run("error result carries it", func(t *testing.T) {
		input := `{
			"type": "result",
			"subtype": "error_during_execution",
			"is_error": true,
			"resume_reason": "checkpoint_restore",
			"uuid": "550e8400-e29b-41d4-a716-446655440504",
			"session_id": "sess_resume"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		assert.Equal(t, ResumeReasonCheckpointRestore, rm.ResumeReason)
	})

	t.Run("an ordinary turn leaves it empty", func(t *testing.T) {
		input := `{
			"type": "result",
			"subtype": "success",
			"result": "done",
			"uuid": "550e8400-e29b-41d4-a716-446655440505",
			"session_id": "sess_resume"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		assert.Empty(t, rm.ResumeReason)
	})
}

// TestParseMessageResultIndex covers the v0.3.270 result_index delivery
// sequence and the local_command sibling, both on the result frame.
func TestParseMessageResultIndex(t *testing.T) {
	t.Run("index zero is a real value", func(t *testing.T) {
		input := `{
			"type": "result",
			"subtype": "success",
			"result": "done",
			"result_index": 0,
			"uuid": "550e8400-e29b-41d4-a716-446655440601",
			"session_id": "sess_index"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		require.NotNil(t, rm.ResultIndex, "zero must survive as a value, not collapse to absent")
		assert.Equal(t, 0, *rm.ResultIndex)
	})

	t.Run("a gap means a result was lost", func(t *testing.T) {
		input := `{
			"type": "result",
			"subtype": "success",
			"result": "done",
			"num_turns": 1,
			"result_index": 4,
			"uuid": "550e8400-e29b-41d4-a716-446655440602",
			"session_id": "sess_index"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		require.NotNil(t, rm.ResultIndex)
		assert.Equal(t, 4, *rm.ResultIndex)
		assert.Equal(t, 1, rm.NumTurns,
			"result_index counts results in the run, num_turns model round-trips in the turn")
	})

	t.Run("error result carries it too", func(t *testing.T) {
		input := `{
			"type": "result",
			"subtype": "error_during_execution",
			"is_error": true,
			"result_index": 2,
			"uuid": "550e8400-e29b-41d4-a716-446655440603",
			"session_id": "sess_index"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		require.NotNil(t, rm.ResultIndex)
		assert.Equal(t, 2, *rm.ResultIndex)
	})

	t.Run("local_command rides a success result", func(t *testing.T) {
		input := `{
			"type": "result",
			"subtype": "success",
			"result": "done",
			"local_command": "/context",
			"uuid": "550e8400-e29b-41d4-a716-446655440604",
			"session_id": "sess_index"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		assert.Equal(t, "/context", rm.LocalCommand)
	})

	t.Run("older producer omits both", func(t *testing.T) {
		input := `{
			"type": "result",
			"subtype": "success",
			"result": "done",
			"uuid": "550e8400-e29b-41d4-a716-446655440605",
			"session_id": "sess_index"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		rm, ok := msg.(ResultMessage)
		require.True(t, ok)
		assert.Nil(t, rm.ResultIndex, "absent is not index zero")
		assert.Empty(t, rm.LocalCommand)
	})
}

// TestRateLimitInfoLimitScope covers the v0.3.270 limitScope field, which
// distinguishes a pooled-group-budget denial from the member exhausting their
// own cap — the two are otherwise identical on the wire.
func TestRateLimitInfoLimitScope(t *testing.T) {
	t.Run("group pool denial", func(t *testing.T) {
		input := `{
			"type": "rate_limit_event",
			"rate_limit_info": {
				"status": "rejected",
				"limitScope": "group_pool",
				"errorCode": "credits_required"
			},
			"uuid": "550e8400-e29b-41d4-a716-446655440701",
			"session_id": "sess_scope"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		rl, ok := msg.(RateLimitEventMessage)
		require.True(t, ok)
		assert.Equal(t, RateLimitScopeGroupPool, rl.RateLimitInfo.LimitScope)
		assert.Equal(t, RateLimitErrorCodeCreditsRequired, rl.RateLimitInfo.ErrorCode)
	})

	t.Run("service and channel scopes", func(t *testing.T) {
		for _, want := range []RateLimitScope{
			RateLimitScopeService, RateLimitScopeChannel,
		} {
			input := `{
				"type": "rate_limit_event",
				"rate_limit_info": {"status": "rejected", "limitScope": "` +
				string(want) + `"},
				"uuid": "550e8400-e29b-41d4-a716-446655440702",
				"session_id": "sess_scope"
			}`
			msg, err := ParseMessage([]byte(input))
			require.NoError(t, err)
			rl, ok := msg.(RateLimitEventMessage)
			require.True(t, ok)
			assert.Equal(t, want, rl.RateLimitInfo.LimitScope)
		}
	})

	t.Run("plain member denial leaves it empty", func(t *testing.T) {
		input := `{
			"type": "rate_limit_event",
			"rate_limit_info": {"status": "rejected"},
			"uuid": "550e8400-e29b-41d4-a716-446655440703",
			"session_id": "sess_scope"
		}`
		msg, err := ParseMessage([]byte(input))
		require.NoError(t, err)
		rl, ok := msg.(RateLimitEventMessage)
		require.True(t, ok)
		assert.Empty(t, rl.RateLimitInfo.LimitScope)
	})
}

// TestAssistantMessageErrorCodes pins the v0.3.270 additions to the assistant
// error union.
func TestAssistantMessageErrorCodes(t *testing.T) {
	for _, tc := range []struct {
		wire string
		want AssistantMessageError
	}{
		{"verification_required", AssistantMessageErrorVerificationRequired},
		{"cloud_credential_error", AssistantMessageErrorCloudCredentialError},
	} {
		t.Run(tc.wire, func(t *testing.T) {
			input := `{
				"type": "assistant",
				"message": {"role":"assistant","content":[]},
				"error": "` + tc.wire + `",
				"uuid": "550e8400-e29b-41d4-a716-446655440704",
				"session_id": "sess_err"
			}`
			msg, err := ParseMessage([]byte(input))
			require.NoError(t, err)
			am, ok := msg.(AssistantMessage)
			require.True(t, ok)
			assert.Equal(t, tc.want, am.Error)
		})
	}
}

// TestSystemMessageMCPServerSource covers the source field v0.3.278 adds to
// the init system message's MCP rows (sdk.d.ts L5599).
func TestSystemMessageMCPServerSource(t *testing.T) {
	raw := []byte(`{
		"type": "system",
		"subtype": "init",
		"session_id": "sess_1",
		"uuid": "11111111-1111-1111-1111-111111111111",
		"model": "claude-opus-4-8",
		"tools": ["Bash"],
		"mcp_servers": [
			{"name": "calculator", "status": "connected", "source": "sdk"},
			{"name": "acme", "status": "connected", "source": "project"},
			{"name": "legacy", "status": "connected"}
		]
	}`)

	msg, err := ParseMessage(raw)
	require.NoError(t, err)

	sys, ok := msg.(SystemMessage)
	require.True(t, ok, "expected SystemMessage, got %T", msg)
	require.Len(t, sys.MCPServers, 3)

	assert.Equal(t, MCPServerSourceSDK, sys.MCPServers[0].Source)
	assert.True(t, sys.MCPServers[0].IsSDK())

	assert.Equal(t, MCPServerSourceProject, sys.MCPServers[1].Source)
	assert.False(t, sys.MCPServers[1].IsSDK())

	// Pre-v2.1.278 CLIs omit it. Unknown is not a license to assume SDK.
	assert.Empty(t, sys.MCPServers[2].Source)
	assert.False(t, sys.MCPServers[2].IsSDK())
}

// TestResultStartupFailureReasonOrgConfig covers the StartupFailureReason
// values added after v0.3.278: org_config_* (v0.3.296),
// sandbox_required_unavailable (v0.3.316), and initialize_not_first /
// config_file_invalid (v0.3.319), and resume_target_not_found, the two
// consumer_terms_* values and org_signin_ended (v0.3.337).
func TestResultStartupFailureReasonOrgConfig(t *testing.T) {
	for _, reason := range []StartupFailureReason{
		StartupFailureOrgConfigRequiredUnavailable,
		StartupFailureOrgConfigRefused,
		StartupFailureSandboxRequiredUnavailable,
		StartupFailureInitializeNotFirst,
		StartupFailureConfigFileInvalid,
		StartupFailureResumeTargetNotFound,
		StartupFailureConsumerTermsReviewInTerminal,
		StartupFailureConsumerTermsAcceptOnWeb,
		StartupFailureOrgSigninEnded,
	} {
		raw := []byte(`{"type":"result","subtype":"error_during_execution",` +
			`"session_id":"s","uuid":"u","is_error":true,` +
			`"startup_failure_reason":"` + string(reason) + `",` +
			`"duration_ms":0,"num_turns":0,"total_cost_usd":0}`)

		msg, err := ParseMessage(raw)
		require.NoError(t, err)
		res, ok := msg.(ResultMessage)
		require.True(t, ok)
		assert.Equal(t, reason, res.StartupFailureReason)
	}
}

// TestResultStartupFailureReasonSideloadFlags covers sideload_flags_disabled
// (sdk.d.ts v0.3.332 L6719).
func TestResultStartupFailureReasonSideloadFlags(t *testing.T) {
	raw := []byte(`{"type":"result","subtype":"error_during_execution",` +
		`"session_id":"s","uuid":"u","is_error":true,` +
		`"startup_failure_reason":"sideload_flags_disabled",` +
		`"errors":["--mcp-config is disabled by your organization's managed settings (disableSideloadFlags)."],` +
		`"duration_ms":0,"num_turns":0,"total_cost_usd":0}`)

	msg, err := ParseMessage(raw)
	require.NoError(t, err)
	res, ok := msg.(ResultMessage)
	require.True(t, ok)
	assert.Equal(t, StartupFailureSideloadFlagsDisabled, res.StartupFailureReason)
	require.Len(t, res.Errors, 1)
}

// TestResultCredentialExpiresAt covers credential_expires_at, which v0.3.319
// adds to both success and error results (sdk.d.ts L6081, L6206).
func TestResultCredentialExpiresAt(t *testing.T) {
	for _, subtype := range []string{"success", "error_during_execution"} {
		t.Run(subtype, func(t *testing.T) {
			raw := []byte(`{"type":"result","subtype":"` + subtype + `",` +
				`"session_id":"s","uuid":"u","duration_ms":1,"num_turns":1,` +
				`"total_cost_usd":0,` +
				`"credential_expires_at":"2026-12-09T17:07:00.000Z"}`)

			msg, err := ParseMessage(raw)
			require.NoError(t, err)
			res, ok := msg.(ResultMessage)
			require.True(t, ok)
			assert.Equal(t, "2026-12-09T17:07:00.000Z", res.CredentialExpiresAt)
		})
	}

	data, err := json.Marshal(ResultMessage{Type: "result"})
	require.NoError(t, err)
	assert.NotContains(t, string(data), "credential_expires_at")
}

func TestResultStartupFailureReason(t *testing.T) {
	t.Run("parsed off the zeroed error result", func(t *testing.T) {
		raw := []byte(`{
			"type": "result",
			"subtype": "error_during_execution",
			"session_id": "sess_1",
			"uuid": "11111111-1111-1111-1111-111111111111",
			"is_error": true,
			"errors": ["Claude Code requires a newer version."],
			"startup_failure_reason": "cli_version_too_old",
			"duration_ms": 0,
			"num_turns": 0,
			"total_cost_usd": 0
		}`)

		msg, err := ParseMessage(raw)
		require.NoError(t, err)

		res, ok := msg.(ResultMessage)
		require.True(t, ok, "expected ResultMessage, got %T", msg)
		assert.Equal(t, StartupFailureCLIVersionTooOld, res.StartupFailureReason)
		// Errors carries the same text stderr got; it stays the fallback.
		require.Len(t, res.Errors, 1)
	})

	// Empty means "no machine-readable cause", which covers an ordinary
	// result, an unrecognized startup failure, and any producer older than
	// v0.3.278. It never means the session started fine.
	t.Run("absent on an ordinary result", func(t *testing.T) {
		raw := []byte(`{
			"type": "result",
			"subtype": "success",
			"session_id": "sess_1",
			"uuid": "11111111-1111-1111-1111-111111111111",
			"is_error": false,
			"result": "done",
			"duration_ms": 10,
			"num_turns": 1,
			"total_cost_usd": 0.01
		}`)

		msg, err := ParseMessage(raw)
		require.NoError(t, err)

		res, ok := msg.(ResultMessage)
		require.True(t, ok)
		assert.Empty(t, res.StartupFailureReason)
	})

	// Open set: a newer CLI may name a cause this SDK predates, and that must
	// survive parsing rather than failing the whole result.
	t.Run("unknown reason survives", func(t *testing.T) {
		raw := []byte(`{
			"type": "result",
			"subtype": "error_during_execution",
			"session_id": "sess_1",
			"uuid": "11111111-1111-1111-1111-111111111111",
			"is_error": true,
			"errors": ["something new went wrong"],
			"startup_failure_reason": "a_cause_from_a_newer_cli",
			"duration_ms": 0,
			"num_turns": 0,
			"total_cost_usd": 0
		}`)

		msg, err := ParseMessage(raw)
		require.NoError(t, err)

		res, ok := msg.(ResultMessage)
		require.True(t, ok)
		assert.Equal(t, StartupFailureReason("a_cause_from_a_newer_cli"),
			res.StartupFailureReason)
		require.Len(t, res.Errors, 1)
	})

	// Every member of the TS union must round-trip, since a host switching on
	// these needs the constant to equal the wire string exactly.
	t.Run("all sixteen members round-trip", func(t *testing.T) {
		all := []StartupFailureReason{
			StartupFailureOrgPinAPIKeyConflict,
			StartupFailureOrgVerifyFailed,
			StartupFailureOrgPinMismatch,
			StartupFailureManagedSettingsInvalid,
			StartupFailureRemoteSettingsRequiredUnavailable,
			StartupFailureGatewaySignInRequired,
			StartupFailureGatewayAccessDenied,
			StartupFailureProxyInvalid,
			StartupFailureTempDirUnusable,
			StartupFailureCwdUnavailable,
			StartupFailureShellToolMissing,
			StartupFailureSessionHeldByBackground,
			StartupFailureWorktreeResumeRefused,
			StartupFailureWorktreeUnverified,
			StartupFailureCLIVersionTooOld,
			StartupFailureBypassRoot,
		}
		require.Len(t, all, 16, "TS union has 16 members at sdk.d.ts L5561")

		seen := make(map[StartupFailureReason]bool, len(all))
		for _, reason := range all {
			assert.NotEmpty(t, reason)
			assert.False(t, seen[reason], "duplicate value %q", reason)
			seen[reason] = true

			raw := []byte(`{
				"type": "result",
				"subtype": "error_during_execution",
				"session_id": "s",
				"uuid": "11111111-1111-1111-1111-111111111111",
				"is_error": true,
				"startup_failure_reason": "` + string(reason) + `"
			}`)

			msg, err := ParseMessage(raw)
			require.NoError(t, err)
			res, ok := msg.(ResultMessage)
			require.True(t, ok)
			assert.Equal(t, reason, res.StartupFailureReason)
		}
	})
}

// TestAssistantUsageReport covers usage_report and the SDKUsageReport shape
// added in TS SDK v0.3.278 (sdk.d.ts L3463, L5807).
func TestAssistantUsageReport(t *testing.T) {
	full := []byte(`{
		"type": "assistant",
		"session_id": "sess_1",
		"uuid": "11111111-1111-1111-1111-111111111111",
		"message": {
			"id": "msg_1",
			"type": "message",
			"role": "assistant",
			"model": "claude-opus-4-8",
			"content": [{"type": "text", "text": "Current usage: ..."}],
			"stop_reason": null,
			"usage": {"input_tokens": 1, "output_tokens": 1}
		},
		"usage_report": {
			"session": {
				"total_cost_usd": 1.25,
				"total_api_duration_ms": 4200,
				"total_duration_ms": 9100,
				"total_lines_added": 42,
				"total_lines_removed": 7,
				"model_usage": {
					"claude-opus-4-8": {
						"inputTokens": 100,
						"outputTokens": 200,
						"cacheReadInputTokens": 10,
						"cacheCreationInputTokens": 5,
						"webSearchRequests": 0
					}
				}
			},
			"rate_limits": {
				"limits": [
					{
						"kind": "session",
						"group": "session",
						"percent": 12.5,
						"resets_at": "2026-09-21T20:00:00Z",
						"severity": "normal",
						"is_active": true
					},
					{
						"kind": "weekly_scoped",
						"group": "weekly",
						"percent": 88,
						"resets_at": null,
						"scope": {"model": {"display_name": "Opus"}},
						"severity": "warning",
						"is_active": false
					}
				],
				"extra_usage": {
					"is_enabled": true,
					"monthly_limit": 5000,
					"used_credits": 1234,
					"utilization": 0.2468,
					"currency": "USD"
				}
			}
		}
	}`)

	t.Run("full report parses", func(t *testing.T) {
		msg, err := ParseMessage(full)
		require.NoError(t, err)

		am, ok := msg.(AssistantMessage)
		require.True(t, ok, "expected AssistantMessage, got %T", msg)
		require.NotNil(t, am.UsageReport)

		sess := am.UsageReport.Session
		assert.InDelta(t, 1.25, sess.TotalCostUSD, 1e-9)
		assert.Equal(t, int64(4200), sess.TotalAPIDurationMs)
		assert.Equal(t, 42, sess.TotalLinesAdded)
		require.Contains(t, sess.ModelUsage, "claude-opus-4-8")
		assert.Equal(t, 200, sess.ModelUsage["claude-opus-4-8"].OutputTokens)

		require.NotNil(t, am.UsageReport.RateLimits)
		rows := am.UsageReport.RateLimits.Limits
		require.Len(t, rows, 2)

		assert.Equal(t, "session", rows[0].Kind)
		assert.True(t, rows[0].IsActive)
		require.NotNil(t, rows[0].ResetsAt)
		assert.Equal(t, "2026-09-21T20:00:00Z", *rows[0].ResetsAt)
		assert.Nil(t, rows[0].Scope)

		assert.Equal(t, "weekly_scoped", rows[1].Kind)
		assert.Equal(t, "warning", rows[1].Severity)
		// A null reset time is distinct from an absent one; both mean the
		// server gave no reset, and neither should read as a zero time.
		assert.Nil(t, rows[1].ResetsAt)
		require.NotNil(t, rows[1].Scope)
		require.NotNil(t, rows[1].Scope.Model)
		assert.Equal(t, "Opus", rows[1].Scope.Model.DisplayName)
		assert.Nil(t, rows[1].Scope.Surface)

		extra := am.UsageReport.RateLimits.ExtraUsage
		require.NotNil(t, extra)
		assert.True(t, extra.IsEnabled)
		require.NotNil(t, extra.MonthlyLimit)
		// Minor units: 5000 is $50.00, not $5000.
		assert.Equal(t, int64(5000), *extra.MonthlyLimit)
		require.NotNil(t, extra.Currency)
		assert.Equal(t, "USD", *extra.Currency)
	})

	// The whole report is absent on ordinary assistant turns.
	t.Run("absent on an ordinary turn", func(t *testing.T) {
		raw := []byte(`{
			"type": "assistant",
			"session_id": "sess_1",
			"uuid": "11111111-1111-1111-1111-111111111111",
			"message": {
				"id": "msg_1", "type": "message", "role": "assistant",
				"model": "claude-opus-4-8",
				"content": [{"type": "text", "text": "hi"}],
				"stop_reason": null,
				"usage": {"input_tokens": 1, "output_tokens": 1}
			}
		}`)

		msg, err := ParseMessage(raw)
		require.NoError(t, err)
		am, ok := msg.(AssistantMessage)
		require.True(t, ok)
		assert.Nil(t, am.UsageReport)
	})

	// rate_limits is nullable on its own: the CLI could not fetch the plan
	// rows, but the session totals are still real.
	t.Run("null rate_limits keeps session totals", func(t *testing.T) {
		raw := []byte(`{
			"type": "assistant",
			"session_id": "sess_1",
			"uuid": "11111111-1111-1111-1111-111111111111",
			"message": {
				"id": "msg_1", "type": "message", "role": "assistant",
				"model": "claude-opus-4-8",
				"content": [{"type": "text", "text": "usage"}],
				"stop_reason": null,
				"usage": {"input_tokens": 1, "output_tokens": 1}
			},
			"usage_report": {
				"session": {
					"total_cost_usd": 0.5,
					"total_api_duration_ms": 1,
					"total_duration_ms": 2,
					"total_lines_added": 0,
					"total_lines_removed": 0,
					"model_usage": {}
				},
				"rate_limits": null
			}
		}`)

		msg, err := ParseMessage(raw)
		require.NoError(t, err)
		am, ok := msg.(AssistantMessage)
		require.True(t, ok)
		require.NotNil(t, am.UsageReport)
		assert.Nil(t, am.UsageReport.RateLimits)
		assert.InDelta(t, 0.5, am.UsageReport.Session.TotalCostUSD, 1e-9)
	})

	// limits has a three-way distinction the doc calls out: rows present,
	// empty (server reported no meters), and null (body carried no rows).
	t.Run("empty limits differs from null limits", func(t *testing.T) {
		mk := func(limits string) *UsageReport {
			raw := []byte(`{
				"type": "assistant",
				"session_id": "s",
				"uuid": "11111111-1111-1111-1111-111111111111",
				"message": {
					"id": "m", "type": "message", "role": "assistant",
					"model": "claude-opus-4-8",
					"content": [], "stop_reason": null,
					"usage": {"input_tokens": 1, "output_tokens": 1}
				},
				"usage_report": {
					"session": {
						"total_cost_usd": 0, "total_api_duration_ms": 0,
						"total_duration_ms": 0, "total_lines_added": 0,
						"total_lines_removed": 0, "model_usage": {}
					},
					"rate_limits": {"limits": ` + limits + `}
				}
			}`)
			msg, err := ParseMessage(raw)
			require.NoError(t, err)
			am, ok := msg.(AssistantMessage)
			require.True(t, ok)
			require.NotNil(t, am.UsageReport)
			return am.UsageReport
		}

		empty := mk(`[]`)
		require.NotNil(t, empty.RateLimits)
		assert.NotNil(t, empty.RateLimits.Limits)
		assert.Empty(t, empty.RateLimits.Limits)

		null := mk(`null`)
		require.NotNil(t, null.RateLimits)
		assert.Nil(t, null.RateLimits.Limits)
	})

	// An unknown meter kind must render rather than be dropped: the server
	// owns the taxonomy and a new meter ships without an SDK release.
	t.Run("unknown meter kind survives", func(t *testing.T) {
		raw := []byte(`{
			"type": "assistant",
			"session_id": "s",
			"uuid": "11111111-1111-1111-1111-111111111111",
			"message": {
				"id": "m", "type": "message", "role": "assistant",
				"model": "claude-opus-4-8",
				"content": [], "stop_reason": null,
				"usage": {"input_tokens": 1, "output_tokens": 1}
			},
			"usage_report": {
				"session": {
					"total_cost_usd": 0, "total_api_duration_ms": 0,
					"total_duration_ms": 0, "total_lines_added": 0,
					"total_lines_removed": 0, "model_usage": {}
				},
				"rate_limits": {
					"limits": [{
						"kind": "monthly_org_pool",
						"group": "monthly",
						"percent": 3,
						"resets_at": null,
						"severity": "informational",
						"is_active": false
					}]
				}
			}
		}`)

		msg, err := ParseMessage(raw)
		require.NoError(t, err)
		am, ok := msg.(AssistantMessage)
		require.True(t, ok)
		require.NotNil(t, am.UsageReport)
		require.NotNil(t, am.UsageReport.RateLimits)
		require.Len(t, am.UsageReport.RateLimits.Limits, 1)
		assert.Equal(t, "monthly_org_pool", am.UsageReport.RateLimits.Limits[0].Kind)
		assert.Equal(t, "informational", am.UsageReport.RateLimits.Limits[0].Severity)
	})
}

// TestResultFirstPostTimings covers the four first-post timing fields added in
// TS SDK v0.3.278 (sdk.d.ts L5434, L5435, L5440, L5441).
func TestResultFirstPostTimings(t *testing.T) {
	t.Run("all four parse", func(t *testing.T) {
		raw := []byte(`{
			"type": "result",
			"subtype": "success",
			"session_id": "sess_1",
			"uuid": "11111111-1111-1111-1111-111111111111",
			"is_error": false,
			"result": "done",
			"time_origin_ms": 1700000000000,
			"first_stream_post_ms": 120,
			"first_stream_post_queue_wait_ms": 45,
			"first_stream_post_queued_behind": "retry_backoff",
			"first_stream_post_wall_ms": 1700000000120,
			"first_text_post_ms": 180,
			"first_text_post_wall_ms": 1700000000180,
			"num_turns": 1,
			"total_cost_usd": 0.01
		}`)

		msg, err := ParseMessage(raw)
		require.NoError(t, err)
		res, ok := msg.(ResultMessage)
		require.True(t, ok, "expected ResultMessage, got %T", msg)

		require.NotNil(t, res.FirstStreamPostQueueWaitMs)
		assert.Equal(t, int64(45), *res.FirstStreamPostQueueWaitMs)
		assert.Equal(t, FirstPostQueuedBehindRetryBackoff,
			res.FirstStreamPostQueuedBehind)

		require.NotNil(t, res.FirstTextPostMs)
		assert.Equal(t, int64(180), *res.FirstTextPostMs)
		require.NotNil(t, res.FirstTextPostWallMs)
		assert.Equal(t, int64(1700000000180), *res.FirstTextPostWallMs)

		// The first text post trails the first stream post when the stream
		// opened with something other than text.
		require.NotNil(t, res.FirstStreamPostMs)
		assert.Greater(t, *res.FirstTextPostMs, *res.FirstStreamPostMs)
	})

	// A zero wait is real data, so it must survive as a present zero rather
	// than collapsing into the absent case.
	t.Run("zero queue wait is present, not absent", func(t *testing.T) {
		raw := []byte(`{
			"type": "result",
			"subtype": "success",
			"session_id": "s",
			"uuid": "11111111-1111-1111-1111-111111111111",
			"is_error": false,
			"first_stream_post_queue_wait_ms": 0,
			"first_stream_post_queued_behind": "none"
		}`)

		msg, err := ParseMessage(raw)
		require.NoError(t, err)
		res, ok := msg.(ResultMessage)
		require.True(t, ok)

		require.NotNil(t, res.FirstStreamPostQueueWaitMs)
		assert.Equal(t, int64(0), *res.FirstStreamPostQueueWaitMs)
		assert.Equal(t, FirstPostQueuedBehindNone, res.FirstStreamPostQueuedBehind)
	})

	t.Run("absent on a result that omits them", func(t *testing.T) {
		raw := []byte(`{
			"type": "result",
			"subtype": "success",
			"session_id": "s",
			"uuid": "11111111-1111-1111-1111-111111111111",
			"is_error": false,
			"result": "done"
		}`)

		msg, err := ParseMessage(raw)
		require.NoError(t, err)
		res, ok := msg.(ResultMessage)
		require.True(t, ok)

		assert.Nil(t, res.FirstStreamPostQueueWaitMs)
		assert.Nil(t, res.FirstTextPostMs)
		assert.Nil(t, res.FirstTextPostWallMs)
		// Empty is distinct from "none": the producer said nothing.
		assert.Empty(t, res.FirstStreamPostQueuedBehind)
		assert.NotEqual(t, FirstPostQueuedBehindNone,
			res.FirstStreamPostQueuedBehind)
	})

	t.Run("all queued-behind members round-trip", func(t *testing.T) {
		all := []FirstPostQueuedBehind{
			FirstPostQueuedBehindDurablePost,
			FirstPostQueuedBehindEphemeralPost,
			FirstPostQueuedBehindRetryBackoff,
			FirstPostQueuedBehindHold,
			FirstPostQueuedBehindNone,
		}
		require.Len(t, all, 5, "TS union has 5 members at sdk.d.ts L5435")

		for _, v := range all {
			raw := []byte(`{
				"type": "result",
				"subtype": "success",
				"session_id": "s",
				"uuid": "11111111-1111-1111-1111-111111111111",
				"is_error": false,
				"first_stream_post_queued_behind": "` + string(v) + `"
			}`)
			msg, err := ParseMessage(raw)
			require.NoError(t, err)
			res, ok := msg.(ResultMessage)
			require.True(t, ok)
			assert.Equal(t, v, res.FirstStreamPostQueuedBehind)
		}
	})

	// Open set: a newer CLI may name a queueing cause this SDK predates.
	t.Run("unknown queued-behind survives", func(t *testing.T) {
		raw := []byte(`{
			"type": "result",
			"subtype": "success",
			"session_id": "s",
			"uuid": "11111111-1111-1111-1111-111111111111",
			"is_error": false,
			"first_stream_post_queued_behind": "some_new_queue"
		}`)

		msg, err := ParseMessage(raw)
		require.NoError(t, err)
		res, ok := msg.(ResultMessage)
		require.True(t, ok)
		assert.Equal(t, FirstPostQueuedBehind("some_new_queue"),
			res.FirstStreamPostQueuedBehind)
	})
}

// TestUserMessageInlinePastes covers the submit path and decode of
// inline_pastes, the sibling of pasted_content for pastes left in place.
func TestUserMessageInlinePastes(t *testing.T) {
	msg := UserMessage{
		Type: "user",
		Message: APIUserMessage{
			Role: "user",
			Content: []UserContentBlock{
				{Type: "text", Text: "fix this: panic: nil map"},
			},
		},
		InlinePastes: []string{"panic: nil map"},
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var got map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &got))
	assert.JSONEq(t, `["panic: nil map"]`, string(got["inline_pastes"]))

	data, err = json.Marshal(UserMessage{Type: "user"})
	require.NoError(t, err)
	got = nil
	require.NoError(t, json.Unmarshal(data, &got))
	assert.NotContains(t, got, "inline_pastes")

	var decoded UserMessage
	require.NoError(t, json.Unmarshal([]byte(`{
		"type": "user",
		"message": {"role": "user", "content": []},
		"parent_tool_use_id": null,
		"inline_pastes": ["a", "b"]
	}`), &decoded))
	assert.Equal(t, []string{"a", "b"}, decoded.InlinePastes)
}

// TestAssortedParityV0_3_290 covers the small v0.3.290 decode-side adds:
// init view_mode, informational tag, the task-notification session-inbox
// subkind and fireReason, provider_not_allowed, and the first-text-post
// queue timings.
func TestAssortedParityV0_3_290(t *testing.T) {
	t.Run("init view_mode", func(t *testing.T) {
		msg, err := ParseMessage([]byte(`{
			"type": "system", "subtype": "init",
			"uuid": "550e8400-e29b-41d4-a716-446655440800",
			"session_id": "s", "apiKeySource": "env", "cwd": "/w",
			"tools": [], "mcp_servers": [], "model": "m",
			"permissionMode": "default", "slash_commands": [],
			"output_style": "default", "view_mode": "focus"
		}`))
		require.NoError(t, err)
		assert.Equal(t, ViewModeFocus, msg.(SystemMessage).ViewMode)
	})

	t.Run("informational tag", func(t *testing.T) {
		var got InformationalMessage
		require.NoError(t, json.Unmarshal([]byte(`{
			"type": "system", "subtype": "informational",
			"content": "Compacted", "level": "notice",
			"tag": "some_feature", "uuid": "u", "session_id": "s"
		}`), &got))
		assert.Equal(t, "some_feature", got.Tag)
	})

	t.Run("scheduled trigger fire reason and session inbox", func(t *testing.T) {
		var origin MessageOrigin
		require.NoError(t, json.Unmarshal([]byte(`{
			"kind": "task-notification",
			"subkind": "scheduled-trigger",
			"fireReason": "catch_up"
		}`), &origin))
		assert.Equal(t, MessageOriginSubkindScheduledTrigger, origin.Subkind)
		assert.Equal(t, "catch_up", origin.FireReason)

		require.NoError(t, json.Unmarshal([]byte(`{
			"kind": "task-notification", "subkind": "session-inbox"
		}`), &origin))
		assert.Equal(t, MessageOriginSubkindSessionInbox, origin.Subkind)
	})

	t.Run("external event", func(t *testing.T) {
		var origin MessageOrigin
		require.NoError(t, json.Unmarshal([]byte(`{
			"kind": "task-notification", "subkind": "external-event"
		}`), &origin))
		assert.Equal(t, MessageOriginSubkindExternalEvent, origin.Subkind)
	})

	t.Run("result startup reason and text post queue", func(t *testing.T) {
		var got ResultMessage
		require.NoError(t, json.Unmarshal([]byte(`{
			"type": "result", "subtype": "success",
			"startup_failure_reason": "provider_not_allowed",
			"first_text_post_queue_wait_ms": 42,
			"first_text_post_queued_behind": "durable_post"
		}`), &got))
		assert.Equal(t, StartupFailureProviderNotAllowed, got.StartupFailureReason)
		require.NotNil(t, got.FirstTextPostQueueWaitMs)
		assert.Equal(t, int64(42), *got.FirstTextPostQueueWaitMs)
		assert.Equal(t, FirstPostQueuedBehind("durable_post"), got.FirstTextPostQueuedBehind)
	})
}

// TestResultInvalidConfigFile decodes the frame CLI 2.1.325 writes for a
// global config file that does not parse (sdk.d.ts v0.3.325 L6197).
func TestResultInvalidConfigFile(t *testing.T) {
	raw := []byte(`{"type":"result","subtype":"error_during_execution",` +
		`"duration_ms":0,"is_error":true,"num_turns":0,"session_id":"s",` +
		`"total_cost_usd":0,"uuid":"u","errors":["Configuration error in /c/.claude.json"],` +
		`"startup_failure_reason":"config_file_invalid",` +
		`"invalid_config_file":{"path":"/c/.claude.json","is_global":true,` +
		`"backup_searched":true,"backup_path":"/c/backups/.claude.json.backup.1"}}`)

	msg, err := ParseMessage(raw)
	require.NoError(t, err)
	res, ok := msg.(ResultMessage)
	require.True(t, ok)
	require.NotNil(t, res.InvalidConfigFile)
	assert.Equal(t, InvalidConfigFile{
		Path:           "/c/.claude.json",
		IsGlobal:       true,
		BackupSearched: true,
		BackupPath:     "/c/backups/.claude.json.backup.1",
	}, *res.InvalidConfigFile)

	data, err := json.Marshal(ResultMessage{Type: "result"})
	require.NoError(t, err)
	assert.NotContains(t, string(data), "invalid_config_file")
}

func TestResultStartupFailureManagedSettingsNotDelivered(t *testing.T) {
	raw := []byte(`{"type":"result","subtype":"error_during_execution",` +
		`"session_id":"s","uuid":"u","is_error":true,"duration_ms":0,` +
		`"num_turns":0,"total_cost_usd":0,` +
		`"startup_failure_reason":"managed_settings_not_delivered"}`)
	msg, err := ParseMessage(raw)
	require.NoError(t, err)
	res, ok := msg.(ResultMessage)
	require.True(t, ok)
	assert.Equal(t, StartupFailureManagedSettingsNotDelivered, res.StartupFailureReason)
}

func TestResultStartupFailureInitializeFieldsNotDelivered(t *testing.T) {
	raw := []byte(`{"type":"result","subtype":"error_during_execution",` +
		`"session_id":"s","uuid":"u","is_error":true,"duration_ms":0,` +
		`"num_turns":0,"total_cost_usd":0,` +
		`"startup_failure_reason":"initialize_fields_not_delivered"}`)
	msg, err := ParseMessage(raw)
	require.NoError(t, err)
	res, ok := msg.(ResultMessage)
	require.True(t, ok)
	assert.Equal(t, StartupFailureInitializeFieldsNotDelivered, res.StartupFailureReason)
}

// TestSystemInitPluginErrorManagedLock covers plugin_errors[].managed_lock
// (sdk.d.ts v0.3.325 L6563).
func TestSystemInitPluginErrorManagedLock(t *testing.T) {
	raw := []byte(`{"type":"system","subtype":"init","session_id":"s","uuid":"u",` +
		`"plugin_errors":[` +
		`{"plugin":"inline[0]","type":"generic-error","message":"m","path":"/p",` +
		`"managed_lock":{"plugin_enabled":true,"name":"fmt","marketplace":"acme"}},` +
		`{"plugin":"inline[1]","type":"generic-error","message":"m","path":"/q",` +
		`"managed_lock":{"plugin_enabled":false,"name":"lint"}},` +
		`{"plugin":"x@y","type":"generic-error","message":"m"}]}`)
	msg, err := ParseMessage(raw)
	require.NoError(t, err)
	sys, ok := msg.(SystemMessage)
	require.True(t, ok, "got %T", msg)
	require.Len(t, sys.PluginErrors, 3)
	require.NotNil(t, sys.PluginErrors[0].ManagedLock)
	assert.Equal(t, PluginManagedLock{PluginEnabled: true, Name: "fmt", Marketplace: "acme"},
		*sys.PluginErrors[0].ManagedLock)
	require.NotNil(t, sys.PluginErrors[1].ManagedLock)
	assert.Equal(t, PluginManagedLock{PluginEnabled: false, Name: "lint"},
		*sys.PluginErrors[1].ManagedLock)
	assert.Nil(t, sys.PluginErrors[2].ManagedLock)
}

// TestTaskNotificationUnfinishedAtResume covers the v0.3.337 task_notification
// additions: reason unfinished_at_resume with task_type, and a shell task's
// duration_ms (sdk.d.ts L7012-L7034).
func TestTaskNotificationUnfinishedAtResume(t *testing.T) {
	msg, err := ParseMessage([]byte(`{"type":"system",` +
		`"subtype":"task_notification","task_id":"a1","status":"failed",` +
		`"reason":"unfinished_at_resume","task_type":"local_agent",` +
		`"output_file":"","summary":"","session_id":"s","uuid":"u"}`))
	require.NoError(t, err)
	n, ok := msg.(TaskNotificationMessage)
	require.True(t, ok)
	assert.Equal(t, TaskEndReasonUnfinishedAtResume, n.Reason)
	assert.Equal(t, "local_agent", n.TaskType)
	assert.Nil(t, n.DurationMS)

	msg, err = ParseMessage([]byte(`{"type":"system",` +
		`"subtype":"task_notification","task_id":"b1","status":"completed",` +
		`"output_file":"/tmp/b1.out","summary":"done","duration_ms":4210,` +
		`"session_id":"s","uuid":"u"}`))
	require.NoError(t, err)
	n, ok = msg.(TaskNotificationMessage)
	require.True(t, ok)
	assert.Empty(t, n.Reason)
	require.NotNil(t, n.DurationMS)
	assert.EqualValues(t, 4210, *n.DurationMS)
}

// TestToolProgressHeartbeatDescription covers tool_progress description, which
// CLI 2.1.337 sets on heartbeat frames (sdk.d.ts v0.3.337 L7200).
func TestToolProgressHeartbeatDescription(t *testing.T) {
	msg, err := ParseMessage([]byte(`{"type":"tool_progress",` +
		`"tool_use_id":"t1","tool_name":"Bash","parent_tool_use_id":null,` +
		`"elapsed_time_seconds":30,"heartbeat":true,` +
		`"description":"Running the test suite","session_id":"s","uuid":"u"}`))
	require.NoError(t, err)
	p, ok := msg.(ToolProgressMessage)
	require.True(t, ok)
	assert.True(t, p.Heartbeat)
	assert.Equal(t, "Running the test suite", p.Description)
}
