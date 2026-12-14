package claudeagent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SubprocessTransport manages the Claude Code CLI subprocess lifecycle
// and handles stdin/stdout communication.
//
// The transport spawns the CLI with appropriate arguments, pipes stdin/stdout,
// and provides methods for sending/receiving JSON messages. Graceful shutdown
// is handled via context cancellation.
// writerRef wraps an io.Writer for atomic storage.
type writerRef struct {
	w io.Writer
}

// Transport abstracts CLI communication so the SDK can swap implementations
// (subprocess today; in-memory or network transports in the future).
//
// All methods must be safe for concurrent use unless documented otherwise:
// implementations are responsible for serializing Write calls. ReadMessages
// returns an iterator whose lifetime is bound by the supplied context.
type Transport interface {
	// Connect establishes the underlying connection. Must be called before
	// Write / ReadMessages. Idempotent: subsequent calls return nil.
	Connect(ctx context.Context) error

	// Write sends a single SDK message. Implementations must serialize
	// concurrent Write calls.
	Write(ctx context.Context, msg Message) error

	// ReadMessages returns an iterator over inbound messages. The iterator
	// ends when the connection closes or ctx is canceled. Parse errors are
	// yielded via the second return value.
	ReadMessages(ctx context.Context) iter.Seq2[Message, error]

	// EndInput closes the input side of the transport (stdin for subprocess
	// transports) without tearing down the read side. Used to signal "no
	// more user messages" while still draining replies. Safe to call
	// multiple times.
	EndInput() error

	// Close terminates the transport and releases all resources. Safe to
	// call multiple times. After Close, Write returns ErrTransportClosed.
	Close() error

	// IsReady reports whether the transport is connected and able to send.
	IsReady() bool
}

// ExitWaiter is an optional capability implemented by transports backed by a
// subprocess whose exit can be awaited. Network and in-process transports do
// not implement it. Mirrors the optional Transport.waitForExit in the TS SDK
// (sdk.d.ts v0.3.185 L6418): cleanup awaits it (bounded) so teardown does not
// resolve while the child is still draining the stdin EOF that Close sent.
//
// Callers should type-assert before use:
//
//	if ew, ok := transport.(ExitWaiter); ok {
//		_ = ew.WaitForExit(ctx)
//	}
type ExitWaiter interface {
	// WaitForExit blocks until the underlying subprocess exits, returning its
	// exit error, or until ctx is done. Safe to call concurrently with Close
	// and multiple times: the subprocess is waited on exactly once and every
	// caller observes the same result.
	WaitForExit(ctx context.Context) error
}

type SubprocessTransport struct {
	runner    SubprocessRunner
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	stderr    io.ReadCloser
	scanner   *bufio.Scanner
	closed    atomic.Bool
	options   *Options
	mu        sync.Mutex
	errLogger atomic.Pointer[writerRef]
	exitOnce  sync.Once
	exitErr   error
}

// awaitExit blocks on the subprocess exit exactly once and caches the result,
// so Close and WaitForExit never double-Wait the underlying os/exec.Cmd.
func (t *SubprocessTransport) awaitExit() error {
	t.exitOnce.Do(func() {
		if t.runner != nil {
			t.exitErr = t.runner.Wait()
		}
	})
	return t.exitErr
}

// NewSubprocessTransport creates a new transport for the Claude CLI.
//
// The CLI path is discovered from options or PATH. The transport is not
// connected until Connect() is called.
func NewSubprocessTransport(options *Options) (*SubprocessTransport, error) {
	cliPath, err := DiscoverCLIPath(options)
	if err != nil {
		return nil, err
	}

	runner := NewLocalSubprocessRunner(cliPath)

	t := &SubprocessTransport{
		runner:  runner,
		options: options,
	}
	t.errLogger.Store(&writerRef{w: io.Discard})
	return t, nil
}

// NewSubprocessTransportWithRunner creates a transport with a custom subprocess runner.
//
// This is primarily useful for testing with mock runners.
func NewSubprocessTransportWithRunner(
	runner SubprocessRunner,
	options *Options,
) *SubprocessTransport {
	t := &SubprocessTransport{
		runner:  runner,
		options: options,
	}
	t.errLogger.Store(&writerRef{w: io.Discard})
	return t
}

