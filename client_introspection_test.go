package claudeagent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func storeInitResponse(p *Protocol, init *SDKControlInitializeResponse) {
	p.initResponse.Store(init)
	p.initialized.Store(true)
}

func canonicalInitResponse() *SDKControlInitializeResponse {
	return &SDKControlInitializeResponse{
		Commands: []SlashCommand{
			{Name: "help", Description: "show help", ArgumentHint: ""},
			{Name: "model", Description: "switch model", ArgumentHint: "<name>"},
		},
		Agents: []AgentInfo{
			{Name: "Explore", Description: "exploratory agent", Model: "haiku"},
		},
		OutputStyle:           "default",
		AvailableOutputStyles: []string{"default", "concise"},
		Models: []ModelInfo{
			{Value: "claude-sonnet-4-5-20250929", DisplayName: "Sonnet 4.5", Description: "balanced"},
		},
		Account: AccountInfo{
			Email:            "user@example.com",
			Organization:     "ACME",
			SubscriptionType: "pro",
			TokenSource:      "oauth",
			APIKeySource:     "user",
			APIProvider:      APIProviderFirstParty,
		},
		FastModeState: "off",
	}
}

func TestStreamInitializationResultClonesCachedInit(t *testing.T) {
	stream, _, protocol := newStreamControlTest(nil)
	storeInitResponse(protocol, canonicalInitResponse())

	got, err := stream.InitializationResult()
	require.NoError(t, err)
	require.NotNil(t, got)

	assert.Equal(t, "default", got.OutputStyle)
	require.Len(t, got.Commands, 2)
	assert.Equal(t, "help", got.Commands[0].Name)
	assert.Equal(t, APIProviderFirstParty, got.Account.APIProvider)

	// Mutate the returned slices/structs; second call must not see the mutation.
	got.Commands[0].Name = "mutated"
	got.Models = append(got.Models, ModelInfo{Value: "extra"})

	again, err := stream.InitializationResult()
	require.NoError(t, err)
	assert.Equal(t, "help", again.Commands[0].Name)
	assert.Len(t, again.Models, 1)
}

func TestStreamSupportedCommandsReadsCachedInit(t *testing.T) {
	stream, _, protocol := newStreamControlTest(nil)
	storeInitResponse(protocol, canonicalInitResponse())

	cmds, err := stream.SupportedCommands(context.Background())
	require.NoError(t, err)
	require.Len(t, cmds, 2)
	assert.Equal(t, "model", cmds[1].Name)

	cmds[0].Name = "mutated"
	again, err := stream.SupportedCommands(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "help", again[0].Name)
}

func TestStreamSupportedModelsReadsCachedInit(t *testing.T) {
	stream, _, protocol := newStreamControlTest(nil)
	storeInitResponse(protocol, canonicalInitResponse())

	models, err := stream.SupportedModels(context.Background())
	require.NoError(t, err)
	require.Len(t, models, 1)
	assert.Equal(t, "Sonnet 4.5", models[0].DisplayName)

	models[0].Value = "mutated"
	again, err := stream.SupportedModels(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "claude-sonnet-4-5-20250929", again[0].Value)
}

func TestModelInfoResolvedModelRoundTrip(t *testing.T) {
	// Alias rows carry resolvedModel; explicit-id rows omit it.
	raw := []byte(`{"value":"sonnet","displayName":"Sonnet","description":"balanced","resolvedModel":"claude-sonnet-5"}`)

	var info ModelInfo
	require.NoError(t, json.Unmarshal(raw, &info))
	assert.Equal(t, "sonnet", info.Value)
	assert.Equal(t, "claude-sonnet-5", info.ResolvedModel)

	// Absent on explicit-id rows: omitempty drops it on the way out.
	out, err := json.Marshal(ModelInfo{Value: "claude-opus-4-8", DisplayName: "Opus", Description: "deep"})
	require.NoError(t, err)
	assert.NotContains(t, string(out), "resolvedModel")
}

func TestModelInfoPricingFieldsRoundTrip(t *testing.T) {
	raw := []byte(`{"value":"opus","displayName":"Opus","description":"deep","canonicalModel":"claude-opus-4-7","provider":"anthropicGoogleCloud"}`)

	var info ModelInfo
	require.NoError(t, json.Unmarshal(raw, &info))
	assert.Equal(t, "claude-opus-4-7", info.CanonicalModel)
	assert.Equal(t, "anthropicGoogleCloud", info.Provider)

	// Both are omitempty: rows without pricing metadata drop them.
	out, err := json.Marshal(ModelInfo{Value: "sonnet", DisplayName: "Sonnet", Description: "balanced"})
	require.NoError(t, err)
	assert.NotContains(t, string(out), "canonicalModel")
	assert.NotContains(t, string(out), "provider")
}

func TestStreamSupportedAgentsReadsCachedInit(t *testing.T) {
	stream, _, protocol := newStreamControlTest(nil)
	storeInitResponse(protocol, canonicalInitResponse())

	agents, err := stream.SupportedAgents(context.Background())
	require.NoError(t, err)
	require.Len(t, agents, 1)
	assert.Equal(t, "Explore", agents[0].Name)

	agents[0].Name = "mutated"
	again, err := stream.SupportedAgents(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "Explore", again[0].Name)
}

func TestStreamAccountInfoReadsCachedInit(t *testing.T) {
	stream, _, protocol := newStreamControlTest(nil)
	storeInitResponse(protocol, canonicalInitResponse())

	acct, err := stream.AccountInfo(context.Background())
	require.NoError(t, err)
	require.NotNil(t, acct)
	assert.Equal(t, "user@example.com", acct.Email)
	assert.Equal(t, APIProviderFirstParty, acct.APIProvider)

	acct.Email = "mutated@example.com"
	again, err := stream.AccountInfo(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "user@example.com", again.Email)
}

func TestStreamCachedReadersNotInitialized(t *testing.T) {
	stream, _, _ := newStreamControlTest(nil)

	_, err := stream.InitializationResult()
	assert.True(t, errors.Is(err, ErrNotInitialized))

	_, err = stream.SupportedCommands(context.Background())
	assert.True(t, errors.Is(err, ErrNotInitialized))

	_, err = stream.SupportedModels(context.Background())
	assert.True(t, errors.Is(err, ErrNotInitialized))

	_, err = stream.SupportedAgents(context.Background())
	assert.True(t, errors.Is(err, ErrNotInitialized))

	_, err = stream.AccountInfo(context.Background())
	assert.True(t, errors.Is(err, ErrNotInitialized))
}

