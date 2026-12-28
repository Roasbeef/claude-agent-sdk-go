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

// TestIntegrationSandboxFilesystemRulesRealCLI sends the v0.3.353
// sandbox.filesystem allow/deny rules and sandbox.limits through --settings
// and reads them back from get_settings. The CLI folds the rules into the
// older lists: allow into allowWrite, deny into denyRead and denyWrite, and a
// write-only deny into denyWrite alone. So every path landing in the right
// lists checks the path list encoding and the access key. No model call is
// made, so a fake key is enough.
func TestIntegrationSandboxFilesystemRulesRealCLI(t *testing.T) {
	skipIfCLIOlderThan(t, "2.1.353")

	opts := append(isolatedClientOptions(t),
		WithEnv(map[string]string{
			"ANTHROPIC_API_KEY":       "sk-ant-fake",
			"CLAUDE_CODE_OAUTH_TOKEN": "",
		}),
		WithSettings(Settings{
			Sandbox: &SettingsSandbox{
				Limits: SettingsSandboxLimitsAll,
				Filesystem: &SettingsSandboxFilesystem{
					Allow: []SettingsSandboxFilesystemRule{
						{Path: []string{"/tmp/out"}},
						{Path: []string{"/tmp/a", "/tmp/b"}},
					},
					Deny: []SettingsSandboxFilesystemRule{
						{Path: []string{"/etc/secret"}},
						{Path: []string{"/srv/ro"}, Access: SettingsSandboxFilesystemAccessWrite},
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
	require.NoError(t, json.Unmarshal(raw, &got), "reply: %s", raw)

	sandbox := got.Effective.Sandbox
	require.NotNil(t, sandbox, "effective: %s", raw)
	assert.Equal(t, SettingsSandboxLimitsAll, sandbox.Limits)

	// The CLI echoes unknown sandbox keys, so a misnamed tag would decode
	// back into Limits too; check the wire key itself.
	var wire struct {
		Effective struct {
			Sandbox map[string]json.RawMessage `json:"sandbox"`
		} `json:"effective"`
	}
	require.NoError(t, json.Unmarshal(raw, &wire))
	assert.JSONEq(t, `"all"`, string(wire.Effective.Sandbox["limits"]),
		"effective: %s", raw)
	fs := sandbox.Filesystem
	require.NotNil(t, fs, "effective: %s", raw)
	assert.Subset(t, fs.AllowWrite, []string{"/tmp/out", "/tmp/a", "/tmp/b"},
		"effective: %s", raw)
	assert.Contains(t, fs.DenyRead, "/etc/secret", "effective: %s", raw)
	assert.NotContains(t, fs.DenyRead, "/srv/ro",
		"a write-only deny must leave reads alone: %s", raw)
	assert.Subset(t, fs.DenyWrite, []string{"/etc/secret", "/srv/ro"},
		"effective: %s", raw)
}

// TestIntegrationSandboxFilesystemAskRealCLI sends the v0.3.358
// sandbox.filesystem ask rules through --settings and reads them back from
// get_settings. The CLI keeps an ask path closed until a prompt opens it, so
// it folds the rule into the deny lists, a write-only one into denyWrite
// alone. It also hands back the rules it read, one per path, with every key
// it understood; a rule it can't read loses its keys or its entry and closes
// the path to reads too. So the readback and the folds together check every ask key.
func TestIntegrationSandboxFilesystemAskRealCLI(t *testing.T) {
	skipIfCLIOlderThan(t, "2.1.358")

	opts := append(isolatedClientOptions(t),
		WithEnv(map[string]string{
			"ANTHROPIC_API_KEY":       "sk-ant-fake",
			"CLAUDE_CODE_OAUTH_TOKEN": "",
		}),
		WithSettings(Settings{
			Sandbox: &SettingsSandbox{
				Filesystem: &SettingsSandboxFilesystem{
					Ask: []SettingsSandboxFilesystemRule{
						{Path: []string{"/srv/secret"}},
						{
							Path:     []string{"/srv/a", "/srv/b"},
							Access:   SettingsSandboxFilesystemAccessWrite,
							Reason:   "Deploys read from here.",
							YesLasts: SettingsSandboxFilesystemYesLastsSession,
						},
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
	require.NoError(t, json.Unmarshal(raw, &got), "reply: %s", raw)

	require.NotNil(t, got.Effective.Sandbox, "effective: %s", raw)
	fs := got.Effective.Sandbox.Filesystem
	require.NotNil(t, fs, "effective: %s", raw)

	assert.Contains(t, fs.DenyRead, "/srv/secret", "effective: %s", raw)
	assert.Subset(t, fs.DenyWrite, []string{"/srv/secret", "/srv/a", "/srv/b"},
		"effective: %s", raw)
	assert.NotContains(t, fs.DenyRead, "/srv/a",
		"a write-only ask must leave reads alone: %s", raw)

	for _, path := range []string{"/srv/a", "/srv/b"} {
		assert.Contains(t, fs.Ask, SettingsSandboxFilesystemRule{
			Path:     []string{path},
			Access:   SettingsSandboxFilesystemAccessWrite,
			Reason:   "Deploys read from here.",
			YesLasts: SettingsSandboxFilesystemYesLastsSession,
		}, "effective: %s", raw)
	}
}