// SetStderrLogger sets where to send Claude CLI stderr output.
//
// By default, stderr is discarded. Set to os.Stderr or a logger for debugging.
// The provided io.Writer should be thread-safe as it will be written to from
// a background goroutine.
func (t *SubprocessTransport) SetStderrLogger(w io.Writer) {
	t.errLogger.Store(&writerRef{w: w})
}

// Connect spawns the Claude CLI subprocess and establishes communication.
//
// The CLI is started with the following arguments:
// - --output-format stream-json: Line-delimited JSON output
// - --model: The Claude model to use
// - --system-prompt: System instructions
// - --permission-mode: Permission mode
// - --verbose: Debug logging (if enabled)
// - --resume: Resume an existing session by ID (if SessionOptions.Resume is set)
// - --fork-session: Fork to a new session ID when resuming (if SessionOptions.ForkSession is set)
// - --resume-session-at: Resume from a specific message UUID (if SessionOptions.ResumeSessionAt is set)
// - --resume-drops-turn: Arm the fork-point guard (if SessionOptions.ResumeDropsTurn is set)
//
// Environment variables are set for:
// - ANTHROPIC_API_KEY: API authentication
// - CLAUDE_CODE_ENTRYPOINT: "sdk-go"
// - CLAUDE_AGENT_SDK_VERSION: SDK version
// - CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING: if EnableFileCheckpointing is set
func (t *SubprocessTransport) Connect(ctx context.Context) error {
	if t.closed.Load() {
		return &ErrTransportClosed{}
	}

	// Build CLI arguments matching TypeScript SDK.
	// --output-format stream-json returns line-delimited JSON responses on stdout.
	// --verbose is required when using stream-json output format.
	// --input-format stream-json allows sending JSON messages on stdin.
	// Note: -p (print mode) is NOT used - TypeScript SDK doesn't use it.
	args := []string{
		"--output-format", "stream-json",
		"--verbose",
		"--input-format", "stream-json",
	}

	if t.options.Model != "" {
		args = append(args, flagValue("--model", t.options.Model))
	}

	if t.options.MainAgent != "" {
		args = append(args, flagValue("--agent", t.options.MainAgent))
	}

	if t.options.SystemPrompt != "" {
		args = append(args, flagValue("--system-prompt", t.options.SystemPrompt))
	}

	if t.options.PermissionMode != "" {
		args = append(args, flagValue("--permission-mode", string(t.options.PermissionMode)))
	}

	if t.options.Thinking != nil {
		switch t.options.Thinking.Type {
		case "enabled":
			if t.options.Thinking.BudgetTokens == nil {
				args = append(args, "--thinking=adaptive")
			} else {
				args = append(args, flagValue("--max-thinking-tokens",
					fmt.Sprintf("%d", *t.options.Thinking.BudgetTokens)))
			}
		case "disabled":
			args = append(args, "--thinking=disabled")
		case "adaptive":
			args = append(args, "--thinking=adaptive")
		}
		if t.options.Thinking.Type != "disabled" && t.options.Thinking.Display != "" {
			args = append(args, flagValue("--thinking-display", string(t.options.Thinking.Display)))
		}
	} else if t.options.MaxThinkingTokens != nil {
		if *t.options.MaxThinkingTokens == 0 {
			args = append(args, "--thinking=disabled")
		} else {
			args = append(args, flagValue("--max-thinking-tokens",
				fmt.Sprintf("%d", *t.options.MaxThinkingTokens)))
		}
	}

	if t.options.Effort != "" {
		args = append(args, flagValue("--effort", string(t.options.Effort)))
	}

	if t.options.TaskBudget != nil {
		args = append(args, flagValue("--task-budget", fmt.Sprintf("%d", t.options.TaskBudget.Total)))
	}

	// Add permission bypass flags if configured.
	if t.options.AllowDangerouslySkipPermissions {
		args = append(args, "--dangerously-skip-permissions")
	}

	// Route permission prompts through SDK control channel if callback is set.
	if t.options.CanUseTool != nil {
		args = append(args, "--permission-prompt-tool=stdio")
	}

	// Declare who answers prompts. Sent even alongside --permission-prompt-tool:
	// "none" is what tells the CLI to stop short of the tool, so suppressing
	// the flag here would leave the callback wired up and the session waiting.
	if t.options.PermissionPrompts != "" {
		switch t.options.PermissionPrompts {
		case PermissionPromptsHost, PermissionPromptsNone:
			args = append(args, flagValue("--permission-prompts",
				string(t.options.PermissionPrompts)))
		default:
			return fmt.Errorf(
				"invalid permission prompts %q: expected %q or %q",
				t.options.PermissionPrompts, PermissionPromptsHost,
				PermissionPromptsNone)
		}
	}

	// Note: --verbose is already added above (required for stream-json).

	// Add settings sources. An explicit WithSettingSources wins over the
	// list derived from SkillsConfig; a non-nil empty slice loads no
	// filesystem settings at all (no user hooks, no project config).
	switch {
	case t.options.SettingSources != nil:
		sources := make([]string, len(t.options.SettingSources))
		for i, src := range t.options.SettingSources {
			sources[i] = string(src)
		}
		args = append(args, flagValue("--setting-sources", strings.Join(sources, ",")))

	case t.options.SkillsConfig.EnableSkills && len(t.options.SkillsConfig.SettingSources) > 0:
		// --setting-sources takes a comma-separated list
		args = append(args, flagValue("--setting-sources", strings.Join(t.options.SkillsConfig.SettingSources, ",")))
	}

	// Add the built-in tool set. A preset maps to "default"; an explicit
	// list names the built-in tools to keep, and an empty list removes
	// them all, which is how an agent is limited to its MCP tools.
	if cfg := t.options.Tools; cfg != nil {
		if cfg.Type == "preset" {
			args = append(args, flagValue("--tools", "default"))
		} else {
			args = append(args, flagValue("--tools", strings.Join(cfg.Tools, ",")))
		}
	}

	if len(t.options.AllowedTools) > 0 {
		args = append(args, flagValue("--allowedTools", strings.Join(t.options.AllowedTools, ",")))
	}
	if len(t.options.DisallowedTools) > 0 {
		args = append(args, flagValue("--disallowedTools", strings.Join(t.options.DisallowedTools, ",")))
	}

	switch t.options.SettingsDelivery {
	case "", SettingsDeliveryArgv, SettingsDeliveryInitialize:
	default:
		return fmt.Errorf(
			"invalid settings delivery %q: expected %q or %q",
			t.options.SettingsDelivery, SettingsDeliveryArgv,
			SettingsDeliveryInitialize)
	}

	if t.options.SettingsPath != "" {
		args = append(args, flagArgs("--settings", t.options.SettingsPath)...)
	} else if t.options.usesInitializeSettingsDelivery() {
		args = append(args, flagValue("--initialize-fields", "settings"))
	} else if t.options.Settings != nil {
		settingsJSON, err := json.Marshal(t.options.Settings)
		if err != nil {
			return fmt.Errorf("failed to marshal settings: %w", err)
		}
		args = append(args, flagArgs("--settings", string(settingsJSON))...)
	}

	if t.options.ManagedSettings != nil {
		settingsJSON, err := json.Marshal(t.options.ManagedSettings)
		if err != nil {
			return fmt.Errorf("failed to marshal managed settings: %w", err)
		}
		args = append(args, flagArgs("--managed-settings", string(settingsJSON))...)
	}

	switch t.options.MCPServersDelivery {
	case "", MCPServersDeliveryArgv, MCPServersDeliveryInitialize:
	default:
		return fmt.Errorf(
			"invalid MCP servers delivery %q: expected %q or %q",
			t.options.MCPServersDelivery, MCPServersDeliveryArgv,
			MCPServersDeliveryInitialize)
	}

	// Add MCP server configurations.
	// The CLI uses --mcp-config which takes JSON configuration. Under
	// MCPServersDeliveryInitialize the initialize request carries them
	// instead; adding the flags too would put the credentials back on argv.
	argvMCPServers := t.options.MCPServers
	if t.options.usesInitializeMCPServersDelivery() {
		argvMCPServers = nil
	}
	for name, config := range argvMCPServers {
		serverType := config.Type
		if serverType == "" {
			serverType = "stdio"
		}

		mcpConfig := map[string]interface{}{
			"type": serverType,
		}
		if config.Timeout != nil {
			mcpConfig["timeout"] = *config.Timeout
		}
		if config.AlwaysLoad != nil {
			mcpConfig["alwaysLoad"] = *config.AlwaysLoad
		}
		switch serverType {
		case "stdio":
			mcpConfig["command"] = config.Command
			if len(config.Args) > 0 {
				mcpConfig["args"] = config.Args
			}
			if len(config.Env) > 0 {
				mcpConfig["env"] = config.Env
			}
		case "http", "sse":
			mcpConfig["url"] = config.URL
			if len(config.Headers) > 0 {
				mcpConfig["headers"] = config.Headers
			}
			if len(config.Tools) > 0 {
				mcpConfig["tools"] = config.Tools
			}
		case "socket":
			mcpConfig["address"] = config.Address
		}

		// Wrap in outer object with server name as key.
		wrapper := map[string]interface{}{
			"mcpServers": map[string]interface{}{
				name: mcpConfig,
			},
		}

		jsonBytes, err := json.Marshal(wrapper)
		if err == nil {
			args = append(args, flagArgs("--mcp-config", string(jsonBytes))...)
		}
	}

	// Add strict MCP config flag if set.
	if t.options.StrictMCPConfig {
		args = append(args, "--strict-mcp-config")
	}

	// Add no-session-persistence flag if set.
	if t.options.NoSessionPersistence {
		args = append(args, "--no-session-persistence")
	}

	// Add session resume flag if set.
	if t.options.SessionOptions.Resume != "" {
		args = append(args, flagValue("--resume", t.options.SessionOptions.Resume))
	}

	// Fork from a parent session: resume the parent then branch to a new ID.
	if t.options.SessionOptions.ForkFrom != "" {
		args = append(args, flagValue("--resume", t.options.SessionOptions.ForkFrom),
			"--fork-session")
	}

	// Add fork-session flag if set (used with --resume or --continue).
	if t.options.SessionOptions.ForkSession {
		args = append(args, "--fork-session")
	}

	// Add resume-session-at flag if set (used with --resume to resume from a specific message).
	if t.options.SessionOptions.ResumeSessionAt != "" {
		args = append(args, flagValue("--resume-session-at", t.options.SessionOptions.ResumeSessionAt))
	}

	// Add resume-drops-turn flag if set (arms the fork-point guard for a
	// truncating --resume-session-at resume).
	if t.options.SessionOptions.ResumeDropsTurn != "" {
		args = append(args, flagValue("--resume-drops-turn", t.options.SessionOptions.ResumeDropsTurn))
	}

	// Name the trusted checkout the cwd is a worktree of.
	if t.options.ProjectConfigRoot != "" {
		args = append(args, flagValue("--project-config-root",
			t.options.ProjectConfigRoot))
	}

	// Add additional directories for tool access (e.g., /tmp for
	// temp file writes). Each directory is passed as a separate
	// --add-dir flag.
	for _, dir := range t.options.AdditionalDirectories {
		args = append(args, flagValue("--add-dir", dir))
	}

	// Validate every plugin regardless of how the list is delivered. An
	// unsupported type is refused rather than skipped: dropping a plugin the
	// caller asked for, silently, is how this option came to do nothing at
	// all.
	for _, plugin := range t.options.Plugins {
		if plugin.Type != PluginTypeLocal {
			return fmt.Errorf(
				"unsupported plugin type %q for path %q: only %q is supported",
				plugin.Type, plugin.Path, PluginTypeLocal)
		}
	}

	switch t.options.PluginDelivery {
	case "", PluginDeliveryArgv:
	case PluginDeliveryInitialize:
	default:
		return fmt.Errorf(
			"invalid plugin delivery %q: expected %q or %q",
			t.options.PluginDelivery, PluginDeliveryArgv,
			PluginDeliveryInitialize)
	}

	// The two deliveries are exclusive. --await-initialize makes the CLI wait
	// for the initialize request before doing any plugin work, so the flags
	// are not merely redundant alongside it — they would load the plugins a
	// second time, at a point the request was meant to own.
	//
	// An empty list stays on the argv path even under
	// PluginDeliveryInitialize: there is nothing to keep off the command line,
	// and --await-initialize would otherwise impose a version floor for no
	// benefit.
	if !t.options.usesInitializePluginDelivery() {
		// A plugin that skips MCP discovery selects a different flag rather
		// than passing an argument, so the two cannot be merged.
		for _, plugin := range t.options.Plugins {
			flag := "--plugin-dir"
			if plugin.SkipMcpDiscovery {
				flag = "--plugin-dir-no-mcp"
			}
			args = append(args, flagValue(flag, plugin.Path))
		}
	}
	if t.options.usesInitializePluginDelivery() ||
		t.options.usesInitializeMCPServersDelivery() ||
		t.options.usesInitializeSettingsDelivery() {
		args = append(args, "--await-initialize")
	}

	// Add include-partial-messages flag for streaming deltas.
	if t.options.IncludePartialMessages {
		args = append(args, "--include-partial-messages")
	}

	// Add beta headers. The CLI accepts --betas as a variadic flag; we
	// pass a single comma-separated value to match the Python SDK and keep
	// parsing unambiguous when additional flags follow.
	if len(t.options.Betas) > 0 {
		args = append(args, flagValue("--betas", strings.Join(t.options.Betas, ",")))
	}

	if t.options.DebugFile != "" {
		args = append(args, flagValue("--debug-file", t.options.DebugFile))
	} else if t.options.Debug {
		args = append(args, "--debug")
	}

	// Move per-machine system prompt sections (cwd, env, memory, git status)
	// into the first user message. Stabilizes the system prompt prefix for
	// cross-invocation prompt-cache reuse. The CLI ignores this flag when
	// --system-prompt is set.
	if t.options.ExcludeDynamicSystemPromptSections {
		args = append(args, "--exclude-dynamic-system-prompt-sections")
	}

	if len(t.options.ExtraArgs) > 0 {
		keys := make([]string, 0, len(t.options.ExtraArgs))
		for key := range t.options.ExtraArgs {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		for _, key := range keys {
			value := t.options.ExtraArgs[key]
			if value == nil {
				args = append(args, "--"+key)
				continue
			}
			args = append(args, flagArgs("--"+key, *value)...)
		}
	}

	// Build environment - start with current process env, then overlay options.
	env := os.Environ()
	for k, v := range t.options.Env {
		env = append(env, fmt.Sprintf("%s=%s", k, v))
	}
	// Add SDK markers.
	env = append(env,
		"CLAUDE_CODE_ENTRYPOINT=sdk-go",
		"CLAUDE_AGENT_SDK_VERSION=0.1.0",
	)
	// The CLI has no flag for SDK file checkpointing; it reads only this
	// variable, as sdk.mjs sets it. It goes after Options.Env so a stray
	// value there cannot switch it off.
	if t.options.EnableFileCheckpointing {
		env = append(env, "CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING=true")
	}

	// Set custom config directory for isolation if specified.
	if t.options.ConfigDir != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+t.options.ConfigDir)
	}

	// Start subprocess via runner with working directory.
	stdin, stdout, stderr, err := t.runner.Start(ctx, args, env, t.options.Cwd)
	if err != nil {
		return &ErrSubprocessFailed{Cause: err}
	}

	t.stdin = stdin
	t.stdout = stdout
	t.stderr = stderr
	t.scanner = bufio.NewScanner(stdout)

	// Increase the scanner buffer to handle large tool outputs. The default
	// bufio.MaxScanTokenSize is 64KB, but tool results (e.g., git diff)
	// can produce JSON lines far exceeding that limit.
	const maxLineSize = 10 * 1024 * 1024 // 10MB.
	t.scanner.Buffer(make([]byte, 0, 64*1024), maxLineSize)

	// Forward stderr to logger. We must check scanner.Err() after the
	// loop exits to avoid silently swallowing I/O errors (e.g., EISDIR
	// from pipe cleanup during multi-process lock contention).
	go func() {
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			if ref := t.errLogger.Load(); ref != nil && ref.w != nil {
				fmt.Fprintln(ref.w, scanner.Text())
			}
		}
		if err := scanner.Err(); err != nil {
			if ref := t.errLogger.Load(); ref != nil && ref.w != nil {
				fmt.Fprintf(ref.w, "stderr scanner error: %v\n", err)
			}
		}
	}()

	return nil
}