func TestStreamMcpServerStatusParsesMcpServersField(t *testing.T) {
	stream, transport, _ := newStreamControlTest(func(req SDKControlRequest) SDKControlResponse {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "success",
				RequestID: req.RequestID,
				Response: map[string]interface{}{
					"mcpServers": []interface{}{
						map[string]interface{}{
							"name":   "foo",
							"status": "connected",
							"serverInfo": map[string]interface{}{
								"name":    "foo",
								"version": "1.0",
							},
						},
						map[string]interface{}{
							"name":   "bar",
							"status": "needs-auth",
						},
					},
				},
			},
		}
	})

	got, err := stream.McpServerStatus(context.Background())
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "foo", got[0].Name)
	assert.Equal(t, McpServerStateConnected, got[0].Status)
	require.NotNil(t, got[0].ServerInfo)
	assert.Equal(t, "1.0", got[0].ServerInfo.Version)
	assert.Equal(t, McpServerStateNeedsAuth, got[1].Status)
	assert.Nil(t, got[1].ServerInfo)

	_, generic := decodeWrittenSDKControlRequest(t, transport)
	body := genericRequestBody(t, generic)
	assert.Equal(t, "mcp_status", body["subtype"])
}

func TestStreamMcpServerStatusMissingFieldErrors(t *testing.T) {
	stream, _, _ := newStreamControlTest(func(req SDKControlRequest) SDKControlResponse {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "success",
				RequestID: req.RequestID,
				Response: map[string]interface{}{
					"servers": []interface{}{},
				},
			},
		}
	})

	_, err := stream.McpServerStatus(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "mcpServers")
}

func TestStreamGetContextUsageParsesCanonicalPayload(t *testing.T) {
	payload := map[string]interface{}{
		"categories": []interface{}{
			map[string]interface{}{"name": "system", "tokens": 1200, "color": "#fff"},
			map[string]interface{}{"name": "tools", "tokens": 800, "color": "#aaa", "isDeferred": true},
		},
		"totalTokens":  2000,
		"maxTokens":    200000,
		"rawMaxTokens": 200000,
		"percentage":   1.0,
		"gridRows": []interface{}{
			[]interface{}{
				map[string]interface{}{
					"color": "#fff", "isFilled": true, "categoryName": "system",
					"tokens": 1200, "percentage": 0.6, "squareFullness": 1.0,
				},
			},
		},
		"model":       "claude-sonnet-4-5-20250929",
		"memoryFiles": []interface{}{map[string]interface{}{"path": "/CLAUDE.md", "type": "project", "tokens": 100}},
		"mcpTools": []interface{}{
			map[string]interface{}{"name": "search", "serverName": "foo", "tokens": 50, "isLoaded": true},
		},
		"agents": []interface{}{
			map[string]interface{}{"agentType": "Explore", "source": "builtin", "tokens": 30},
		},
		"slashCommands": map[string]interface{}{
			"totalCommands": 10, "includedCommands": 8, "tokens": 200,
		},
		"deferredBuiltinTools": []interface{}{
			map[string]interface{}{"name": "Write", "tokens": 40, "isLoaded": false},
		},
		"systemTools": []interface{}{
			map[string]interface{}{"name": "Read", "tokens": 25},
		},
		"systemPromptSections": []interface{}{
			map[string]interface{}{"name": "preamble", "tokens": 75},
		},
		"skills": map[string]interface{}{
			"totalSkills":    5,
			"includedSkills": 3,
			"tokens":         60,
			"skillFrontmatter": []interface{}{
				map[string]interface{}{"name": "init", "source": "user", "tokens": 20},
			},
		},
		"autoCompactThreshold": 0.85,
		"messageBreakdown": map[string]interface{}{
			"toolCallTokens":          12,
			"toolResultTokens":        18,
			"attachmentTokens":        4,
			"assistantMessageTokens":  300,
			"userMessageTokens":       200,
			"redirectedContextTokens": 0,
			"unattributedTokens":      6,
			"toolCallsByType": []interface{}{
				map[string]interface{}{
					"name": "Read", "callTokens": 4, "resultTokens": 8,
				},
			},
			"attachmentsByType": []interface{}{
				map[string]interface{}{"name": "image", "tokens": 4},
			},
		},
		"isAutoCompactEnabled": true,
		"apiUsage": map[string]interface{}{
			"input_tokens": 100, "output_tokens": 50,
			"cache_creation_input_tokens": 0, "cache_read_input_tokens": 0,
		},
	}

	stream, _, _ := newStreamControlTest(func(req SDKControlRequest) SDKControlResponse {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "success",
				RequestID: req.RequestID,
				Response:  payload,
			},
		}
	})

	got, err := stream.GetContextUsage(context.Background())
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, 2000, got.TotalTokens)
	assert.Equal(t, "claude-sonnet-4-5-20250929", got.Model)
	require.Len(t, got.Categories, 2)
	assert.True(t, got.Categories[1].IsDeferred)
	require.NotNil(t, got.SlashCommands)
	assert.Equal(t, 8, got.SlashCommands.IncludedCommands)
	require.NotNil(t, got.APIUsage)
	assert.Equal(t, 100, got.APIUsage.InputTokens)
	assert.True(t, got.IsAutoCompactEnabled)

	require.Len(t, got.DeferredBuiltinTools, 1)
	assert.Equal(t, "Write", got.DeferredBuiltinTools[0].Name)
	assert.False(t, got.DeferredBuiltinTools[0].IsLoaded)

	require.Len(t, got.SystemTools, 1)
	assert.Equal(t, "Read", got.SystemTools[0].Name)

	require.Len(t, got.SystemPromptSections, 1)
	assert.Equal(t, "preamble", got.SystemPromptSections[0].Name)

	require.NotNil(t, got.Skills)
	assert.Equal(t, 5, got.Skills.TotalSkills)
	require.Len(t, got.Skills.SkillFrontmatter, 1)
	assert.Equal(t, "init", got.Skills.SkillFrontmatter[0].Name)

	require.NotNil(t, got.AutoCompactThreshold)
	assert.InDelta(t, 0.85, *got.AutoCompactThreshold, 1e-9)

	require.NotNil(t, got.MessageBreakdown)
	assert.Equal(t, 300, got.MessageBreakdown.AssistantMessageTokens)
	require.Len(t, got.MessageBreakdown.ToolCallsByType, 1)
	assert.Equal(t, 8, got.MessageBreakdown.ToolCallsByType[0].ResultTokens)
	require.Len(t, got.MessageBreakdown.AttachmentsByType, 1)
	assert.Equal(t, "image", got.MessageBreakdown.AttachmentsByType[0].Name)
}

