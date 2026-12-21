//go:build integration

package claudeagent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestIntegrationGetTaskOutputTaskID has a scripted model start a background
// Bash task, then checks get_task_output names the task it answers (sdk.d.ts
// v0.3.353 L5019). The scripted API needs no credentials.
func TestIntegrationGetTaskOutputTaskID(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.353")

	const (
		prompt    = "Task output probe: start the command."
		toolUseID = "toolu_task_output_probe"
	)
	api := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			offersBash, answersTool := scriptedTurnShape(body)

			switch {
			case r.URL.Path != "/v1/messages" || !offersBash ||
				!strings.Contains(string(body), prompt):

				http.Error(w, `{"type":"error","error":`+
					`{"type":"invalid_request_error","message":"scripted"}}`,
					http.StatusBadRequest)

			case answersTool:
				writeScriptedTurn(w, map[string]interface{}{
					"type": "text", "text": "",
				}, map[string]interface{}{
					"type": "text_delta", "text": "started",
				}, "end_turn", nil)

			default:
				input, _ := json.Marshal(map[string]interface{}{
					"command":           "echo tick-1; echo tick-2; sleep 30",
					"run_in_background": true,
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

	opts := append(isolatedClientOptions(t),
		WithCwd(t.TempDir()),
		WithEnv(map[string]string{
			"ANTHROPIC_BASE_URL":      api.URL,
			"ANTHROPIC_API_KEY":       "sk-ant-fake",
			"CLAUDE_CODE_OAUTH_TOKEN": "",
		}),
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

	require.NoError(t, stream.Send(ctx, prompt))

	var taskID string
	for msg := range stream.Messages() {
		if started, ok := msg.(TaskStartedMessage); ok {
			taskID = started.TaskID
			break
		}
		if r, ok := msg.(ResultMessage); ok {
			t.Fatalf("turn ended before task_started: %s", r.Result)
		}
	}
	require.NotEmpty(t, taskID)

	var got *SDKControlGetTaskOutputResponse
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		got, err = stream.GetTaskOutput(ctx, taskID)
		require.NoError(t, err)
		if strings.Contains(got.Output, "tick-2") {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}

	require.NotNil(t, got)
	assert.Contains(t, got.Output, "tick-1\ntick-2")
	assert.Equal(t, taskID, got.TaskID,
		"the reply must name the task it answers")
}