// Write sends a JSON message to the CLI stdin.
//
// Messages are serialized to JSON and written as a single line followed by
// a newline. Write operations are serialized via a mutex to prevent
// interleaving.
func (t *SubprocessTransport) Write(ctx context.Context, msg Message) error {
	if t.closed.Load() {
		return &ErrTransportClosed{}
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	// Serialize to JSON
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("failed to marshal message: %w", err)
	}

	// Write as a single line
	data = append(data, '\n')

	// Write with context awareness
	done := make(chan error, 1)
	go func() {
		_, err := t.stdin.Write(data)
		done <- err
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-done:
		return err
	}
}

// ReadMessages returns an iterator over messages read from CLI stdout.
//
// Messages are read line-by-line, parsed as JSON, and yielded to the iterator.
// The iterator stops when the CLI terminates or the context is canceled.
// Parse errors are yielded as errors in the Seq2 iterator.
func (t *SubprocessTransport) ReadMessages(ctx context.Context) iter.Seq2[Message, error] {
	return func(yield func(Message, error) bool) {
		// Use the scanner created in Connect(). The scanner buffers data from
		// stdout, so we MUST use the same scanner instance - creating a new one
		// would miss any data already buffered by the original scanner.
		for {
			// Check context cancellation.
			select {
			case <-ctx.Done():
				return
			default:
			}

			// Read next line using the pre-created scanner.
			if !t.scanner.Scan() {
				// EOF or error - subprocess likely exited.
				if err := t.scanner.Err(); err != nil {
					yield(nil, fmt.Errorf("scanner error: %w", err))
				}
				return
			}

			line := t.scanner.Bytes()
			if len(line) == 0 {
				continue // Skip empty lines.
			}

			// Parse message.
			msg, err := ParseMessage(line)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}

			// Yield message.
			if !yield(msg, nil) {
				return
			}
		}
	}
}

