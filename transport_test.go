package claudeagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertArgValue checks flag was passed as a single "--flag=value" element,
// the form the TS SDK uses for scalar flags.
func assertArgValue(t *testing.T, args []string, flag, value string) {
	t.Helper()

	assert.Contains(t, args, flag+"="+value)
	assert.NotContains(t, args, flag,
		"%s must not be passed as a separate element", flag)
}

func assertArgAbsent(t *testing.T, args []string, flag string) {
	t.Helper()

	for _, arg := range args {
		assert.False(t, arg == flag || strings.HasPrefix(arg, flag+"="),
			"unexpected %s in args %v", flag, args)
	}
}

func decodeMCPConfigArgs(t *testing.T, args []string) map[string]map[string]interface{} {
	t.Helper()

	configs := make(map[string]map[string]interface{})
	for i, arg := range args {
		if arg != "--mcp-config" {
			continue
		}
		require.Less(t, i+1, len(args), "flag --mcp-config missing value")

		var wrapper struct {
			MCPServers map[string]map[string]interface{} `json:"mcpServers"`
		}
		require.NoError(t, json.Unmarshal([]byte(args[i+1]), &wrapper))
		require.Len(t, wrapper.MCPServers, 1)
		for name, config := range wrapper.MCPServers {
			configs[name] = config
		}
	}

	return configs
}

func stringPtr(s string) *string {
	return &s
}

func argIndex(args []string, flag string) int {
	for i, arg := range args {
		if arg == flag {
			return i
		}
	}
	return -1
}

type mockTransport struct {
	mu       sync.Mutex
	written  []Message
	incoming chan Message
	closed   atomic.Bool
	ended    atomic.Bool
	ready    atomic.Bool
}

func newMockTransport(buf int) *mockTransport {
	return &mockTransport{incoming: make(chan Message, buf)}
}

func (m *mockTransport) Connect(ctx context.Context) error {
	m.ready.Store(true)
	return nil
}

func (m *mockTransport) Write(ctx context.Context, msg Message) error {
	if m.closed.Load() {
		return &ErrTransportClosed{}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.written = append(m.written, msg)
	return nil
}

func (m *mockTransport) ReadMessages(ctx context.Context) iter.Seq2[Message, error] {
	return func(yield func(Message, error) bool) {
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-m.incoming:
				if !ok || !yield(msg, nil) {
					return
				}
			}
		}
	}
}

func (m *mockTransport) EndInput() error {
	m.ended.Store(true)
	return nil
}

func (m *mockTransport) Close() error {
	if !m.closed.CompareAndSwap(false, true) {
		return nil
	}
	m.ready.Store(false)
	close(m.incoming)
	return nil
}

func (m *mockTransport) IsReady() bool {
	return m.ready.Load() && !m.closed.Load()
}

var _ Transport = (*mockTransport)(nil)

// TestMockTransportReadMessagesRoundTrip drives the mock's iterator end-to-end:
// pushes messages onto incoming, asserts each is yielded in order, and verifies
// the iterator returns when context is canceled. Also covers Close idempotence
// (the Close path closes the incoming channel; a second Close must be a no-op).
func TestMockTransportReadMessagesRoundTrip(t *testing.T) {
	mock := newMockTransport(4)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	require.NoError(t, mock.Connect(ctx))
	assert.True(t, mock.IsReady())

	want := []Message{
		UserMessage{Type: "user", SessionID: "one"},
		UserMessage{Type: "user", SessionID: "two"},
		UserMessage{Type: "user", SessionID: "three"},
	}
	for _, msg := range want {
		mock.incoming <- msg
	}

	got := make([]Message, 0, len(want))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for msg, err := range mock.ReadMessages(ctx) {
			require.NoError(t, err)
			got = append(got, msg)
			if len(got) == len(want) {
				cancel()
				return
			}
		}
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("ReadMessages did not yield all messages within timeout")
	}
	assert.Equal(t, want, got)

	require.NoError(t, mock.Close())
	require.NoError(t, mock.Close())
	assert.False(t, mock.IsReady())

	err := mock.Write(context.Background(), UserMessage{})
	assert.IsType(t, &ErrTransportClosed{}, err)
}

// TestWithTransportOptionPlumbed verifies that WithTransport stores the
// injected transport on Options so Client.Connect's injection branch picks it
// up. End-to-end coverage through Client.Connect is deferred until the
// control-channel initialize handshake is easier to fixture against a mock.
func TestWithTransportOptionPlumbed(t *testing.T) {
	mock := newMockTransport(1)

	opts := NewOptions()
	WithTransport(mock)(opts)

	got, ok := opts.Transport.(*mockTransport)
	require.True(t, ok, "Options.Transport should hold the injected mockTransport")
	require.Same(t, mock, got)
}

// TestSubprocessTransportBasicCommunication tests stdin/stdout communication.
func TestSubprocessTransportBasicCommunication(t *testing.T) {
	// Create mock subprocess
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Connect
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Write a message from the "CLI" (mock) to the transport
	go func() {
		msg := AssistantMessage{
			Type: "assistant",
			Message: struct {
				Role    string         `json:"role"`
				Content []ContentBlock `json:"content"`
			}{
				Role: "assistant",
				Content: []ContentBlock{
					{Type: "text", Text: "Hello from Claude"},
				},
			},
		}
		data, _ := json.Marshal(msg)
		data = append(data, '\n')
		runner.StdoutPipe.Write(data)
		runner.StdoutPipe.CloseWrite()
	}()

	// Read message
	var receivedMsg Message
	for msg, err := range transport.ReadMessages(ctx) {
		require.NoError(t, err)
		receivedMsg = msg
		break
	}

	// Verify message
	require.NotNil(t, receivedMsg)
	assistantMsg, ok := receivedMsg.(AssistantMessage)
	require.True(t, ok)
	assert.Equal(t, "Hello from Claude", assistantMsg.ContentText())

	// Write a message to the CLI.
	userMsg := UserMessage{
		Type:      "user",
		SessionID: "",
		Message: APIUserMessage{
			Role: "user",
			Content: []UserContentBlock{
				{Type: "text", Text: "Test message"},
			},
		},
	}

	// Read from stdin in background
	readDone := make(chan struct{})
	var written UserMessage
	go func() {
		defer close(readDone)
		decoder := json.NewDecoder(runner.StdinPipe)
		err := decoder.Decode(&written)
		require.NoError(t, err)
	}()

	err = transport.Write(ctx, userMsg)
	require.NoError(t, err)

	// Wait for read to complete.
	select {
	case <-readDone:
		require.Len(t, written.Message.Content, 1)
		assert.Equal(t, "Test message", written.Message.Content[0].Text)
	case <-time.After(1 * time.Second):
		t.Fatal("Failed to read from stdin")
	}
}

// TestSubprocessTransportGracefulShutdown tests clean subprocess termination.
func TestSubprocessTransportGracefulShutdown(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)

	// Verify runner is alive
	assert.True(t, runner.IsAlive())

	// Close the transport
	err = transport.Close()
	require.NoError(t, err)

	// Verify transport is closed
	assert.True(t, transport.closed.Load())
	assert.False(t, transport.IsAlive())
}

func TestSubprocessTransportEndInput(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	err = transport.EndInput()
	require.NoError(t, err)
	assert.Nil(t, transport.stdin)
	assert.True(t, runner.IsAlive())
	assert.True(t, transport.IsReady())
}

func TestSubprocessTransportEndInputIdempotent(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	require.NoError(t, transport.EndInput())
	require.NoError(t, transport.EndInput())
	assert.Nil(t, transport.stdin)
}

func TestSubprocessTransportCloseAfterEndInput(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)

	require.NoError(t, transport.EndInput())
	require.NoError(t, transport.Close())
	assert.True(t, transport.closed.Load())
	assert.False(t, transport.IsReady())
}

func TestSubprocessTransportWaitForExit(t *testing.T) {
	t.Run("returns runner exit error", func(t *testing.T) {
		runner := NewMockSubprocessRunner()
		runner.exited = true
		runner.exitErr = errors.New("boom")

		transport := NewSubprocessTransportWithRunner(runner, NewOptions())
		require.NoError(t, transport.Connect(context.Background()))

		// ExitWaiter capability is advertised.
		ew, ok := Transport(transport).(ExitWaiter)
		require.True(t, ok)

		err := ew.WaitForExit(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "boom")

		// Idempotent: a second call observes the same cached result.
		assert.Equal(t, err, ew.WaitForExit(context.Background()))
	})

	t.Run("honors context cancellation", func(t *testing.T) {
		runner := &blockingExitRunner{released: make(chan struct{})}
		transport := NewSubprocessTransportWithRunner(runner, NewOptions())

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := transport.WaitForExit(ctx)
		require.ErrorIs(t, err, context.Canceled)
		close(runner.released)
	})
}

// blockingExitRunner is a SubprocessRunner whose Wait blocks until released,
// used to exercise WaitForExit's context cancellation path.
type blockingExitRunner struct {
	released chan struct{}
}

func (r *blockingExitRunner) Start(context.Context, []string, []string, string) (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	return nil, nil, nil, nil
}
func (r *blockingExitRunner) Wait() error   { <-r.released; return nil }
func (r *blockingExitRunner) Kill() error   { return nil }
func (r *blockingExitRunner) IsAlive() bool { return true }