// TestStreamGetContextUsageProvenance covers the v0.3.310 additions: the
// stable category id, the per-server mcp_instructions split, and plugin
// provenance on agent and skill rows.
func TestStreamGetContextUsageProvenance(t *testing.T) {
	payload := map[string]interface{}{
		"categories": []interface{}{
			map[string]interface{}{
				"id": "mcp_instructions", "name": "MCP instructions",
				"tokens": 90, "color": "#abc", "kind": "used",
			},
			map[string]interface{}{
				"name": "Old CLI row", "tokens": 10, "color": "#def",
			},
		},
		"mcpInstructions": []interface{}{
			map[string]interface{}{"serverName": "My Server", "tokens": 90},
		},
		"agents": []interface{}{
			map[string]interface{}{
				"agentType": "docs:writer", "source": "plugin",
				"pluginId": "docs@acme", "path": "/p/agents/writer.md",
				"tokens": 30,
			},
		},
		"skills": map[string]interface{}{
			"totalSkills": 1, "includedSkills": 1, "tokens": 20,
			"skillFrontmatter": []interface{}{
				map[string]interface{}{
					"name": "lint", "source": "plugin",
					"pluginName": "docs", "pluginId": "docs@acme",
					"path": "/p/skills/lint/SKILL.md", "tokens": 20,
				},
			},
		},
	}

	stream, _, _ := newStreamControlTest(func(req SDKControlRequest) SDKControlResponse {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "success",
				RequestID: req.RequestID,
				Response:  payload,
			},
		}
	})

	got, err := stream.GetContextUsage(context.Background())
	require.NoError(t, err)

	require.Len(t, got.Categories, 2)
	assert.Equal(t, ContextUsageCategoryMcpInstructions, got.Categories[0].ID)
	assert.Empty(t, got.Categories[1].ID, "a CLI that predates id sends none")

	require.Len(t, got.McpInstructions, 1)
	assert.Equal(t, ContextUsageMcpInstructions{
		ServerName: "My Server", Tokens: 90,
	}, got.McpInstructions[0])

	require.Len(t, got.Agents, 1)
	assert.Equal(t, "docs@acme", got.Agents[0].PluginID)
	assert.Equal(t, "/p/agents/writer.md", got.Agents[0].Path)

	require.NotNil(t, got.Skills)
	require.Len(t, got.Skills.SkillFrontmatter, 1)
	skill := got.Skills.SkillFrontmatter[0]
	assert.Equal(t, "docs", skill.PluginName)
	assert.Equal(t, "docs@acme", skill.PluginID)
	assert.Equal(t, "/p/skills/lint/SKILL.md", skill.Path)
}

func TestStreamGetContextUsageApiUsageNullable(t *testing.T) {
	payload := map[string]interface{}{
		"categories":           []interface{}{},
		"totalTokens":          0,
		"maxTokens":            200000,
		"rawMaxTokens":         200000,
		"percentage":           0.0,
		"gridRows":             []interface{}{},
		"model":                "claude-sonnet-4-5-20250929",
		"memoryFiles":          []interface{}{},
		"mcpTools":             []interface{}{},
		"agents":               []interface{}{},
		"isAutoCompactEnabled": false,
		"apiUsage":             nil,
	}

	stream, _, _ := newStreamControlTest(func(req SDKControlRequest) SDKControlResponse {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "success",
				RequestID: req.RequestID,
				Response:  payload,
			},
		}
	})

	got, err := stream.GetContextUsage(context.Background())
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Nil(t, got.APIUsage)
}

