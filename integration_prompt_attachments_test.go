//go:build integration

package claudeagent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rawUserFrame is a user message written to the CLI as is, for content the
// public UserContentBlock cannot carry yet, such as an image block.
type rawUserFrame json.RawMessage

func (rawUserFrame) MessageType() string { return "user" }

func (f rawUserFrame) MarshalJSON() ([]byte, error) { return f, nil }

// onePixelPNG is a valid 1x1 RGB PNG.
const onePixelPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC"

// TestIntegrationUserPromptSubmitAttachments sends a prompt with an image
// block and checks the UserPromptSubmit hook lists it (sdk.d.ts v0.3.353
// L11832). The hook fires before any model call, so no credentials are
// needed. The turn itself then retries against the dead base URL, so Close
// waits out its grace period: the run takes about 5s.
func TestIntegrationUserPromptSubmitAttachments(t *testing.T) {
	skipIfCLIOlderThan(t, "2.1.353")

	seen := make(chan UserPromptSubmitInput, 1)
	opts := append(isolatedClientOptions(t),
		WithEnv(map[string]string{
			"ANTHROPIC_BASE_URL":      "http://127.0.0.1:9",
			"ANTHROPIC_API_KEY":       "sk-ant-fake",
			"CLAUDE_CODE_OAUTH_TOKEN": "",
		}),
		WithHooks(map[HookType][]HookConfig{
			HookTypeUserPromptSubmit: {{
				Matcher: "*",
				Callback: func(ctx context.Context,
					input HookInput) (HookResult, error) {

					if ev, ok := input.(UserPromptSubmitInput); ok {
						select {
						case seen <- ev:
						default:
						}
					}
					return HookResult{Continue: true}, nil
				},
			}},
		}),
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

	frame, err := json.Marshal(map[string]interface{}{
		"type":               "user",
		"session_id":         "",
		"parent_tool_use_id": nil,
		"message": map[string]interface{}{
			"role": "user",
			"content": []interface{}{
				map[string]interface{}{"type": "text", "text": "look"},
				map[string]interface{}{
					"type": "image",
					"source": map[string]interface{}{
						"type":       "base64",
						"media_type": "image/png",
						"data":       onePixelPNG,
					},
				},
			},
		},
	})
	require.NoError(t, err)
	require.NoError(t, client.transport.Write(ctx, rawUserFrame(frame)))

	go func() {
		for range stream.Messages() {
		}
	}()

	select {
	case ev := <-seen:
		assert.Equal(t, "look", ev.Prompt)
		require.Len(t, ev.Attachments, 1)
		assert.Equal(t, "image", ev.Attachments[0].Type)
		assert.Equal(t, "image/png", ev.Attachments[0].MediaType)
		assert.NotEmpty(t, ev.Attachments[0].FilePath,
			"the CLI saves a copy of a pasted image")
	case <-ctx.Done():
		t.Fatal("UserPromptSubmit hook never fired")
	}
}