// TestSubprocessTransportContextCancellation tests that context cancellation
// stops message reading.
func TestSubprocessTransportContextCancellation(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx, cancel := context.WithCancel(context.Background())

	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Start reading in a goroutine
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for _, err := range transport.ReadMessages(ctx) {
			if err != nil {
				continue
			}
		}
	}()

	// Cancel context and close pipe to simulate subprocess termination.
	// In real usage, context cancellation leads to subprocess termination
	// which closes the pipes. The pipe close wakes up blocked readers.
	cancel()
	runner.StdoutPipe.Close()

	// Wait for reader to stop
	select {
	case <-readDone:
		// Success
	case <-time.After(2 * time.Second):
		t.Fatal("ReadMessages did not stop after context cancellation")
	}
}

// TestSubprocessTransportMultipleMessages tests reading multiple messages.
func TestSubprocessTransportMultipleMessages(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Write multiple messages from "CLI"
	go func() {
		messages := []Message{
			AssistantMessage{
				Type: "assistant",
				Message: struct {
					Role    string         `json:"role"`
					Content []ContentBlock `json:"content"`
				}{
					Role: "assistant",
					Content: []ContentBlock{
						{Type: "text", Text: "Message 1"},
					},
				},
			},
			StreamEvent{
				Type:  "stream_event",
				Event: "delta",
				Delta: "Message 2",
			},
			ResultMessage{
				Type:   "result",
				Status: "success",
				Result: "Complete",
			},
		}

		for _, msg := range messages {
			data, _ := json.Marshal(msg)
			data = append(data, '\n')
			runner.StdoutPipe.Write(data)
		}
		runner.StdoutPipe.CloseWrite()
	}()

	// Read all messages
	received := []Message{}
	for msg, err := range transport.ReadMessages(ctx) {
		require.NoError(t, err)
		received = append(received, msg)
	}

	// Verify count
	assert.Len(t, received, 3)

	// Verify types
	_, ok := received[0].(AssistantMessage)
	assert.True(t, ok)
	_, ok = received[1].(StreamEvent)
	assert.True(t, ok)
	_, ok = received[2].(ResultMessage)
	assert.True(t, ok)
}

// TestSubprocessTransportEmptyLines tests that empty lines are skipped.
func TestSubprocessTransportEmptyLines(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Write messages with empty lines
	go func() {
		runner.StdoutPipe.WriteString(`{"type": "assistant", "message": {"role": "assistant", "content": [{"type": "text", "text": "Hello"}]}}` + "\n")
		runner.StdoutPipe.WriteString("\n") // Empty line
		runner.StdoutPipe.WriteString(`{"type": "result", "status": "success", "result": "Done"}` + "\n")
		runner.StdoutPipe.CloseWrite()
	}()

	// Read messages (should skip empty line)
	count := 0
	for _, err := range transport.ReadMessages(ctx) {
		require.NoError(t, err)
		count++
	}

	assert.Equal(t, 2, count, "should have read 2 messages, skipping empty line")
}

// TestSubprocessTransportParseError tests handling of malformed JSON.
func TestSubprocessTransportParseError(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Write invalid JSON and then valid message
	go func() {
		runner.StdoutPipe.WriteString(`{invalid json}` + "\n")
		msg := ResultMessage{
			Type:   "result",
			Status: "success",
			Result: "Done",
		}
		data, _ := json.Marshal(msg)
		data = append(data, '\n')
		runner.StdoutPipe.Write(data)
		runner.StdoutPipe.CloseWrite()
	}()

	// Read messages
	parseErrorSeen := false
	validMessageSeen := false

	for msg, err := range transport.ReadMessages(ctx) {
		if err != nil {
			parseErrorSeen = true
			continue
		}
		if _, ok := msg.(ResultMessage); ok {
			validMessageSeen = true
		}
	}

	assert.True(t, parseErrorSeen, "should have seen parse error")
	assert.True(t, validMessageSeen, "should have successfully parsed valid message after error")
}

// TestSubprocessTransportWriteContextCancellation tests that Write respects context.
func TestSubprocessTransportWriteContextCancellation(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Create canceled context
	writeCtx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	msg := UserMessage{
		Type:      "user",
		SessionID: "",
		Message: APIUserMessage{
			Role:    "user",
			Content: []UserContentBlock{{Type: "text", Text: "Test"}},
		},
	}

	err = transport.Write(writeCtx, msg)
	assert.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
}

// TestSubprocessTransportWriteAfterClose tests that writing after close fails.
func TestSubprocessTransportWriteAfterClose(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)

	// Close transport
	transport.Close()

	// Try to write
	msg := UserMessage{
		Type: "user",
	}

	err = transport.Write(ctx, msg)
	assert.Error(t, err)

	var closedErr *ErrTransportClosed
	assert.ErrorAs(t, err, &closedErr)
}

// TestSubprocessTransportConcurrentWrites tests thread-safety of Write.
func TestSubprocessTransportConcurrentWrites(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	numWriters := 10
	numMessages := 100

	var wg sync.WaitGroup
	wg.Add(numWriters)

	// Consume stdin in background
	messagesWritten := make(chan struct{}, numWriters*numMessages)
	go func() {
		decoder := json.NewDecoder(runner.StdinPipe)
		for {
			var msg UserMessage
			err := decoder.Decode(&msg)
			if err != nil {
				return
			}
			messagesWritten <- struct{}{}
		}
	}()

	// Launch concurrent writers.
	for i := 0; i < numWriters; i++ {
		go func(id int) {
			defer wg.Done()
			for j := 0; j < numMessages; j++ {
				msg := UserMessage{
					Type:      "user",
					SessionID: "",
					Message: APIUserMessage{
						Role:    "user",
						Content: []UserContentBlock{{Type: "text", Text: "Message"}},
					},
				}
				err := transport.Write(ctx, msg)
				if err != nil {
					t.Errorf("writer %d: write failed: %v", id, err)
				}
			}
		}(i)
	}

	wg.Wait()

	// Give decoder time to process
	time.Sleep(100 * time.Millisecond)

	expected := numWriters * numMessages
	assert.Len(t, messagesWritten, expected, "should have written all messages")
}

// TestDiscoverCLIPath tests CLI path discovery.
func TestDiscoverCLIPath(t *testing.T) {
	t.Run("explicit path", func(t *testing.T) {
		opts := &Options{
			CLIPath: "/custom/path/claude",
		}

		path, err := DiscoverCLIPath(opts)
		require.NoError(t, err)
		assert.Equal(t, "/custom/path/claude", path)
	})

	t.Run("from PATH", func(t *testing.T) {
		opts := &Options{}

		// This will fail if claude is not in PATH, which is expected
		path, err := DiscoverCLIPath(opts)
		if err != nil {
			// Expected if claude not installed
			var notFoundErr *ErrCLINotFound
			assert.ErrorAs(t, err, &notFoundErr)
		} else {
			// If found, should be non-empty
			assert.NotEmpty(t, path)
		}
	})
}

// syncBuffer is a thread-safe buffer for testing.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// TestSubprocessTransportStderrForwarding tests stderr handling.
func TestSubprocessTransportStderrForwarding(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	// Use a thread-safe buffer since the transport's stderr goroutine will
	// write to it concurrently with our reads.
	stderrBuf := &syncBuffer{}

	transport := NewSubprocessTransportWithRunner(runner, opts)
	transport.SetStderrLogger(stderrBuf)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Write some stderr output.
	runner.StderrPipe.WriteString("Error line 1\n")
	runner.StderrPipe.WriteString("Error line 2\n")

	// Close write side to signal EOF to the scanner goroutine.
	runner.StderrPipe.CloseWrite()

	// Give the scanner goroutine time to process the data.
	time.Sleep(50 * time.Millisecond)

	// Verify stderr was captured.
	output := stderrBuf.String()
	assert.Contains(t, output, "Error line 1")
	assert.Contains(t, output, "Error line 2")
}

// TestSubprocessTransportIsAlive tests subprocess liveness check.
func TestSubprocessTransportIsAlive(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	// Not alive before connection
	assert.False(t, transport.IsAlive())

	// Connect - should be alive
	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	assert.True(t, transport.IsAlive())

	// After close, not alive
	transport.Close()
	assert.False(t, transport.IsAlive())
}

// TestSubprocessTransportIteratorEarlyStop tests that stopping iteration
// gracefully terminates the reader.
func TestSubprocessTransportIteratorEarlyStop(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Write many messages
	go func() {
		for i := 0; i < 100; i++ {
			msg := StreamEvent{
				Type:  "stream_event",
				Event: "delta",
				Delta: "text",
			}
			data, _ := json.Marshal(msg)
			data = append(data, '\n')
			runner.StdoutPipe.Write(data)
		}
		runner.StdoutPipe.CloseWrite()
	}()

	// Read only first 3 messages
	count := 0
	for msg, err := range transport.ReadMessages(ctx) {
		require.NoError(t, err)
		require.NotNil(t, msg)
		count++
		if count >= 3 {
			break // Stop early
		}
	}

	assert.Equal(t, 3, count)
	// Verify iterator stopped without blocking
}