// EndInput closes the CLI subprocess's stdin without terminating the process.
// Use this to signal end-of-input while continuing to drain stdout. Idempotent.
func (t *SubprocessTransport) EndInput() error {
	if t.closed.Load() {
		return nil
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.stdin == nil {
		return nil
	}

	err := t.stdin.Close()
	t.stdin = nil
	return err
}

// Close terminates the CLI subprocess and cleans up resources.
//
// Close performs a graceful shutdown: stdin is closed (signaling EOF to
// the CLI), the SDK waits up to 5 seconds for the process to exit on its
// own, and only on timeout is the process force-killed. This mirrors the
// TS SDK's stdin-EOF + grace-window contract (sdk.d.ts v0.3.150
// L5531-L5547): cancellation signals - in Go, the context plumbed through
// Connect/Write/ReadMessages - only translate into a hard kill after the
// CLI has had its graceful chance. Anything you hang off the same context
// (HTTP cancellation, in-flight tool teardown) inherits the same ordering
// guarantee.
//
// Close is idempotent. After Close, Write returns ErrTransportClosed.
func (t *SubprocessTransport) Close() error {
	if !t.closed.CompareAndSwap(false, true) {
		return nil // Already closed
	}

	// Close stdin to signal termination
	if t.stdin != nil {
		t.stdin.Close()
	}

	// Wait for process to exit with timeout
	if t.runner != nil {
		done := make(chan error, 1)
		go func() {
			done <- t.awaitExit()
		}()

		// Wait with timeout
		select {
		case <-done:
			// Process exited gracefully
		case <-time.After(5 * time.Second):
			// Timeout - force kill
			_ = t.runner.Kill()
		}
	}

	// Close remaining pipes
	if t.stdout != nil {
		t.stdout.Close()
	}
	if t.stderr != nil {
		t.stderr.Close()
	}

	return nil
}

// IsAlive returns true if the subprocess is still running.
func (t *SubprocessTransport) IsAlive() bool {
	if t.closed.Load() {
		return false
	}
	if t.runner == nil {
		return false
	}
	return t.runner.IsAlive()
}

// IsReady reports whether the subprocess is connected and able to send messages.
func (t *SubprocessTransport) IsReady() bool {
	return t.IsAlive()
}

// WaitForExit blocks until the CLI subprocess exits or ctx is done. It
// implements ExitWaiter. The wait is shared with Close, so the underlying
// process is reaped exactly once.
func (t *SubprocessTransport) WaitForExit(ctx context.Context) error {
	if t.runner == nil {
		return nil
	}
	done := make(chan error, 1)
	go func() {
		done <- t.awaitExit()
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

var (
	_ Transport  = (*SubprocessTransport)(nil)
	_ ExitWaiter = (*SubprocessTransport)(nil)
)

// flagValue joins a flag and its value into one "--flag=value" element, the
// form the TS SDK emits for every scalar flag. As a separate element a value
// that begins with "-" would be read by the CLI as the next option.
func flagValue(flag, value string) string {
	return flag + "=" + value
}

// flagArgs returns a flag and its value as two elements unless the value
// begins with "-", in which case it falls back to flagValue. The TS SDK uses
// this split form for --settings, --managed-settings, --mcp-config and extra
// args, and only those.
func flagArgs(flag, value string) []string {
	if len(value) > 1 && strings.HasPrefix(value, "-") {
		return []string{flagValue(flag, value)}
	}
	return []string{flag, value}
}
