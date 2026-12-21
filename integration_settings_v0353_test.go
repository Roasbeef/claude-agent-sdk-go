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

// getEffectiveSettings starts a session with opts and returns the raw
// get_settings reply alongside its decoded effective settings.
func getEffectiveSettings(t *testing.T, opts ...Option) (Settings, []byte) {
	t.Helper()

	client, err := NewClient(opts...)
	require.NoError(t, err)
	t.Cleanup(func() { client.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stream, err := client.Stream(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { stream.Close() })

	resp, err := stream.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "get_settings",
	})
	require.NoError(t, err)

	raw, err := json.Marshal(resp.Response.Response)
	require.NoError(t, err)
	var got struct {
		Effective Settings `json:"effective"`
	}
	require.NoError(t, json.Unmarshal(raw, &got), "reply: %s", raw)
	return got.Effective, raw
}

// TestIntegrationSettingsV0_3_353RealCLI sends pluginRedirects and
// inferenceIdpOidc through --settings. Both are managed-only, so effective
// settings drop them, and inline --managed-settings filters them as
// non-restrictive. What get_settings does show is the flagSettings source.
// The CLI drops a pluginRedirects there that isn't an object of strings, but
// echoes inferenceIdpOidc and unknown keys whatever their shape, so the JSON
// tags themselves are pinned by unit test against the d.ts. Older CLIs kept
// both keys in effective; 2.1.353 holding them out is checked too.
func TestIntegrationSettingsV0_3_353RealCLI(t *testing.T) {
	skipIfNoToken(t)
	skipIfCLIOlderThan(t, "2.1.353")

	redirects := map[string]string{"tool@old-market": "tool@new-market"}
	idp := map[string]interface{}{
		"clientId": "claude-code", "issuer": "https://idp.example",
	}
	effective, raw := getEffectiveSettings(t, append(isolatedClientOptions(t),
		WithSettings(Settings{
			PluginRedirects:  redirects,
			InferenceIdpOidc: idp,
		}),
	)...)
	assert.Nil(t, effective.PluginRedirects,
		"managed-only, so it must not reach effective: %s", raw)
	assert.Nil(t, effective.InferenceIdpOidc,
		"managed-only, so it must not reach effective: %s", raw)

	var reply struct {
		Sources []struct {
			Source   string   `json:"source"`
			Settings Settings `json:"settings"`
		} `json:"sources"`
	}
	require.NoError(t, json.Unmarshal(raw, &reply))

	var flag *Settings
	for i := range reply.Sources {
		if reply.Sources[i].Source == "flagSettings" {
			flag = &reply.Sources[i].Settings
		}
	}
	require.NotNil(t, flag, "no flagSettings source: %s", raw)
	assert.Equal(t, redirects, flag.PluginRedirects)
	assert.Equal(t, idp, flag.InferenceIdpOidc)
}