// TestSubprocessTransportLargeMessage tests handling of large messages.
func TestSubprocessTransportLargeMessage(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Create a large message (10KB text)
	largeText := strings.Repeat("This is a large message. ", 400)

	go func() {
		msg := AssistantMessage{
			Type: "assistant",
			Message: struct {
				Role    string         `json:"role"`
				Content []ContentBlock `json:"content"`
			}{
				Role: "assistant",
				Content: []ContentBlock{
					{Type: "text", Text: largeText},
				},
			},
		}
		data, _ := json.Marshal(msg)
		data = append(data, '\n')
		runner.StdoutPipe.Write(data)
		runner.StdoutPipe.CloseWrite()
	}()

	// Read the large message
	var received Message
	for m, err := range transport.ReadMessages(ctx) {
		require.NoError(t, err)
		received = m
		break
	}

	require.NotNil(t, received)
	assistantMsg, ok := received.(AssistantMessage)
	require.True(t, ok)
	assert.Equal(t, largeText, assistantMsg.ContentText())
}

// TestSubprocessTransportConnectArguments tests that Connect builds correct args.
func TestSubprocessTransportConnectArguments(t *testing.T) {
	runner := NewMockSubprocessRunner()

	opts := &Options{
		Model:          "claude-sonnet-4-5-20250929",
		SystemPrompt:   "You are a helpful assistant",
		PermissionMode: PermissionModePlan,
		Verbose:        true,
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Verify runner was started and captured args.
	assert.True(t, runner.started)
	assert.Contains(t, runner.StartArgs, "--model=claude-sonnet-4-5-20250929")
	assert.Contains(t, runner.StartArgs, "--verbose")
}

// TestSubprocessTransportFileCheckpointingEnv checks EnableFileCheckpointing
// reaches the CLI as CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING, the only
// switch it reads for SDK sessions, and wins over a value in Options.Env.
func TestSubprocessTransportFileCheckpointingEnv(t *testing.T) {
	const key = "CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING"
	lastValue := func(env []string) (string, bool) {
		value, found := "", false
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, key+"="); ok {
				value, found = v, true
			}
		}
		return value, found
	}

	for _, enable := range []bool{false, true} {
		runner := NewMockSubprocessRunner()
		transport := NewSubprocessTransportWithRunner(runner, &Options{
			EnableFileCheckpointing: enable,
			Env:                     map[string]string{key: "false"},
		})
		require.NoError(t, transport.Connect(context.Background()))

		got, found := lastValue(runner.StartEnv)
		require.True(t, found)
		if enable {
			assert.Equal(t, "true", got)
		} else {
			assert.Equal(t, "false", got, "an unset option leaves Options.Env alone")
		}
		require.NoError(t, transport.Close())
	}
}

func TestSubprocessTransportExtraArgs(t *testing.T) {
	tests := []struct {
		name      string
		extraArgs map[string]*string
		wantTail  []string
	}{
		{
			name:      "nil",
			extraArgs: nil,
			wantTail:  nil,
		},
		{
			name:      "empty",
			extraArgs: map[string]*string{},
			wantTail:  nil,
		},
		{
			name:      "bare flag",
			extraArgs: map[string]*string{"debug": nil},
			wantTail:  []string{"--debug"},
		},
		{
			name: "valued flags sorted",
			extraArgs: map[string]*string{
				"foo": stringPtr("bar"),
				"baz": stringPtr("qux"),
			},
			wantTail: []string{"--baz", "qux", "--foo", "bar"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := NewMockSubprocessRunner()
			opts := NewOptions()
			opts.ExtraArgs = tt.extraArgs

			transport := NewSubprocessTransportWithRunner(runner, opts)

			err := transport.Connect(context.Background())
			require.NoError(t, err)
			defer transport.Close()

			if len(tt.wantTail) == 0 {
				assertArgAbsent(t, runner.StartArgs, "--debug")
				assertArgAbsent(t, runner.StartArgs, "--baz")
				assertArgAbsent(t, runner.StartArgs, "--foo")
				return
			}

			require.GreaterOrEqual(t, len(runner.StartArgs), len(tt.wantTail))
			assert.Equal(t, tt.wantTail, runner.StartArgs[len(runner.StartArgs)-len(tt.wantTail):])
		})
	}
}

func TestSubprocessTransportSettingsPath(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()
	WithSettingsPath("/tmp/claude-settings.json")(opts)

	transport := NewSubprocessTransportWithRunner(runner, opts)

	err := transport.Connect(context.Background())
	require.NoError(t, err)
	defer transport.Close()

	// --settings keeps the flag/value pair form; see flagArgs.
	assert.Subset(t, runner.StartArgs,
		[]string{"--settings", "/tmp/claude-settings.json"})
	assertArgAbsent(t, runner.StartArgs, "--managed-settings")
}

// TestSubprocessTransportDashLeadingValues pins the two argv forms the TS SDK
// uses. Scalar flags are always one "--flag=value" element, so a value that
// begins with "-" can't be read as the next option. --settings,
// --managed-settings, --mcp-config and extra args stay a pair and switch to
// the joined form only for such a value.
func TestSubprocessTransportDashLeadingValues(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()
	opts.SystemPrompt = "- be terse"
	opts.AdditionalDirectories = []string{"-scratch"}
	WithSettingsPath("-settings.json")(opts)
	dash, plain := "-1", "1"
	opts.ExtraArgs = map[string]*string{"dash": &dash, "plain": &plain}

	transport := NewSubprocessTransportWithRunner(runner, opts)
	require.NoError(t, transport.Connect(context.Background()))
	defer transport.Close()

	assert.Contains(t, runner.StartArgs, "--system-prompt=- be terse")
	assert.Contains(t, runner.StartArgs, "--add-dir=-scratch")
	assert.Contains(t, runner.StartArgs, "--settings=-settings.json")
	assert.Contains(t, runner.StartArgs, "--dash=-1")
	assert.Subset(t, runner.StartArgs, []string{"--plain", "1"})
}

func TestSubprocessTransportInlineSettings(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()
	WithSettings(Settings{
		Model: "claude-sonnet-4-5-20250929",
		Permissions: &SettingsPermissions{
			Allow:       []string{"Bash(git status)"},
			DefaultMode: PermissionModePlan,
		},
		EnabledPlugins: map[string]interface{}{
			"formatter@anthropic-tools": true,
		},
		ExtraKnownMarketplaces: map[string]SettingsMarketplace{
			"team-tools": {
				Source: SettingsMarketplaceSource{
					"source": "github",
					"repo":   "example/tools",
				},
			},
		},
	})(opts)

	transport := NewSubprocessTransportWithRunner(runner, opts)

	err := transport.Connect(context.Background())
	require.NoError(t, err)
	defer transport.Close()

	settingsIndex := argIndex(runner.StartArgs, "--settings")
	require.NotEqual(t, -1, settingsIndex, "expected --settings in %v", runner.StartArgs)
	require.Less(t, settingsIndex+1, len(runner.StartArgs))

	var got Settings
	require.NoError(t, json.Unmarshal([]byte(runner.StartArgs[settingsIndex+1]), &got))
	assert.Equal(t, "claude-sonnet-4-5-20250929", got.Model)
	require.NotNil(t, got.Permissions)
	assert.Equal(t, []string{"Bash(git status)"}, got.Permissions.Allow)
	assert.Equal(t, PermissionModePlan, got.Permissions.DefaultMode)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(runner.StartArgs[settingsIndex+1]), &raw))
	assert.Equal(t, true, raw["enabledPlugins"].(map[string]interface{})["formatter@anthropic-tools"])
	assert.Equal(t, "github",
		raw["extraKnownMarketplaces"].(map[string]interface{})["team-tools"].(map[string]interface{})["source"].(map[string]interface{})["source"])
}

func TestSubprocessTransportManagedSettings(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()
	WithManagedSettings(Settings{
		FallbackModel:   []string{"opus", "sonnet", "default"},
		AvailableModels: []string{"opus", "sonnet"},
		Sandbox: &SettingsSandbox{
			Enabled:           boolPtr(true),
			FailIfUnavailable: boolPtr(false),
		},
	})(opts)

	transport := NewSubprocessTransportWithRunner(runner, opts)

	err := transport.Connect(context.Background())
	require.NoError(t, err)
	defer transport.Close()

	managedIndex := argIndex(runner.StartArgs, "--managed-settings")
	require.NotEqual(t, -1, managedIndex, "expected --managed-settings in %v", runner.StartArgs)
	require.Less(t, managedIndex+1, len(runner.StartArgs))

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(runner.StartArgs[managedIndex+1]), &raw))
	assert.Equal(t, []interface{}{"opus", "sonnet", "default"}, raw["fallbackModel"])
	assert.Equal(t, []interface{}{"opus", "sonnet"}, raw["availableModels"])
	assert.Equal(t, true, raw["sandbox"].(map[string]interface{})["enabled"])
	assert.Equal(t, false, raw["sandbox"].(map[string]interface{})["failIfUnavailable"])
	assertArgAbsent(t, runner.StartArgs, "--settings")
}

func TestSubprocessTransportSettingsBeforeExtraArgs(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()
	WithSettings(Settings{Model: "claude-opus-4-5-20250929"})(opts)
	WithManagedSettings(Settings{ForceRemoteSettingsRefresh: boolPtr(true)})(opts)
	WithExtraArgs(map[string]*string{
		"zz-extra": stringPtr("tail"),
	})(opts)

	transport := NewSubprocessTransportWithRunner(runner, opts)

	err := transport.Connect(context.Background())
	require.NoError(t, err)
	defer transport.Close()

	settingsIndex := argIndex(runner.StartArgs, "--settings")
	managedIndex := argIndex(runner.StartArgs, "--managed-settings")
	extraIndex := argIndex(runner.StartArgs, "--zz-extra")
	require.NotEqual(t, -1, settingsIndex)
	require.NotEqual(t, -1, managedIndex)
	require.NotEqual(t, -1, extraIndex)
	assert.Less(t, settingsIndex, extraIndex)
	assert.Less(t, managedIndex, extraIndex)
	assert.Equal(t, []string{"--zz-extra", "tail"}, runner.StartArgs[len(runner.StartArgs)-2:])
}