func TestStreamGetUsageExperimentalParsesCanonicalPayload(t *testing.T) {
	payload := map[string]interface{}{
		"session": map[string]interface{}{
			"total_cost_usd":        1.25,
			"total_api_duration_ms": 4200,
			"total_duration_ms":     9000,
			"total_lines_added":     120,
			"total_lines_removed":   40,
			"model_usage": map[string]interface{}{
				"claude-opus-4-8": map[string]interface{}{
					"inputTokens": 1000, "outputTokens": 500, "costUSD": 1.25,
				},
			},
		},
		"subscription_type":     "max",
		"rate_limits_available": true,
		"rate_limits": map[string]interface{}{
			"five_hour": map[string]interface{}{
				"utilization": 43.0, "utilization_precise": 42.5,
				"resets_at": "2026-06-15T20:00:00Z",
			},
			"seven_day": nil,
			"model_scoped": []interface{}{
				map[string]interface{}{
					"display_name": "Fable", "utilization": 60.0,
					"utilization_precise": 59.7,
					"resets_at":           "2026-06-22T00:00:00Z",
				},
				map[string]interface{}{
					"display_name": "Opus", "utilization": nil, "resets_at": nil,
				},
			},
			"extra_usage": map[string]interface{}{
				"is_enabled": true, "monthly_limit": 50.0,
				"used_credits": 12.5, "utilization": 25.0, "currency": "USD",
			},
		},
		"behaviors": map[string]interface{}{
			"day": map[string]interface{}{
				"request_count": 10, "session_count": 3,
				"behaviors": []interface{}{
					map[string]interface{}{"key": "cache_miss", "pct": 30.0, "count": 3},
					map[string]interface{}{"key": "max_effort", "pct": 12.0, "count": 2},
				},
				"recommendations": []interface{}{
					map[string]interface{}{
						"key": "cache_miss", "pct": 30.0,
						"title": "Keep sessions warm", "detail": "3 cold starts",
					},
					map[string]interface{}{
						"key": "max_effort", "pct": 12.0,
						"title": "Lower effort for routine work",
					},
				},
				"fix": map[string]interface{}{
					"keys":     []interface{}{"max_effort"},
					"messages": []interface{}{"/effort high"},
				},
				"agents":      []interface{}{map[string]interface{}{"name": "Explore", "pct": 20.0}},
				"skills":      []interface{}{},
				"plugins":     []interface{}{},
				"mcp_servers": []interface{}{map[string]interface{}{"name": "github", "pct": 5.0}},
			},
			"week": map[string]interface{}{
				"request_count": 70, "session_count": 14,
				"behaviors":   []interface{}{},
				"agents":      []interface{}{},
				"skills":      []interface{}{},
				"plugins":     []interface{}{},
				"mcp_servers": []interface{}{},
			},
		},
	}

	var gotSubtype string
	stream, _, _ := newStreamControlTest(func(req SDKControlRequest) SDKControlResponse {
		gotSubtype = req.Request.Subtype
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "success",
				RequestID: req.RequestID,
				Response:  payload,
			},
		}
	})

	got, err := stream.GetUsageExperimental(context.Background())
	require.NoError(t, err)
	require.NotNil(t, got)

	assert.Equal(t, "get_usage", gotSubtype)

	assert.InDelta(t, 1.25, got.Session.TotalCostUSD, 1e-9)
	assert.Equal(t, 120, got.Session.TotalLinesAdded)
	require.Contains(t, got.Session.ModelUsage, "claude-opus-4-8")
	assert.Equal(t, 1000, got.Session.ModelUsage["claude-opus-4-8"].InputTokens)

	require.NotNil(t, got.SubscriptionType)
	assert.Equal(t, "max", *got.SubscriptionType)
	assert.True(t, got.RateLimitsAvailable)

	require.NotNil(t, got.RateLimits)
	require.NotNil(t, got.RateLimits.FiveHour)
	require.NotNil(t, got.RateLimits.FiveHour.Utilization)
	assert.InDelta(t, 43.0, *got.RateLimits.FiveHour.Utilization, 1e-9)
	require.NotNil(t, got.RateLimits.FiveHour.UtilizationPrecise)
	assert.InDelta(t, 42.5, *got.RateLimits.FiveHour.UtilizationPrecise, 1e-9)
	assert.Nil(t, got.RateLimits.SevenDay) // present-but-null window
	require.Len(t, got.RateLimits.ModelScoped, 2)
	assert.Equal(t, "Fable", got.RateLimits.ModelScoped[0].DisplayName)
	require.NotNil(t, got.RateLimits.ModelScoped[0].Utilization)
	assert.InDelta(t, 60.0, *got.RateLimits.ModelScoped[0].Utilization, 1e-9)
	require.NotNil(t, got.RateLimits.ModelScoped[0].UtilizationPrecise)
	assert.InDelta(t, 59.7, *got.RateLimits.ModelScoped[0].UtilizationPrecise, 1e-9)
	assert.Nil(t, got.RateLimits.ModelScoped[1].UtilizationPrecise)
	require.NotNil(t, got.RateLimits.ModelScoped[0].ResetsAt)
	assert.Equal(t, "Opus", got.RateLimits.ModelScoped[1].DisplayName)
	assert.Nil(t, got.RateLimits.ModelScoped[1].Utilization) // present-but-null
	assert.Nil(t, got.RateLimits.ModelScoped[1].ResetsAt)
	require.NotNil(t, got.RateLimits.ExtraUsage)
	assert.True(t, got.RateLimits.ExtraUsage.IsEnabled)
	require.NotNil(t, got.RateLimits.ExtraUsage.Currency)
	assert.Equal(t, "USD", *got.RateLimits.ExtraUsage.Currency)

	require.NotNil(t, got.Behaviors)
	assert.Equal(t, 10, got.Behaviors.Day.RequestCount)
	require.Len(t, got.Behaviors.Day.Behaviors, 2)
	assert.Equal(t, "cache_miss", got.Behaviors.Day.Behaviors[0].Key)
	assert.Equal(t, 3, got.Behaviors.Day.Behaviors[0].Count)
	assert.Equal(t, "max_effort", got.Behaviors.Day.Behaviors[1].Key)
	assert.Equal(t, []UsageRecommendation{
		{Key: "cache_miss", Pct: 30, Title: "Keep sessions warm",
			Detail: "3 cold starts"},
		{Key: "max_effort", Pct: 12,
			Title: "Lower effort for routine work"},
	}, got.Behaviors.Day.Recommendations)
	require.NotNil(t, got.Behaviors.Day.Fix)
	assert.Equal(t, []string{"max_effort"}, got.Behaviors.Day.Fix.Keys)
	assert.Equal(t, []string{"/effort high"}, got.Behaviors.Day.Fix.Messages)
	assert.Nil(t, got.Behaviors.Week.Fix, "absent when nothing can be fixed")
	require.Len(t, got.Behaviors.Day.Agents, 1)
	assert.Equal(t, "Explore", got.Behaviors.Day.Agents[0].Name)
	assert.Equal(t, 70, got.Behaviors.Week.RequestCount)
}

func TestStreamGetUsageExperimentalNullables(t *testing.T) {
	payload := map[string]interface{}{
		"session": map[string]interface{}{
			"total_cost_usd": 0.0, "total_api_duration_ms": 0,
			"total_duration_ms": 0, "total_lines_added": 0,
			"total_lines_removed": 0, "model_usage": map[string]interface{}{},
		},
		"subscription_type":     nil,
		"rate_limits_available": false,
		"rate_limits":           nil,
		"behaviors":             nil,
	}

	stream, _, _ := newStreamControlTest(func(req SDKControlRequest) SDKControlResponse {
		return SDKControlResponse{
			Type: "control_response",
			Response: SDKControlResponseBody{
				Subtype:   "success",
				RequestID: req.RequestID,
				Response:  payload,
			},
		}
	})

	got, err := stream.GetUsageExperimental(context.Background())
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Nil(t, got.SubscriptionType)
	assert.False(t, got.RateLimitsAvailable)
	assert.Nil(t, got.RateLimits)
	assert.Nil(t, got.Behaviors)
}