func TestSubprocessTransportMainAgentArguments(t *testing.T) {
	tests := []struct {
		name      string
		mainAgent string
		want      bool
	}{
		{
			name:      "empty",
			mainAgent: "",
			want:      false,
		},
		{
			name:      "reviewer",
			mainAgent: "reviewer",
			want:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := NewMockSubprocessRunner()
			opts := NewOptions()
			opts.MainAgent = tt.mainAgent

			transport := NewSubprocessTransportWithRunner(runner, opts)

			err := transport.Connect(context.Background())
			require.NoError(t, err)
			defer transport.Close()

			if tt.want {
				assertArgValue(t, runner.StartArgs, "--agent", tt.mainAgent)
			} else {
				assertArgAbsent(t, runner.StartArgs, "--agent")
			}
		})
	}
}

func TestWithMainAgent(t *testing.T) {
	opts := NewOptions()

	WithMainAgent("reviewer")(opts)

	assert.Equal(t, "reviewer", opts.MainAgent)
}

func TestSubprocessTransportThinkingArguments(t *testing.T) {
	tests := []struct {
		name       string
		thinking   *ThinkingConfig
		wantFlag   string
		wantValue  string
		absentFlag string
	}{
		{
			name:       "adaptive",
			thinking:   ThinkingAdaptive(),
			wantFlag:   "--thinking",
			wantValue:  "adaptive",
			absentFlag: "--max-thinking-tokens",
		},
		{
			name:       "enabled",
			thinking:   ThinkingEnabled(4096),
			wantFlag:   "--max-thinking-tokens",
			wantValue:  "4096",
			absentFlag: "--thinking",
		},
		{
			name:       "enabled without budget uses adaptive",
			thinking:   &ThinkingConfig{Type: "enabled"},
			wantFlag:   "--thinking",
			wantValue:  "adaptive",
			absentFlag: "--max-thinking-tokens",
		},
		{
			name:       "disabled",
			thinking:   ThinkingDisabled(),
			wantFlag:   "--thinking",
			wantValue:  "disabled",
			absentFlag: "--max-thinking-tokens",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := NewMockSubprocessRunner()
			opts := NewOptions()
			opts.Thinking = tt.thinking

			transport := NewSubprocessTransportWithRunner(runner, opts)

			err := transport.Connect(context.Background())
			require.NoError(t, err)
			defer transport.Close()

			assertArgValue(t, runner.StartArgs, tt.wantFlag, tt.wantValue)
			assertArgAbsent(t, runner.StartArgs, tt.absentFlag)
		})
	}
}

func TestSubprocessTransportThinkingNilOmitsFlags(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()
	opts.Thinking = nil

	transport := NewSubprocessTransportWithRunner(runner, opts)

	err := transport.Connect(context.Background())
	require.NoError(t, err)
	defer transport.Close()

	assertArgAbsent(t, runner.StartArgs, "--thinking")
	assertArgAbsent(t, runner.StartArgs, "--max-thinking-tokens")
}

func TestSubprocessTransportThinkingDisplay(t *testing.T) {
	tests := []struct {
		name    string
		build   func() *ThinkingConfig
		present bool
		value   string
	}{
		{
			name: "adaptive with summarized",
			build: func() *ThinkingConfig {
				c := ThinkingAdaptive()
				c.Display = ThinkingDisplaySummarized
				return c
			},
			present: true,
			value:   "summarized",
		},
		{
			name: "enabled with omitted",
			build: func() *ThinkingConfig {
				c := ThinkingEnabled(1024)
				c.Display = ThinkingDisplayOmitted
				return c
			},
			present: true,
			value:   "omitted",
		},
		{
			name: "disabled ignores display",
			build: func() *ThinkingConfig {
				c := ThinkingDisabled()
				c.Display = ThinkingDisplaySummarized
				return c
			},
			present: false,
		},
		{
			name:    "adaptive without display omits flag",
			build:   ThinkingAdaptive,
			present: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := NewMockSubprocessRunner()
			opts := NewOptions()
			opts.Thinking = tt.build()

			transport := NewSubprocessTransportWithRunner(runner, opts)

			err := transport.Connect(context.Background())
			require.NoError(t, err)
			defer transport.Close()

			if tt.present {
				assertArgValue(t, runner.StartArgs, "--thinking-display", tt.value)
			} else {
				assertArgAbsent(t, runner.StartArgs, "--thinking-display")
			}
		})
	}
}

func TestSubprocessTransportMCPConfigEncoding(t *testing.T) {
	tests := []struct {
		name       string
		serverName string
		config     MCPServerConfig
		want       map[string]interface{}
		absentKeys []string
	}{
		{
			name:       "stdio explicit type",
			serverName: "local",
			config: MCPServerConfig{
				Type:    "stdio",
				Command: "x",
				Args:    []string{"y"},
			},
			want: map[string]interface{}{
				"type":    "stdio",
				"command": "x",
				"args":    []interface{}{"y"},
			},
		},
		{
			name:       "stdio with timeout",
			serverName: "local",
			config: MCPServerConfig{
				Type:    "stdio",
				Command: "x",
				Timeout: func() *int {
					v := 5000
					return &v
				}(),
			},
			want: map[string]interface{}{
				"type":    "stdio",
				"command": "x",
				"timeout": float64(5000),
			},
		},
		{
			name:       "stdio with alwaysLoad",
			serverName: "local",
			config: MCPServerConfig{
				Type:    "stdio",
				Command: "x",
				AlwaysLoad: func() *bool {
					v := true
					return &v
				}(),
			},
			want: map[string]interface{}{
				"type":       "stdio",
				"command":    "x",
				"alwaysLoad": true,
			},
		},
		{
			name:       "stdio implicit type",
			serverName: "local",
			config: MCPServerConfig{
				Command: "x",
			},
			want: map[string]interface{}{
				"type":    "stdio",
				"command": "x",
			},
		},
		{
			name:       "http minimal",
			serverName: "remote",
			config: MCPServerConfig{
				Type: "http",
				URL:  "https://example.com/mcp",
			},
			want: map[string]interface{}{
				"type": "http",
				"url":  "https://example.com/mcp",
			},
			absentKeys: []string{"command", "headers", "tools"},
		},
		{
			name:       "http with headers and tools",
			serverName: "remote",
			config: MCPServerConfig{
				Type: "http",
				URL:  "https://example.com/mcp",
				Headers: map[string]string{
					"Authorization": "Bearer token",
				},
				Tools: []MCPServerToolPolicy{
					{Name: "foo", PermissionPolicy: MCPToolPolicyAllowAlways},
					{Name: "bar", PermissionPolicy: MCPToolPolicyAskAlways, OrgMaxPermission: MCPOrgMaxPermissionAsk},
				},
			},
			want: map[string]interface{}{
				"type": "http",
				"url":  "https://example.com/mcp",
				"headers": map[string]interface{}{
					"Authorization": "Bearer token",
				},
				"tools": []interface{}{
					map[string]interface{}{
						"name":              "foo",
						"permission_policy": "always_allow",
					},
					map[string]interface{}{
						"name":               "bar",
						"permission_policy":  "always_ask",
						"org_max_permission": "ask",
					},
				},
			},
		},
		{
			name:       "sse with headers",
			serverName: "events",
			config: MCPServerConfig{
				Type: "sse",
				URL:  "https://example.com/sse",
				Headers: map[string]string{
					"X-API-Key": "secret",
				},
			},
			want: map[string]interface{}{
				"type": "sse",
				"url":  "https://example.com/sse",
				"headers": map[string]interface{}{
					"X-API-Key": "secret",
				},
			},
		},
		{
			name:       "http omits empty headers and tools",
			serverName: "remote",
			config: MCPServerConfig{
				Type:    "http",
				URL:     "https://example.com/mcp",
				Headers: map[string]string{},
				Tools:   []MCPServerToolPolicy{},
			},
			want: map[string]interface{}{
				"type": "http",
				"url":  "https://example.com/mcp",
			},
			absentKeys: []string{"headers", "tools"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := NewMockSubprocessRunner()
			opts := NewOptions()
			opts.MCPServers = map[string]MCPServerConfig{
				tt.serverName: tt.config,
			}

			transport := NewSubprocessTransportWithRunner(runner, opts)
			err := transport.Connect(context.Background())
			require.NoError(t, err)
			defer transport.Close()

			configs := decodeMCPConfigArgs(t, runner.StartArgs)
			require.Len(t, configs, 1)
			require.Contains(t, configs, tt.serverName)
			assert.Equal(t, tt.want, configs[tt.serverName])
			for _, key := range tt.absentKeys {
				assert.NotContains(t, configs[tt.serverName], key)
			}
		})
	}
}

func TestSubprocessTransportMCPConfigMultipleServers(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()
	opts.MCPServers = map[string]MCPServerConfig{
		"local": {
			Command: "local-mcp",
		},
		"remote": {
			Type: "http",
			URL:  "https://example.com/mcp",
		},
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)
	err := transport.Connect(context.Background())
	require.NoError(t, err)
	defer transport.Close()

	configs := decodeMCPConfigArgs(t, runner.StartArgs)
	require.Len(t, configs, 2)
	assert.Equal(t, map[string]interface{}{
		"type":    "stdio",
		"command": "local-mcp",
	}, configs["local"])
	assert.Equal(t, map[string]interface{}{
		"type": "http",
		"url":  "https://example.com/mcp",
	}, configs["remote"])

	var flagCount int
	for _, arg := range runner.StartArgs {
		if arg == "--mcp-config" {
			flagCount++
		}
	}
	assert.Equal(t, 2, flagCount)
}

func TestSubprocessTransportEffortArguments(t *testing.T) {
	tests := []struct {
		name   string
		effort EffortLevel
	}{
		{name: "low", effort: EffortLow},
		{name: "medium", effort: EffortMedium},
		{name: "high", effort: EffortHigh},
		{name: "xhigh", effort: EffortXHigh},
		{name: "max", effort: EffortMax},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := NewMockSubprocessRunner()
			opts := NewOptions()
			opts.Effort = tt.effort

			transport := NewSubprocessTransportWithRunner(runner, opts)

			err := transport.Connect(context.Background())
			require.NoError(t, err)
			defer transport.Close()

			assertArgValue(t, runner.StartArgs, "--effort", string(tt.effort))
		})
	}
}

func TestSubprocessTransportEffortEmptyOmitsFlag(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()
	opts.Effort = ""

	transport := NewSubprocessTransportWithRunner(runner, opts)

	err := transport.Connect(context.Background())
	require.NoError(t, err)
	defer transport.Close()

	assertArgAbsent(t, runner.StartArgs, "--effort")
}

func TestSubprocessTransportTaskBudgetArguments(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()
	opts.TaskBudget = &TaskBudget{Total: 1000}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	err := transport.Connect(context.Background())
	require.NoError(t, err)
	defer transport.Close()

	assertArgValue(t, runner.StartArgs, "--task-budget", "1000")
}

func TestWithTaskBudgetSetsFreshBudget(t *testing.T) {
	opts := NewOptions()

	WithTaskBudget(1000)(opts)

	require.NotNil(t, opts.TaskBudget)
	assert.Equal(t, 1000, opts.TaskBudget.Total)
}

func TestSubprocessTransportTaskBudgetNilOmitsFlag(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()
	opts.TaskBudget = nil

	transport := NewSubprocessTransportWithRunner(runner, opts)

	err := transport.Connect(context.Background())
	require.NoError(t, err)
	defer transport.Close()

	assertArgAbsent(t, runner.StartArgs, "--task-budget")
}

func TestSubprocessTransportMaxThinkingTokensStillWorks(t *testing.T) {
	tokens := 2048
	runner := NewMockSubprocessRunner()
	opts := NewOptions()
	opts.MaxThinkingTokens = &tokens

	transport := NewSubprocessTransportWithRunner(runner, opts)

	err := transport.Connect(context.Background())
	require.NoError(t, err)
	defer transport.Close()

	assertArgValue(t, runner.StartArgs, "--max-thinking-tokens", "2048")
	assertArgAbsent(t, runner.StartArgs, "--thinking")
}

func TestSubprocessTransportMaxThinkingTokensZeroDisablesThinking(t *testing.T) {
	tokens := 0
	runner := NewMockSubprocessRunner()
	opts := NewOptions()
	opts.MaxThinkingTokens = &tokens

	transport := NewSubprocessTransportWithRunner(runner, opts)

	err := transport.Connect(context.Background())
	require.NoError(t, err)
	defer transport.Close()

	assert.Contains(t, runner.StartArgs, "--thinking=disabled")
	assertArgAbsent(t, runner.StartArgs, "--max-thinking-tokens")
}

func TestSubprocessTransportThinkingPrecedesMaxThinkingTokens(t *testing.T) {
	tokens := 2048
	runner := NewMockSubprocessRunner()
	opts := NewOptions()
	opts.Thinking = ThinkingDisabled()
	opts.MaxThinkingTokens = &tokens

	transport := NewSubprocessTransportWithRunner(runner, opts)

	err := transport.Connect(context.Background())
	require.NoError(t, err)
	defer transport.Close()

	assert.Contains(t, runner.StartArgs, "--thinking=disabled")
	assertArgAbsent(t, runner.StartArgs, "--max-thinking-tokens")
}