// Sanity-check that AccountInfo with apiProvider round-trips through JSON.
func TestAccountInfoAPIProviderJSON(t *testing.T) {
	tests := []struct {
		name     string
		provider APIProvider
		wantJSON string
	}{
		{
			name:     "bedrock",
			provider: APIProviderBedrock,
			wantJSON: `"apiProvider":"bedrock"`,
		},
		{
			name:     "gateway",
			provider: APIProviderGateway,
			wantJSON: `"apiProvider":"gateway"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := AccountInfo{Email: "x@y", APIProvider: tt.provider}
			bytes, err := json.Marshal(in)
			require.NoError(t, err)
			assert.Contains(t, string(bytes), tt.wantJSON)

			var out AccountInfo
			require.NoError(t, json.Unmarshal(bytes, &out))
			assert.Equal(t, tt.provider, out.APIProvider)
		})
	}
}

func TestAccountInfoAPIProviderGatewayUnmarshal(t *testing.T) {
	var acct AccountInfo
	require.NoError(t, json.Unmarshal([]byte(`{"apiProvider":"gateway","apiKeySource":"oauth"}`), &acct))

	assert.Equal(t, APIProviderGateway, acct.APIProvider)
	assert.Equal(t, "oauth", acct.APIKeySource)
}

func TestStreamGetContextUsageDetailWireShape(t *testing.T) {
	t.Run("summary sends detail", func(t *testing.T) {
		stream, transport, _ := newStreamControlTest(successSDKControlResponse)

		err := callWithTimeout(t, func(ctx context.Context) error {
			_, err := stream.GetContextUsage(ctx, GetContextUsageOptions{
				Detail: ContextUsageDetailSummary,
			})
			return err
		})
		require.NoError(t, err)

		assert.JSONEq(t,
			`{"type":"control_request","request_id":"req_1","request":{"subtype":"get_context_usage","detail":"summary"}}`,
			rawWrittenSDKControlRequest(t, transport),
		)
	})

	t.Run("no opts omits detail", func(t *testing.T) {
		stream, transport, _ := newStreamControlTest(successSDKControlResponse)

		err := callWithTimeout(t, func(ctx context.Context) error {
			_, err := stream.GetContextUsage(ctx)
			return err
		})
		require.NoError(t, err)

		assert.JSONEq(t,
			`{"type":"control_request","request_id":"req_1","request":{"subtype":"get_context_usage"}}`,
			rawWrittenSDKControlRequest(t, transport),
		)
	})
}

func TestStreamGetUsageSkipBehaviorsWireShape(t *testing.T) {
	t.Run("skip_behaviors true is sent", func(t *testing.T) {
		stream, transport, _ := newStreamControlTest(successSDKControlResponse)

		err := callWithTimeout(t, func(ctx context.Context) error {
			_, err := stream.GetUsageExperimental(ctx, GetUsageOptions{
				SkipBehaviors: true,
			})
			return err
		})
		require.NoError(t, err)

		assert.JSONEq(t,
			`{"type":"control_request","request_id":"req_1","request":{"subtype":"get_usage","skip_behaviors":true}}`,
			rawWrittenSDKControlRequest(t, transport),
		)
	})

	t.Run("false omits the key", func(t *testing.T) {
		stream, transport, _ := newStreamControlTest(successSDKControlResponse)

		err := callWithTimeout(t, func(ctx context.Context) error {
			_, err := stream.GetUsageExperimental(ctx)
			return err
		})
		require.NoError(t, err)

		assert.JSONEq(t,
			`{"type":"control_request","request_id":"req_1","request":{"subtype":"get_usage"}}`,
			rawWrittenSDKControlRequest(t, transport),
		)
	})
}

// TestContextUsageCategoryKind covers the v0.3.270 kind discriminator on
// get_context_usage rows. The doc is explicit that consumers must classify on
// it rather than on the English name, which the CLI is free to reword.
func TestContextUsageCategoryKind(t *testing.T) {
	t.Run("every row kind parses", func(t *testing.T) {
		raw := `{
			"categories": [
				{"name": "Messages", "tokens": 12000, "color": "blue", "kind": "used"},
				{"name": "Free space", "tokens": 80000, "color": "gray", "kind": "free"},
				{"name": "Autocompact buffer", "tokens": 8000, "color": "amber", "kind": "buffer"},
				{"name": "MCP tools (deferred)", "tokens": 4000, "color": "dim",
				 "isDeferred": true, "kind": "deferred"}
			],
			"totalTokens": 104000,
			"maxTokens": 200000,
			"rawMaxTokens": 200000,
			"percentage": 52
		}`
		var out SDKControlGetContextUsageResponse
		require.NoError(t, json.Unmarshal([]byte(raw), &out))
		require.Len(t, out.Categories, 4)

		assert.Equal(t, ContextUsageUsed, out.Categories[0].Kind)
		assert.Equal(t, ContextUsageFree, out.Categories[1].Kind)
		assert.Equal(t, ContextUsageBuffer, out.Categories[2].Kind)
		assert.Equal(t, ContextUsageDeferred, out.Categories[3].Kind)

		// The deferred row is the one place the old IsDeferred signal and
		// the new Kind overlap; they must agree.
		assert.True(t, out.Categories[3].IsDeferred)
	})

	t.Run("older CLI omits kind", func(t *testing.T) {
		raw := `{
			"categories": [{"name": "Messages", "tokens": 1, "color": "blue"}],
			"totalTokens": 1, "maxTokens": 2, "rawMaxTokens": 2, "percentage": 50
		}`
		var out SDKControlGetContextUsageResponse
		require.NoError(t, json.Unmarshal([]byte(raw), &out))
		require.Len(t, out.Categories, 1)
		assert.Empty(t, out.Categories[0].Kind)
	})
}

// TestStreamListPermissionRules covers the v0.3.270 list_permission_rules
// control request: the wire shape it sends, and the state it parses back.
func TestStreamListPermissionRules(t *testing.T) {
	t.Run("request wire shape", func(t *testing.T) {
		stream, transport, _ := newStreamControlTest(
			successSDKControlResponseWithPayload(map[string]interface{}{
				"state": map[string]interface{}{
					"rules":                []interface{}{},
					"workspaceDirectories": []interface{}{},
					"originalCwd":          "/repo",
					"managedOnly":          false,
				},
			}),
		)

		err := callWithTimeout(t, func(ctx context.Context) error {
			_, err := stream.ListPermissionRules(ctx)
			return err
		})
		require.NoError(t, err)

		assert.JSONEq(t,
			`{"type":"control_request","request_id":"req_1","request":{"subtype":"list_permission_rules"}}`,
			rawWrittenSDKControlRequest(t, transport),
		)
	})

	t.Run("parses rules, directories and provenance", func(t *testing.T) {
		stream, _, _ := newStreamControlTest(
			successSDKControlResponseWithPayload(map[string]interface{}{
				"state": map[string]interface{}{
					"rules": []interface{}{
						map[string]interface{}{
							"behavior": "allow",
							"source":   "userSettings",
							"rule":     "Bash(npm run:*)",
							"description": map[string]interface{}{
								"prefix":   "Any Bash command starting with",
								"emphasis": "npm run",
							},
							"editability": "persistent",
						},
						map[string]interface{}{
							"behavior":    "deny",
							"source":      "policySettings",
							"rule":        "Read(//etc/**)",
							"editability": "readonly",
						},
						map[string]interface{}{
							"behavior":    "ask",
							"source":      "cliArg",
							"rule":        "WebFetch",
							"editability": "session",
						},
					},
					"workspaceDirectories": []interface{}{
						map[string]interface{}{"path": "/repo", "source": "cliArg"},
						map[string]interface{}{"path": "/scratch", "source": "session"},
					},
					"originalCwd": "/repo",
					"managedOnly": false,
				},
			}),
		)

		var got *SDKControlPermissionRulesState
		err := callWithTimeout(t, func(ctx context.Context) error {
			var err error
			got, err = stream.ListPermissionRules(ctx)
			return err
		})
		require.NoError(t, err)
		require.Len(t, got.Rules, 3)

		assert.Equal(t, PermissionRuleBehaviorAllow, got.Rules[0].Behavior)
		assert.Equal(t, PermissionRuleSourceUserSettings, got.Rules[0].Source)
		assert.Equal(t, "Bash(npm run:*)", got.Rules[0].Rule)
		assert.Equal(t, PermissionRuleEditabilityPersistent, got.Rules[0].Editability)
		require.NotNil(t, got.Rules[0].Description)
		assert.Equal(t, "Any Bash command starting with", got.Rules[0].Description.Prefix)
		assert.Equal(t, "npm run", got.Rules[0].Description.Emphasis)
		assert.Empty(t, got.Rules[0].Description.Suffix)

		assert.Equal(t, PermissionRuleBehaviorDeny, got.Rules[1].Behavior)
		assert.Equal(t, PermissionRuleEditabilityReadonly, got.Rules[1].Editability)
		assert.Nil(t, got.Rules[1].Description,
			"no subtitle in the terminal means no description on the wire")

		assert.Equal(t, PermissionRuleBehaviorAsk, got.Rules[2].Behavior)
		assert.Equal(t, PermissionRuleEditabilitySession, got.Rules[2].Editability)

		require.Len(t, got.WorkspaceDirectories, 2)
		assert.Equal(t, "/scratch", got.WorkspaceDirectories[1].Path)
		assert.Equal(t, "session", got.WorkspaceDirectories[1].Source)
		assert.Equal(t, "/repo", got.OriginalCwd)
	})

	t.Run("rules are verbatim, not normalized", func(t *testing.T) {
		// Two spellings that parse identically each get their own entry, and
		// a rule may carry invisible characters by design. Both are why a
		// host must escape at display rather than trust the string.
		hidden := "Bash(rm\u200b -rf)"
		stream, _, _ := newStreamControlTest(
			successSDKControlResponseWithPayload(map[string]interface{}{
				"state": map[string]interface{}{
					"rules": []interface{}{
						map[string]interface{}{
							"behavior": "allow", "source": "userSettings",
							"rule": "Bash(ls)", "editability": "persistent",
						},
						map[string]interface{}{
							"behavior": "allow", "source": "projectSettings",
							"rule": "Bash(ls:*)", "editability": "persistent",
						},
						map[string]interface{}{
							"behavior": "deny", "source": "session",
							"rule": hidden, "editability": "session",
						},
					},
					"workspaceDirectories": []interface{}{},
					"originalCwd":          "/repo",
					"managedOnly":          false,
				},
			}),
		)

		var got *SDKControlPermissionRulesState
		err := callWithTimeout(t, func(ctx context.Context) error {
			var err error
			got, err = stream.ListPermissionRules(ctx)
			return err
		})
		require.NoError(t, err)
		require.Len(t, got.Rules, 3)
		assert.Equal(t, "Bash(ls)", got.Rules[0].Rule)
		assert.Equal(t, "Bash(ls:*)", got.Rules[1].Rule,
			"identically-parsing spellings are separate entries, not deduplicated")
		assert.Equal(t, hidden, got.Rules[2].Rule,
			"invisible characters survive the round trip untouched")
	})

	t.Run("managed-only marks other sources not in effect", func(t *testing.T) {
		stream, _, _ := newStreamControlTest(
			successSDKControlResponseWithPayload(map[string]interface{}{
				"state": map[string]interface{}{
					"rules": []interface{}{
						map[string]interface{}{
							"behavior": "allow", "source": "policySettings",
							"rule": "Bash(git status)", "editability": "readonly",
						},
						map[string]interface{}{
							"behavior": "allow", "source": "userSettings",
							"rule": "Bash(curl:*)", "editability": "readonly",
							"notInEffect": true,
						},
					},
					"workspaceDirectories": []interface{}{},
					"originalCwd":          "/repo",
					"managedOnly":          true,
					"errors": []interface{}{
						map[string]interface{}{
							"file":    "/repo/.claude/settings.json",
							"path":    "permissions.allow",
							"message": "expected array",
						},
					},
				},
			}),
		)

		var got *SDKControlPermissionRulesState
		err := callWithTimeout(t, func(ctx context.Context) error {
			var err error
			got, err = stream.ListPermissionRules(ctx)
			return err
		})
		require.NoError(t, err)
		assert.True(t, got.ManagedOnly)
		require.Len(t, got.Rules, 2)
		assert.False(t, got.Rules[0].NotInEffect, "the policy rule is the one that applies")
		assert.True(t, got.Rules[1].NotInEffect)
		assert.Equal(t, PermissionRuleEditabilityReadonly, got.Rules[1].Editability,
			"a not-in-effect row is always readonly")

		require.Len(t, got.Errors, 1)
		assert.Equal(t, "/repo/.claude/settings.json", got.Errors[0].File)
		assert.Equal(t, "permissions.allow", got.Errors[0].Path)
		assert.Equal(t, "expected array", got.Errors[0].Message)
	})

	t.Run("error", func(t *testing.T) {
		stream, _, _ := newStreamControlTest(
			controlErrorResponse("unknown subtype list_permission_rules"))

		err := callWithTimeout(t, func(ctx context.Context) error {
			_, err := stream.ListPermissionRules(ctx)
			return err
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unknown subtype")
	})
}

func TestStreamGetHooksListing(t *testing.T) {
	t.Run("request wire shape", func(t *testing.T) {
		stream, transport, _ := newStreamControlTest(
			successSDKControlResponseWithPayload(map[string]interface{}{
				"events":       []interface{}{},
				"hooks":        []interface{}{},
				"eventCatalog": []interface{}{},
				"policy": map[string]interface{}{
					"disabledByPolicy": false,
					"managedOnly":      false,
					"pluginOnly":       false,
					"allDisabled":      false,
					"policyHookCount":  0,
				},
			}),
		)

		err := callWithTimeout(t, func(ctx context.Context) error {
			_, err := stream.GetHooksListing(ctx)
			return err
		})
		require.NoError(t, err)

		assert.JSONEq(t,
			`{"type":"control_request","request_id":"req_1","request":{"subtype":"get_hooks_listing"}}`,
			rawWrittenSDKControlRequest(t, transport),
		)
	})

	t.Run("parses events, hooks, editable and policy", func(t *testing.T) {
		stream, _, _ := newStreamControlTest(
			successSDKControlResponseWithPayload(map[string]interface{}{
				"events": []interface{}{
					map[string]interface{}{
						"name":            "PreToolUse",
						"summary":         "before a tool runs",
						"supportsMatcher": true,
						"hookCount":       2,
					},
				},
				"hooks": []interface{}{
					map[string]interface{}{
						"event":        "PreToolUse",
						"matcher":      "Bash",
						"source":       "userSettings",
						"sourceLabel":  "User settings",
						"type":         "command",
						"displayText":  "guard.sh",
						"commandText":  "./guard.sh",
						"contentLabel": "Command",
						"timeout":      30,
						"editable": map[string]interface{}{
							"matcher": "Bash",
							"config": map[string]interface{}{
								"type":    "command",
								"command": "./guard.sh",
							},
						},
					},
					map[string]interface{}{
						"event":        "PreToolUse",
						"matcher":      "",
						"source":       "pluginHook",
						"sourceLabel":  "Plugin: sec-default",
						"pluginName":   "sec-default",
						"type":         "http",
						"displayText":  "audit endpoint",
						"commandText":  "https://audit.example/hook",
						"contentLabel": "URL",
						"disabled":     true,
						"editable": map[string]interface{}{
							"matcher":         "",
							"config":          map[string]interface{}{"type": "http"},
							"headersRedacted": true,
						},
					},
				},
				"eventCatalog": []interface{}{
					map[string]interface{}{
						"name":            "PreToolUse",
						"summary":         "before a tool runs",
						"supportsMatcher": true,
					},
					map[string]interface{}{
						"name":            "SessionStart",
						"summary":         "session begins",
						"supportsMatcher": false,
					},
				},
				"policy": map[string]interface{}{
					"disabledByPolicy": false,
					"managedOnly":      true,
					"pluginOnly":       false,
					"allDisabled":      false,
					"policyHookCount":  1,
				},
				"safeMode": map[string]interface{}{
					"managedHooksStillApply": true,
					"exitHint":               "restart without --safe-mode",
				},
				"errors": []interface{}{
					map[string]interface{}{
						"file":    "/repo/.claude/settings.json",
						"path":    "hooks",
						"message": "expected object",
					},
				},
			}),
		)

		var got *SDKControlGetHooksListingResponse
		err := callWithTimeout(t, func(ctx context.Context) error {
			var err error
			got, err = stream.GetHooksListing(ctx)
			return err
		})
		require.NoError(t, err)

		require.Len(t, got.Events, 1)
		assert.Equal(t, "PreToolUse", got.Events[0].Name)
		assert.True(t, got.Events[0].SupportsMatcher)
		assert.Equal(t, 2, got.Events[0].HookCount)

		require.Len(t, got.Hooks, 2)
		assert.Equal(t, "Bash", got.Hooks[0].Matcher)
		assert.Equal(t, 30, got.Hooks[0].Timeout)
		assert.False(t, got.Hooks[0].Disabled)
		require.NotNil(t, got.Hooks[0].Editable)
		assert.Equal(t, "./guard.sh", got.Hooks[0].Editable.Config["command"])
		assert.False(t, got.Hooks[0].Editable.HeadersRedacted)

		assert.Equal(t, "sec-default", got.Hooks[1].PluginName)
		assert.True(t, got.Hooks[1].Disabled,
			"a hook a policy blocks is listed with disabled set")
		require.NotNil(t, got.Hooks[1].Editable)
		assert.True(t, got.Hooks[1].Editable.HeadersRedacted)

		require.Len(t, got.EventCatalog, 2)
		assert.False(t, got.EventCatalog[1].SupportsMatcher)

		assert.True(t, got.Policy.ManagedOnly)
		assert.Equal(t, 1, got.Policy.PolicyHookCount)

		require.NotNil(t, got.SafeMode)
		assert.True(t, got.SafeMode.ManagedHooksStillApply)
		assert.Nil(t, got.BareMode)

		require.Len(t, got.Errors, 1)
		assert.Equal(t, "hooks", got.Errors[0].Path)
	})

	t.Run("error", func(t *testing.T) {
		stream, _, _ := newStreamControlTest(
			controlErrorResponse("unknown subtype get_hooks_listing"))

		err := callWithTimeout(t, func(ctx context.Context) error {
			_, err := stream.GetHooksListing(ctx)
			return err
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unknown subtype")
	})
}

// TestSetMaxThinkingTokensHighlights covers the highlights display mode added
// in TS SDK v0.3.278 (sdk.d.ts L2746 / L4779).
func TestSetMaxThinkingTokensHighlights(t *testing.T) {
	t.Run("rides the control request", func(t *testing.T) {
		body := SDKControlRequestBody{
			Subtype:         "set_max_thinking_tokens",
			ThinkingDisplay: &ThinkingDisplayOverride{Mode: thinkingDisplayPtr(ThinkingDisplayHighlights)},
		}

		raw, err := json.Marshal(body)
		require.NoError(t, err)

		var got map[string]interface{}
		require.NoError(t, json.Unmarshal(raw, &got))
		assert.Equal(t, "highlights", got["thinking_display"])
	})

	t.Run("round-trips back off the wire", func(t *testing.T) {
		var body SDKControlRequestBody
		require.NoError(t, json.Unmarshal([]byte(
			`{"subtype":"set_max_thinking_tokens","thinking_display":"highlights"}`,
		), &body))

		require.NotNil(t, body.ThinkingDisplay)
		require.NotNil(t, body.ThinkingDisplay.Mode)
		assert.Equal(t, ThinkingDisplayHighlights, *body.ThinkingDisplay.Mode)
	})

	// The option constructor is the only supported way to reach it.
	t.Run("WithThinkingDisplay carries it", func(t *testing.T) {
		var cfg setMaxThinkingTokensOptions
		WithThinkingDisplay(ThinkingDisplayHighlights)(&cfg)

		require.NotNil(t, cfg.display)
		require.NotNil(t, cfg.display.Mode)
		assert.Equal(t, ThinkingDisplayHighlights, *cfg.display.Mode)
	})

	// The spawn-time flag union does not include highlights, so this pins the
	// asymmetry rather than the behavior: if a future CLI starts accepting it
	// at spawn time, this is the test that should change.
	t.Run("spawn-time flag union excludes it", func(t *testing.T) {
		runner := NewMockSubprocessRunner()
		opts := &Options{
			Thinking: &ThinkingConfig{
				Type:    "adaptive",
				Display: ThinkingDisplaySummarized,
			},
		}
		transport := NewSubprocessTransportWithRunner(runner, opts)
		require.NoError(t, transport.Connect(context.Background()))
		defer transport.Close()

		assert.Contains(t, runner.StartArgs, "--thinking-display=summarized")
		assert.NotContains(t, runner.StartArgs, "highlights")
	})
}

func thinkingDisplayPtr(d ThinkingDisplay) *ThinkingDisplay { return &d }

// TestUpdateSettingsSources covers the userSettings source v0.3.278 adds
// alongside localSettings (sdk.d.ts L4812-4822).
func TestUpdateSettingsSources(t *testing.T) {
	t.Run("constants match the wire values", func(t *testing.T) {
		assert.Equal(t, SettingsSource("localSettings"), SettingsSourceLocal)
		assert.Equal(t, SettingsSource("userSettings"), SettingsSourceUser)
		assert.Equal(t, SettingsSource("projectConfig"),
			SettingsSourceProjectConfig)
	})

	// Each source carries its own allowlisted key, so both shapes need to
	// survive the marshal the way the CLI expects to read them.
	for _, tc := range []struct {
		name     string
		source   SettingsSource
		settings map[string]interface{}
		wantKey  string
	}{
		{
			name:     "localSettings writes outputStyle",
			source:   SettingsSourceLocal,
			settings: map[string]interface{}{"outputStyle": "Explanatory"},
			wantKey:  "outputStyle",
		},
		{
			name:     "userSettings writes effortLevel",
			source:   SettingsSourceUser,
			settings: map[string]interface{}{"effortLevel": "high"},
			wantKey:  "effortLevel",
		},
		{
			name:   "projectConfig writes the external includes answer",
			source: SettingsSourceProjectConfig,
			settings: map[string]interface{}{
				"hasClaudeMdExternalIncludesApproved": "false",
			},
			wantKey: "hasClaudeMdExternalIncludesApproved",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := SDKControlRequestBody{
				Subtype:        "update_settings",
				SettingsSource: string(tc.source),
				Settings:       &tc.settings,
			}

			raw, err := json.Marshal(body)
			require.NoError(t, err)

			var got map[string]interface{}
			require.NoError(t, json.Unmarshal(raw, &got))

			assert.Equal(t, string(tc.source), got["source"])
			settings, ok := got["settings"].(map[string]interface{})
			require.True(t, ok)
			assert.Contains(t, settings, tc.wantKey)
		})
	}
}

func TestStreamGetTaskOutput(t *testing.T) {
	t.Run("request wire shape and parse", func(t *testing.T) {
		stream, transport, _ := newStreamControlTest(
			successSDKControlResponseWithPayload(map[string]interface{}{
				"output":      "line 2\nline 3\n",
				"total_bytes": 20000,
				"truncated":   true,
				"task_id":     "bash_1",
			}),
		)

		var got *SDKControlGetTaskOutputResponse
		err := callWithTimeout(t, func(ctx context.Context) error {
			var err error
			got, err = stream.GetTaskOutput(ctx, "bash_1")
			return err
		})
		require.NoError(t, err)

		assert.JSONEq(t,
			`{"type":"control_request","request_id":"req_1","request":{"subtype":"get_task_output","task_id":"bash_1"}}`,
			rawWrittenSDKControlRequest(t, transport),
		)
		assert.Equal(t, "line 2\nline 3\n", got.Output)
		assert.Equal(t, int64(20000), got.TotalBytes)
		assert.True(t, got.Truncated)
		assert.Equal(t, "bash_1", got.TaskID)
	})

	t.Run("error", func(t *testing.T) {
		stream, _, _ := newStreamControlTest(
			controlErrorResponse("unknown task bash_9"))

		err := callWithTimeout(t, func(ctx context.Context) error {
			_, err := stream.GetTaskOutput(ctx, "bash_9")
			return err
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unknown task")
	})
}

func TestStreamReadMcpResource(t *testing.T) {
	t.Run("request wire shape and parse", func(t *testing.T) {
		stream, transport, _ := newStreamControlTest(
			successSDKControlResponseWithPayload(map[string]interface{}{
				"contents": []interface{}{
					map[string]interface{}{
						"uri":      "ui://widgets/chart.html",
						"mimeType": "text/html;profile=mcp-app",
						"text":     "<p>chart</p>",
						"_meta": map[string]interface{}{
							"ui": map[string]interface{}{
								"csp": map[string]interface{}{
									"connectDomains": []interface{}{"api.example.com"},
								},
							},
						},
					},
					map[string]interface{}{
						"uri":  "ui://widgets/logo.png",
						"blob": "iVBORw0KGgo=",
					},
				},
			}),
		)

		var got *SDKControlMcpReadResourceResponse
		err := callWithTimeout(t, func(ctx context.Context) error {
			var err error
			got, err = stream.ReadMcpResource(ctx, "widgets", "ui://widgets/chart.html")
			return err
		})
		require.NoError(t, err)

		// serverName is camelCase on the wire, like mcp_reconnect/mcp_toggle.
		assert.JSONEq(t,
			`{"type":"control_request","request_id":"req_1","request":{"subtype":"mcp_read_resource","serverName":"widgets","uri":"ui://widgets/chart.html"}}`,
			rawWrittenSDKControlRequest(t, transport),
		)

		require.Len(t, got.Contents, 2)
		assert.Equal(t, "<p>chart</p>", got.Contents[0].Text)
		assert.Equal(t, "text/html;profile=mcp-app", got.Contents[0].MimeType)
		assert.Contains(t, got.Contents[0].Meta, "ui")
		assert.Equal(t, "iVBORw0KGgo=", got.Contents[1].Blob)
		assert.Empty(t, got.Contents[1].Text)
	})

	t.Run("error", func(t *testing.T) {
		stream, _, _ := newStreamControlTest(
			controlErrorResponse("uri must use the ui:// scheme"))

		err := callWithTimeout(t, func(ctx context.Context) error {
			_, err := stream.ReadMcpResource(ctx, "widgets", "file:///etc/passwd")
			return err
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ui://")
	})
}