// TestSubprocessTransportWorkingDirectory tests that Cwd option is passed to runner.
func TestSubprocessTransportWorkingDirectory(t *testing.T) {
	runner := NewMockSubprocessRunner()

	opts := &Options{
		Cwd: "/custom/working/directory",
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Verify cwd was passed to the runner.
	assert.True(t, runner.started)
	assert.Equal(t, "/custom/working/directory", runner.StartCwd)
}

// TestSubprocessTransportDefaultWorkingDirectory tests that empty Cwd uses the
// default behavior (inheriting the parent process's working directory).
func TestSubprocessTransportDefaultWorkingDirectory(t *testing.T) {
	runner := NewMockSubprocessRunner()

	opts := &Options{
		// No Cwd set - should pass empty string.
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Verify empty cwd was passed to the runner.
	assert.True(t, runner.started)
	assert.Empty(t, runner.StartCwd)
}

// TestSubprocessTransportSessionOptions tests that session options are passed correctly.
func TestSubprocessTransportSessionOptions(t *testing.T) {
	runner := NewMockSubprocessRunner()

	opts := &Options{
		SessionOptions: SessionOptions{
			Resume:          "session-123",
			ForkSession:     true,
			ResumeSessionAt: "msg-uuid-456",
		},
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Verify session flags were passed to CLI.
	assert.True(t, runner.started)
	assert.Contains(t, runner.StartArgs, "--resume=session-123")
	assert.Contains(t, runner.StartArgs, "--fork-session")
	assert.Contains(t, runner.StartArgs, "--resume-session-at=msg-uuid-456")
}

// TestSubprocessTransportResumeDropsTurn verifies the fork-point guard flag is
// emitted with its UUID only when SessionOptions.ResumeDropsTurn is set.
func TestSubprocessTransportResumeDropsTurn(t *testing.T) {
	t.Run("set", func(t *testing.T) {
		runner := NewMockSubprocessRunner()
		opts := &Options{
			SessionOptions: SessionOptions{
				Resume:          "session-123",
				ResumeSessionAt: "msg-uuid-456",
				ResumeDropsTurn: "prompt-uuid-789",
			},
		}

		transport := NewSubprocessTransportWithRunner(runner, opts)
		require.NoError(t, transport.Connect(context.Background()))
		defer transport.Close()

		assertArgValue(t, runner.StartArgs, "--resume-drops-turn",
			"prompt-uuid-789")
	})

	t.Run("unset", func(t *testing.T) {
		runner := NewMockSubprocessRunner()
		opts := &Options{
			SessionOptions: SessionOptions{
				Resume:          "session-123",
				ResumeSessionAt: "msg-uuid-456",
			},
		}

		transport := NewSubprocessTransportWithRunner(runner, opts)
		require.NoError(t, transport.Connect(context.Background()))
		defer transport.Close()

		assert.NotContains(t, runner.StartArgs, "--resume-drops-turn")
	})
}

// TestSubprocessTransportForkFrom verifies that WithForkSession emits
// --resume <parentID> --fork-session so the CLI branches a new session.
func TestSubprocessTransportForkFrom(t *testing.T) {
	runner := NewMockSubprocessRunner()

	opts := &Options{
		SessionOptions: SessionOptions{
			ForkFrom: "parent-session-abc",
		},
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	assert.True(t, runner.started)
	assert.Contains(t, runner.StartArgs, "--resume=parent-session-abc")
	assert.Contains(t, runner.StartArgs, "--fork-session")
}

// TestSubprocessTransportCloseTimeout tests forced kill on close timeout.
func TestSubprocessTransportCloseTimeout(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)

	// Don't let runner exit naturally - simulate hung process
	// The Close method should timeout and force kill

	// Close with timeout (this will take 5 seconds due to timeout)
	done := make(chan struct{})
	go func() {
		transport.Close()
		close(done)
	}()

	// Should complete within reasonable time (5s timeout + overhead)
	select {
	case <-done:
		// Success - Close completed
	case <-time.After(7 * time.Second):
		t.Fatal("Close did not complete within timeout")
	}

	// Verify transport is closed
	assert.True(t, transport.closed.Load())
}

// TestSubprocessTransportAdditionalDirectories tests that --add-dir flags are
// passed to the CLI for each configured additional directory.
func TestSubprocessTransportAdditionalDirectories(t *testing.T) {
	runner := NewMockSubprocessRunner()

	opts := &Options{
		AdditionalDirectories: []string{"/tmp", "/var/data", "/home/user/docs"},
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Verify each directory is passed as --add-dir flag.
	assert.True(t, runner.started)
	for _, dir := range opts.AdditionalDirectories {
		assert.Contains(t, runner.StartArgs, "--add-dir="+dir)
	}
}

// TestSubprocessTransportBetas tests that Betas are passed to the CLI as a
// single --betas flag with a comma-separated value.
func TestSubprocessTransportBetas(t *testing.T) {
	runner := NewMockSubprocessRunner()

	opts := &Options{
		Betas: []string{"context-1m-2025-08-07", "some-other-beta"},
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	assert.True(t, runner.started)
	assertArgValue(t, runner.StartArgs, "--betas",
		"context-1m-2025-08-07,some-other-beta")
}

// TestSubprocessTransportBetasEmpty verifies no --betas flag is emitted when
// Betas is empty.
func TestSubprocessTransportBetasEmpty(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	for _, arg := range runner.StartArgs {
		assert.NotEqual(t, "--betas", arg,
			"unexpected --betas in args: %v", runner.StartArgs)
	}
}

func TestSubprocessTransportDebugOptions(t *testing.T) {
	tests := []struct {
		name               string
		debug              bool
		debugFile          string
		wantDebug          bool
		wantDebugFile      bool
		wantDebugFileValue string
	}{
		{
			name: "disabled",
		},
		{
			name:      "debug enabled",
			debug:     true,
			wantDebug: true,
		},
		{
			name:               "debug file enables debug",
			debugFile:          "/tmp/x.log",
			wantDebugFile:      true,
			wantDebugFileValue: "/tmp/x.log",
		},
		{
			name:               "debug file wins over debug",
			debug:              true,
			debugFile:          "/tmp/x.log",
			wantDebugFile:      true,
			wantDebugFileValue: "/tmp/x.log",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := NewMockSubprocessRunner()
			opts := &Options{
				Debug:     tt.debug,
				DebugFile: tt.debugFile,
			}

			transport := NewSubprocessTransportWithRunner(runner, opts)

			err := transport.Connect(context.Background())
			require.NoError(t, err)
			defer transport.Close()

			if tt.wantDebug {
				assert.Contains(t, runner.StartArgs, "--debug")
			} else {
				assertArgAbsent(t, runner.StartArgs, "--debug")
			}

			if tt.wantDebugFile {
				assertArgValue(t, runner.StartArgs, "--debug-file", tt.wantDebugFileValue)
			} else {
				assertArgAbsent(t, runner.StartArgs, "--debug-file")
			}
		})
	}
}

// TestSubprocessTransportExcludeDynamicSystemPromptSections tests the flag is
// passed when the option is enabled.
func TestSubprocessTransportExcludeDynamicSystemPromptSections(t *testing.T) {
	runner := NewMockSubprocessRunner()

	opts := &Options{
		ExcludeDynamicSystemPromptSections: true,
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	assert.True(t, runner.started)
	assert.Contains(t, runner.StartArgs,
		"--exclude-dynamic-system-prompt-sections")
}

// TestSubprocessTransportExcludeDynamicSystemPromptSectionsDefault verifies
// the flag is absent by default.
func TestSubprocessTransportExcludeDynamicSystemPromptSectionsDefault(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	for _, arg := range runner.StartArgs {
		assert.NotEqual(t, "--exclude-dynamic-system-prompt-sections", arg,
			"unexpected flag in args: %v", runner.StartArgs)
	}
}

// TestSubprocessTransportAdditionalDirectoriesEmpty tests that no --add-dir
// flags are passed when AdditionalDirectories is empty.
func TestSubprocessTransportAdditionalDirectoriesEmpty(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Verify no --add-dir flag is present.
	for _, arg := range runner.StartArgs {
		assert.NotEqual(t, "--add-dir", arg, "unexpected --add-dir in args: %v", runner.StartArgs)
	}
}

// TestSubprocessTransportLargeMessageExceeds64KB tests that messages larger
// than the default bufio.MaxScanTokenSize (64KB) are handled correctly after
// the scanner buffer increase.
func TestSubprocessTransportLargeMessageExceeds64KB(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := NewOptions()

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Create a message exceeding the old 64KB scanner limit. The text
	// content is ~200KB which, once JSON-encoded, produces a single line
	// well above 64KB.
	largeText := strings.Repeat("A", 200*1024)

	go func() {
		msg := AssistantMessage{
			Type: "assistant",
			Message: struct {
				Role    string         `json:"role"`
				Content []ContentBlock `json:"content"`
			}{
				Role: "assistant",
				Content: []ContentBlock{
					{Type: "text", Text: largeText},
				},
			},
		}
		data, _ := json.Marshal(msg)
		data = append(data, '\n')
		runner.StdoutPipe.Write(data)
		runner.StdoutPipe.CloseWrite()
	}()

	// Read the large message — this would fail with the old 64KB buffer.
	var received Message
	for m, err := range transport.ReadMessages(ctx) {
		require.NoError(t, err)
		received = m
		break
	}

	require.NotNil(t, received)
	assistantMsg, ok := received.(AssistantMessage)
	require.True(t, ok)
	assert.Equal(t, largeText, assistantMsg.ContentText())
}

// TestStderrCallbackWriter tests that the stderrCallbackWriter adapter
// correctly bridges io.Writer to a func(string) callback.
func TestStderrCallbackWriter(t *testing.T) {
	var captured []string
	var mu sync.Mutex

	writer := &stderrCallbackWriter{
		callback: func(data string) {
			mu.Lock()
			defer mu.Unlock()
			captured = append(captured, data)
		},
	}

	// Write some data.
	n, err := writer.Write([]byte("hello"))
	require.NoError(t, err)
	assert.Equal(t, 5, n)

	n, err = writer.Write([]byte("world"))
	require.NoError(t, err)
	assert.Equal(t, 5, n)

	// Verify callbacks were invoked with correct data.
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, captured, 2)
	assert.Equal(t, "hello", captured[0])
	assert.Equal(t, "world", captured[1])
}

// TestStderrCallbackWriterEmpty tests that empty writes still invoke the
// callback and report zero bytes written.
func TestStderrCallbackWriterEmpty(t *testing.T) {
	callCount := 0
	writer := &stderrCallbackWriter{
		callback: func(data string) {
			callCount++
			assert.Equal(t, "", data)
		},
	}

	n, err := writer.Write([]byte{})
	require.NoError(t, err)
	assert.Equal(t, 0, n)
	assert.Equal(t, 1, callCount)
}

// TestSubprocessTransportStderrCallbackWiring tests that when Options.Stderr
// is set, Connect wires it to the transport via stderrCallbackWriter so that
// stderr output from the CLI subprocess reaches the callback.
func TestSubprocessTransportStderrCallbackWiring(t *testing.T) {
	runner := NewMockSubprocessRunner()

	var captured []string
	var mu sync.Mutex

	opts := &Options{
		Stderr: func(data string) {
			mu.Lock()
			defer mu.Unlock()
			captured = append(captured, data)
		},
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	// Simulate what Client.Connect does: wire the stderr callback.
	transport.SetStderrLogger(&stderrCallbackWriter{
		callback: opts.Stderr,
	})

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	// Write stderr output from the "CLI".
	runner.StderrPipe.WriteString("debug: loading config\n")
	runner.StderrPipe.WriteString("warn: deprecated option\n")
	runner.StderrPipe.CloseWrite()

	// Give the stderr goroutine time to process.
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()

	// The transport's stderr goroutine uses bufio.Scanner which strips
	// newlines and then fmt.Fprintln adds them back. The callback receives
	// the full line including the trailing newline from Fprintln.
	require.GreaterOrEqual(t, len(captured), 2)

	joined := strings.Join(captured, "")
	assert.Contains(t, joined, "debug: loading config")
	assert.Contains(t, joined, "warn: deprecated option")
}

func TestPermissionModeStringValues(t *testing.T) {
	assert.Equal(t, "auto", string(PermissionModeAuto))
	assert.Equal(t, "dontAsk", string(PermissionModeDontAsk))
}

func TestSubprocessTransportPermissionModeArguments(t *testing.T) {
	tests := []struct {
		name string
		mode PermissionMode
		want string
	}{
		{name: "default", mode: PermissionModeDefault, want: "default"},
		{name: "plan", mode: PermissionModePlan, want: "plan"},
		{name: "accept edits", mode: PermissionModeAcceptEdits, want: "acceptEdits"},
		{name: "bypass all", mode: PermissionModeBypassAll, want: "bypassPermissions"},
		{name: "dont ask", mode: PermissionModeDontAsk, want: "dontAsk"},
		{name: "auto", mode: PermissionModeAuto, want: "auto"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := NewMockSubprocessRunner()
			opts := &Options{
				PermissionMode: tt.mode,
			}

			transport := NewSubprocessTransportWithRunner(runner, opts)

			ctx := context.Background()
			err := transport.Connect(ctx)
			require.NoError(t, err)
			defer transport.Close()

			assertArgValue(t, runner.StartArgs, "--permission-mode", tt.want)
		})
	}
}

// TestSubprocessTransportPlugins tests that each configured plugin reaches the
// CLI, and that skipping MCP discovery selects the no-mcp flag rather than
// passing an argument.
func TestSubprocessTransportPlugins(t *testing.T) {
	runner := NewMockSubprocessRunner()

	opts := &Options{
		Plugins: []PluginConfig{
			{Type: PluginTypeLocal, Path: "/plugins/lint"},
			{
				Type:             PluginTypeLocal,
				Path:             "/plugins/deploy",
				SkipMcpDiscovery: true,
			},
		},
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	err := transport.Connect(ctx)
	require.NoError(t, err)
	defer transport.Close()

	assert.True(t, runner.started)
	assert.Contains(t, runner.StartArgs, "--plugin-dir=/plugins/lint")
	assert.Contains(t, runner.StartArgs, "--plugin-dir-no-mcp=/plugins/deploy")

	// The two flags are alternatives; a no-mcp plugin must not also produce a
	// plain --plugin-dir for the same path.
	assert.NotContains(t, runner.StartArgs, "--plugin-dir=/plugins/deploy",
		"no-mcp plugin leaked a plain --plugin-dir")
}

// Plugin order is meaningful — a later plugin can shadow an earlier one — so
// the flags must come out in the order they were configured.
func TestSubprocessTransportPluginsPreserveOrder(t *testing.T) {
	runner := NewMockSubprocessRunner()

	opts := &Options{
		Plugins: []PluginConfig{
			{Type: PluginTypeLocal, Path: "/plugins/a"},
			{Type: PluginTypeLocal, Path: "/plugins/b"},
			{Type: PluginTypeLocal, Path: "/plugins/c"},
		},
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	ctx := context.Background()
	require.NoError(t, transport.Connect(ctx))
	defer transport.Close()

	var paths []string
	for _, arg := range runner.StartArgs {
		if path, ok := strings.CutPrefix(arg, "--plugin-dir="); ok {
			paths = append(paths, path)
		}
	}
	assert.Equal(t, []string{"/plugins/a", "/plugins/b", "/plugins/c"}, paths)
}

// An unsupported type fails the connect rather than loading nothing quietly.
func TestSubprocessTransportPluginsRejectUnsupportedType(t *testing.T) {
	for _, pluginType := range []string{"", "remote", "url"} {
		t.Run(pluginType, func(t *testing.T) {
			runner := NewMockSubprocessRunner()

			opts := &Options{
				Plugins: []PluginConfig{
					{Type: pluginType, Path: "/plugins/x"},
				},
			}

			transport := NewSubprocessTransportWithRunner(runner, opts)

			err := transport.Connect(context.Background())
			require.Error(t, err)
			assert.Contains(t, err.Error(), "unsupported plugin type")
			assert.False(t, runner.started,
				"the CLI must not start with a plugin it cannot load")
		})
	}
}

// TestSubprocessTransportPluginsEmpty tests that no plugin flag is present when
// none are configured.
func TestSubprocessTransportPluginsEmpty(t *testing.T) {
	runner := NewMockSubprocessRunner()

	transport := NewSubprocessTransportWithRunner(runner, &Options{})

	ctx := context.Background()
	require.NoError(t, transport.Connect(ctx))
	defer transport.Close()

	for _, arg := range runner.StartArgs {
		assert.NotEqual(t, "--plugin-dir", arg)
		assert.NotEqual(t, "--plugin-dir-no-mcp", arg)
	}
}

// TestSubprocessTransportPluginDeliveryInitialize tests that initialize
// delivery replaces the per-plugin flags with --await-initialize. The two are
// exclusive: --await-initialize makes the CLI wait for the initialize request
// before doing plugin work, so leaving the flags in would load each plugin a
// second time at a point the request was meant to own.
func TestSubprocessTransportPluginDeliveryInitialize(t *testing.T) {
	runner := NewMockSubprocessRunner()

	opts := &Options{
		PluginDelivery: PluginDeliveryInitialize,
		Plugins: []PluginConfig{
			{Type: PluginTypeLocal, Path: "/plugins/lint"},
			{
				Type:             PluginTypeLocal,
				Path:             "/plugins/deploy",
				SkipMcpDiscovery: true,
			},
		},
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	require.NoError(t, transport.Connect(context.Background()))
	defer transport.Close()

	assert.Contains(t, runner.StartArgs, "--await-initialize")
	for _, arg := range runner.StartArgs {
		assert.NotEqual(t, "--plugin-dir", arg,
			"argv delivery leaked alongside --await-initialize: %v",
			runner.StartArgs)
		assert.NotEqual(t, "--plugin-dir-no-mcp", arg)
	}
}

// Argv delivery is the default, so an unset PluginDelivery must not put a
// version floor on the CLI by emitting --await-initialize.
func TestSubprocessTransportPluginDeliveryDefaultsToArgv(t *testing.T) {
	for _, delivery := range []PluginDelivery{"", PluginDeliveryArgv} {
		t.Run(string(delivery), func(t *testing.T) {
			runner := NewMockSubprocessRunner()

			opts := &Options{
				PluginDelivery: delivery,
				Plugins: []PluginConfig{
					{Type: PluginTypeLocal, Path: "/plugins/lint"},
				},
			}

			transport := NewSubprocessTransportWithRunner(runner, opts)

			require.NoError(t, transport.Connect(context.Background()))
			defer transport.Close()

			assert.NotContains(t, runner.StartArgs, "--await-initialize")
			assert.Contains(t, runner.StartArgs, "--plugin-dir=/plugins/lint")
		})
	}
}

// With nothing to keep off the command line there is no reason to impose
// --await-initialize's version floor, so an empty list stays on the argv path
// even when initialize delivery was asked for.
func TestSubprocessTransportPluginDeliveryInitializeNoPlugins(t *testing.T) {
	runner := NewMockSubprocessRunner()

	opts := &Options{PluginDelivery: PluginDeliveryInitialize}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	require.NoError(t, transport.Connect(context.Background()))
	defer transport.Close()

	assert.NotContains(t, runner.StartArgs, "--await-initialize")
}

func TestSubprocessTransportPluginDeliveryRejectsInvalid(t *testing.T) {
	runner := NewMockSubprocessRunner()

	opts := &Options{
		PluginDelivery: PluginDelivery("stdin"),
		Plugins: []PluginConfig{
			{Type: PluginTypeLocal, Path: "/plugins/lint"},
		},
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)

	err := transport.Connect(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid plugin delivery")
	assert.False(t, runner.started)
}

func TestSubprocessTransportPermissionPrompts(t *testing.T) {
	tests := []struct {
		name     string
		prompts  PermissionPrompts
		expected []string
		absent   bool
	}{
		{
			name:     "none",
			prompts:  PermissionPromptsNone,
			expected: []string{"--permission-prompts=none"},
		},
		{
			name:     "host",
			prompts:  PermissionPromptsHost,
			expected: []string{"--permission-prompts=host"},
		},
		{
			// Host is the CLI's own default, so an unset option must not
			// start pinning it.
			name:    "unset omits the flag",
			prompts: "",
			absent:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runner := NewMockSubprocessRunner()

			transport := NewSubprocessTransportWithRunner(runner, &Options{
				PermissionPrompts: tc.prompts,
			})

			require.NoError(t, transport.Connect(context.Background()))
			defer transport.Close()

			if tc.absent {
				assertArgAbsent(t, runner.StartArgs, "--permission-prompts")
				return
			}
			assert.Subset(t, runner.StartArgs, tc.expected)
		})
	}
}

// "none" is precisely what tells the CLI to stop short of the prompt tool, so
// it must still be sent when a callback is registered. Dropping it would leave
// the callback wired up and the session waiting on an answer nobody will give.
func TestSubprocessTransportPermissionPromptsNoneWithCallback(t *testing.T) {
	runner := NewMockSubprocessRunner()

	transport := NewSubprocessTransportWithRunner(runner, &Options{
		PermissionPrompts: PermissionPromptsNone,
		CanUseTool: func(
			ctx context.Context, req ToolPermissionRequest,
		) PermissionResult {
			return PermissionAllow{}
		},
	})

	require.NoError(t, transport.Connect(context.Background()))
	defer transport.Close()

	assert.Subset(t, runner.StartArgs,
		[]string{"--permission-prompts=none", "--permission-prompt-tool=stdio"})
}

func TestSubprocessTransportPermissionPromptsRejectsInvalid(t *testing.T) {
	runner := NewMockSubprocessRunner()

	transport := NewSubprocessTransportWithRunner(runner, &Options{
		PermissionPrompts: PermissionPrompts("sometimes"),
	})

	err := transport.Connect(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid permission prompts")
	assert.False(t, runner.started)
}

// TestSubprocessTransportProjectConfigRoot pins the argv form of
// --project-config-root. The TS SDK emits it as a single "="-joined element
// rather than a flag/value pair (sdk.mjs: `--project-config-root=${t}`), and
// splitting it into two would be a silently different command line.
func TestSubprocessTransportProjectConfigRoot(t *testing.T) {
	t.Run("joined with =", func(t *testing.T) {
		runner := NewMockSubprocessRunner()
		opts := &Options{ProjectConfigRoot: "/src/trusted-checkout"}

		transport := NewSubprocessTransportWithRunner(runner, opts)
		require.NoError(t, transport.Connect(context.Background()))
		defer transport.Close()

		assert.Contains(t, runner.StartArgs,
			"--project-config-root=/src/trusted-checkout")

		// The pair form must not appear: a CLI reading it that way would
		// take the path as a positional argument.
		assert.NotContains(t, runner.StartArgs, "--project-config-root")
	})

	// A path with a space still travels as one argv element, so no quoting
	// or splitting is needed at this layer.
	t.Run("path with a space stays one element", func(t *testing.T) {
		runner := NewMockSubprocessRunner()
		opts := &Options{ProjectConfigRoot: "/src/my checkout"}

		transport := NewSubprocessTransportWithRunner(runner, opts)
		require.NoError(t, transport.Connect(context.Background()))
		defer transport.Close()

		assert.Contains(t, runner.StartArgs, "--project-config-root=/src/my checkout")
	})

	t.Run("omitted when unset", func(t *testing.T) {
		runner := NewMockSubprocessRunner()
		opts := &Options{}

		transport := NewSubprocessTransportWithRunner(runner, opts)
		require.NoError(t, transport.Connect(context.Background()))
		defer transport.Close()

		for _, arg := range runner.StartArgs {
			assert.NotContains(t, arg, "--project-config-root",
				"unset ProjectConfigRoot must emit no flag, got %v",
				runner.StartArgs)
		}
	})

	// It is independent of --add-dir: a worktree session typically sets both,
	// and they must not collapse into each other.
	t.Run("coexists with --add-dir", func(t *testing.T) {
		runner := NewMockSubprocessRunner()
		opts := &Options{
			ProjectConfigRoot:     "/src/trusted-checkout",
			AdditionalDirectories: []string{"/tmp"},
		}

		transport := NewSubprocessTransportWithRunner(runner, opts)
		require.NoError(t, transport.Connect(context.Background()))
		defer transport.Close()

		assert.Contains(t, runner.StartArgs,
			"--project-config-root=/src/trusted-checkout")
		assert.Contains(t, runner.StartArgs, "--add-dir=/tmp")
	})
}

// TestSubprocessTransportToolFlags checks that tool restrictions and
// setting sources reach the CLI. Before these were wired, WithAllowedTools,
// WithDisallowedTools, WithTools, and WithSettingSources were stored on
// Options and silently dropped.
func TestSubprocessTransportToolFlags(t *testing.T) {
	tests := []struct {
		name   string
		opts   []Option
		want   map[string]string
		absent []string
	}{
		{
			name:   "unset",
			absent: []string{"--tools", "--allowedTools", "--disallowedTools", "--setting-sources"},
		},
		{
			name: "allowed and disallowed",
			opts: []Option{
				WithAllowedTools([]string{"mcp__s__a", "mcp__s__b"}),
				WithDisallowedTools([]string{"Bash", "WebFetch"}),
			},
			want: map[string]string{
				"--allowedTools":    "mcp__s__a,mcp__s__b",
				"--disallowedTools": "Bash,WebFetch",
			},
		},
		{
			name: "no built-in tools",
			opts: []Option{WithTools(&ToolsConfig{Tools: []string{}})},
			want: map[string]string{"--tools": ""},
		},
		{
			name: "explicit built-ins",
			opts: []Option{WithTools(&ToolsConfig{Tools: []string{"Read", "Grep"}})},
			want: map[string]string{"--tools": "Read,Grep"},
		},
		{
			name: "preset",
			opts: []Option{WithTools(&ToolsConfig{Type: "preset", Preset: "claude_code"})},
			want: map[string]string{"--tools": "default"},
		},
		{
			name: "no setting sources",
			opts: []Option{WithSettingSources([]SettingSource{})},
			want: map[string]string{"--setting-sources": ""},
		},
		{
			name: "explicit setting sources",
			opts: []Option{WithSettingSources([]SettingSource{SettingSourceUser, SettingSourceProject})},
			want: map[string]string{"--setting-sources": "user,project"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := NewMockSubprocessRunner()
			opts := NewOptions()
			for _, o := range tt.opts {
				o(opts)
			}

			transport := NewSubprocessTransportWithRunner(runner, opts)
			require.NoError(t, transport.Connect(context.Background()))
			defer transport.Close()

			for flag, value := range tt.want {
				assertArgValue(t, runner.StartArgs, flag, value)
			}
			for _, flag := range tt.absent {
				assertArgAbsent(t, runner.StartArgs, flag)
			}
		})
	}
}

// TestSubprocessTransportMCPServersDelivery checks the launch side of
// MCPServersDelivery: initialize replaces every --mcp-config flag with
// --await-initialize, so the servers' env and headers leave argv, while argv
// stays the default and --sdk-url forces it.
func TestSubprocessTransportMCPServersDelivery(t *testing.T) {
	servers := map[string]MCPServerConfig{
		"local": {Command: "foo", Env: map[string]string{"TOKEN": "secret"}},
		"remote": {
			Type:    "http",
			URL:     "https://mcp.example.invalid",
			Headers: map[string]string{"Authorization": "Bearer secret"},
		},
	}
	sdkURL := "wss://example.invalid/session"

	tests := []struct {
		name      string
		delivery  MCPServersDelivery
		servers   map[string]MCPServerConfig
		extraArgs map[string]*string
		wantArgv  bool
		wantAwait bool
	}{
		{name: "default", servers: servers, wantArgv: true},
		{name: "argv", delivery: MCPServersDeliveryArgv, servers: servers, wantArgv: true},
		{name: "initialize", delivery: MCPServersDeliveryInitialize, servers: servers, wantAwait: true},
		{name: "initialize without servers", delivery: MCPServersDeliveryInitialize},
		{
			name:      "initialize under sdk-url",
			delivery:  MCPServersDeliveryInitialize,
			servers:   servers,
			extraArgs: map[string]*string{"sdk-url": &sdkURL},
			wantArgv:  true,
		},
		{
			name:      "initialize under sdk-url= key",
			delivery:  MCPServersDeliveryInitialize,
			servers:   servers,
			extraArgs: map[string]*string{"sdk-url=" + sdkURL: nil},
			wantArgv:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := NewMockSubprocessRunner()
			opts := &Options{
				MCPServers:         tt.servers,
				MCPServersDelivery: tt.delivery,
				ExtraArgs:          tt.extraArgs,
			}

			transport := NewSubprocessTransportWithRunner(runner, opts)
			require.NoError(t, transport.Connect(context.Background()))
			defer transport.Close()

			joined := strings.Join(runner.StartArgs, " ")
			assert.Equal(t, tt.wantArgv, strings.Contains(joined, "--mcp-config"),
				"args: %v", runner.StartArgs)
			assert.Equal(t, tt.wantArgv, strings.Contains(joined, "secret"),
				"args: %v", runner.StartArgs)
			assert.Equal(t, tt.wantAwait,
				slices.Contains(runner.StartArgs, "--await-initialize"),
				"args: %v", runner.StartArgs)
		})
	}
}

// Plugins, MCP servers and settings can all ride the initialize request; the launch
// must still carry --await-initialize exactly once.
func TestSubprocessTransportMCPServersAndPluginsInitialize(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := &Options{
		PluginDelivery:     PluginDeliveryInitialize,
		Plugins:            []PluginConfig{{Type: PluginTypeLocal, Path: "/plugins/lint"}},
		MCPServersDelivery: MCPServersDeliveryInitialize,
		MCPServers:         map[string]MCPServerConfig{"local": {Command: "foo"}},
		SettingsDelivery:   SettingsDeliveryInitialize,
		Settings:           &Settings{Model: "claude-opus-5-5"},
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)
	require.NoError(t, transport.Connect(context.Background()))
	defer transport.Close()

	assert.Contains(t, runner.StartArgs, "--initialize-fields=settings")
	count := 0
	for _, arg := range runner.StartArgs {
		if arg == "--await-initialize" {
			count++
		}
	}
	assert.Equal(t, 1, count, "args: %v", runner.StartArgs)
}

// TestSubprocessTransportSettingsDelivery checks which launch flags each
// settings delivery produces: initialize must keep the settings (and their
// env credentials) off argv entirely.
func TestSubprocessTransportSettingsDelivery(t *testing.T) {
	settings := &Settings{Env: map[string]string{"API_TOKEN": "secret"}}
	sdkURL := "wss://example.invalid/session"

	tests := []struct {
		name         string
		delivery     SettingsDelivery
		settings     *Settings
		settingsPath string
		extraArgs    map[string]*string
		wantArgv     bool
		wantFields   bool
	}{
		{name: "default", settings: settings, wantArgv: true},
		{name: "argv", delivery: SettingsDeliveryArgv, settings: settings, wantArgv: true},
		{name: "initialize", delivery: SettingsDeliveryInitialize, settings: settings, wantFields: true},
		{name: "initialize without settings", delivery: SettingsDeliveryInitialize},
		{
			name:         "initialize with a settings file",
			delivery:     SettingsDeliveryInitialize,
			settingsPath: "/tmp/settings.json",
			wantArgv:     true,
		},
		{
			name:      "initialize under sdk-url",
			delivery:  SettingsDeliveryInitialize,
			settings:  settings,
			extraArgs: map[string]*string{"sdk-url": &sdkURL},
			wantArgv:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := NewMockSubprocessRunner()
			opts := &Options{
				Settings:         tt.settings,
				SettingsPath:     tt.settingsPath,
				SettingsDelivery: tt.delivery,
				ExtraArgs:        tt.extraArgs,
			}

			transport := NewSubprocessTransportWithRunner(runner, opts)
			require.NoError(t, transport.Connect(context.Background()))
			defer transport.Close()

			args := runner.StartArgs
			joined := strings.Join(args, " ")
			assert.Equal(t, tt.wantArgv, strings.Contains(joined, "--settings"),
				"args: %v", args)
			assert.False(t, tt.wantFields && strings.Contains(joined, "secret"),
				"args: %v", args)
			assert.Equal(t, tt.wantFields,
				slices.Contains(args, "--initialize-fields=settings"),
				"args: %v", args)
			assert.Equal(t, tt.wantFields,
				slices.Contains(args, "--await-initialize"), "args: %v", args)
		})
	}
}

func TestSubprocessTransportSettingsDeliveryRejectsInvalid(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := &Options{
		SettingsDelivery: SettingsDelivery("stdin"),
		Settings:         &Settings{},
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)
	err := transport.Connect(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid settings delivery")
}

func TestSubprocessTransportMCPServersDeliveryRejectsInvalid(t *testing.T) {
	runner := NewMockSubprocessRunner()
	opts := &Options{
		MCPServersDelivery: MCPServersDelivery("stdin"),
		MCPServers:         map[string]MCPServerConfig{"local": {Command: "foo"}},
	}

	transport := NewSubprocessTransportWithRunner(runner, opts)
	err := transport.Connect(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid MCP servers delivery")
}
