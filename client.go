package claudeagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"sync"
	"time"
)

// ErrNotInitialized indicates stream metadata was requested before SDK init.
var ErrNotInitialized = errors.New("sdk not initialized")

// Client is the high-level API for interacting with Claude Code CLI.
//
// Client manages the subprocess transport, control protocol, and provides
// ergonomic methods for querying and streaming interactions. It uses Go 1.23+
// iter.Seq for streaming message iteration.
type Client struct {
	options   Options
	transport Transport
	protocol  *Protocol
	skills    []Skill
	mu        sync.Mutex
	connected bool

	// Message routing.
	msgCh     chan Message
	msgCtx    context.Context
	msgCancel context.CancelFunc
}

// NewClient creates a new Claude agent client with the given options.
//
// The client is not connected until Connect() is called. Options are validated
// and merged with defaults.
//
// Example:
//
//	client, err := claudeagent.NewClient(
//	    claudeagent.WithSystemPrompt("You are a helpful assistant"),
//	    claudeagent.WithModel("claude-sonnet-4-5-20250929"),
//	)
func NewClient(opts ...Option) (*Client, error) {
	// Start with defaults
	options := DefaultOptions()

	// Apply options
	for _, opt := range opts {
		opt(&options)
	}

	// Validate configuration
	if err := validateOptions(&options); err != nil {
		return nil, err
	}

	client := &Client{
		options: options,
	}

	// Load Skills if enabled
	if options.SkillsConfig.EnableSkills {
		loader := NewSkillLoader(
			options.SkillsConfig.UserSkillsDir,
			options.SkillsConfig.ProjectSkillsDir,
		)
		skills, err := loader.Load()
		if err != nil {
			// Log warning but continue (Skills loading is not critical)
			// In production, use structured logging here
			_ = err
		}
		client.skills = skills
	}

	return client, nil
}

// Connect establishes connection to the Claude CLI subprocess.
//
// This spawns the CLI process and sets up communication pipes.
// Connect must be called before Query or Stream.
func (c *Client) Connect(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.connected {
		return nil // Already connected
	}

	var transport Transport
	if c.options.Transport != nil {
		transport = c.options.Transport
	} else {
		subprocess, err := NewSubprocessTransport(&c.options)
		if err != nil {
			return err
		}

		// Wire stderr callback to transport if configured. The Options.Stderr
		// callback receives each line as a string, while the transport expects
		// an io.Writer. The adapter bridges the two interfaces.
		if c.options.Stderr != nil {
			subprocess.SetStderrLogger(&stderrCallbackWriter{
				callback: c.options.Stderr,
			})
		}
		transport = subprocess
	}

	// Connect transport.
	if err := transport.Connect(ctx); err != nil {
		return err
	}
	c.transport = transport

	// Create protocol handler.
	c.protocol = NewProtocol(transport, &c.options)

	// Create message channel for routing.
	c.msgCh = make(chan Message, 64)
	c.msgCtx, c.msgCancel = context.WithCancel(context.Background())

	// Start message pump that routes all messages.
	go c.messagePump()

	// Small delay to ensure message pump is ready to receive.
	time.Sleep(50 * time.Millisecond)

	// Initialize the SDK control protocol.
	if err := c.protocol.Initialize(ctx); err != nil {
		c.msgCancel()
		transport.Close()
		return fmt.Errorf("failed to initialize: %w", err)
	}

	c.connected = true
	return nil
}

// messagePump reads from transport and routes messages.
func (c *Client) messagePump() {
	defer close(c.msgCh)
	for msg, err := range c.transport.ReadMessages(c.msgCtx) {
		if err != nil {
			continue
		}
		// Route control messages to protocol handler.
		if isControlMessage(msg) {
			_ = c.protocol.HandleControlMessage(c.msgCtx, msg)
			continue
		}
		// Send non-control messages to consumer channel.
		select {
		case c.msgCh <- msg:
		case <-c.msgCtx.Done():
			return
		}
	}
}

// Query performs a one-shot query and returns an iterator over response messages.
//
// The iterator yields messages as they arrive from Claude, including:
// - AssistantMessage: Text responses and tool requests
// - QuestionMessage: Questions from Claude (call Respond() to answer)
// - TodoUpdateMessage: Task tracking updates
// - SubagentResultMessage: Subagent outcomes
// - ResultMessage: Final completion status
//
// When Claude invokes the AskUserQuestion tool:
// - If WithAskUserQuestionHandler is configured, questions are handled automatically
// - Otherwise, a QuestionMessage is yielded. Call its Respond() method to answer.
//
// The iterator stops when the result message is received or the context is canceled.
//
// Example:
//
//	for msg := range client.Query(ctx, "Help me configure the project") {
//	    switch m := msg.(type) {
//	    case QuestionMessage:
//	        fmt.Println("Claude asks:", m.Questions[0].Question)
//	        m.Respond(m.Answer(0, "Yes"))
//	    case AssistantMessage:
//	        fmt.Println(m.ContentText())
//	    case ResultMessage:
//	        fmt.Printf("Done: %s\n", m.Status)
//	    }
//	}
func (c *Client) Query(ctx context.Context, prompt string) iter.Seq[Message] {
	return func(yield func(Message) bool) {
		// Ensure connected.
		if !c.connected {
			if err := c.Connect(ctx); err != nil {
				return
			}
		}

		// Send user message in TypeScript SDK format.
		userMsg := UserMessage{
			Type:      "user",
			SessionID: c.options.SessionOptions.SessionID,
			Message: APIUserMessage{
				Role: "user",
				Content: []UserContentBlock{
					{Type: "text", Text: prompt},
				},
			},
			ParentToolUseID: nil,
		}

		if err := c.protocol.SendMessage(ctx, userMsg); err != nil {
			return
		}

		// Read messages from channel until result.
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-c.msgCh:
				if !ok {
					return // Channel closed.
				}

				// Check for AskUserQuestion tool calls.
				if c.options.AskUserQuestionHandler != nil {
					// Handler configured - use callback API.
					if handled := c.handleAskUserQuestion(ctx, msg); handled {
						continue
					}
				} else {
					// No handler - yield QuestionMessage if present.
					if questionMsg := c.extractQuestionMessage(ctx, msg); questionMsg != nil {
						if !yield(*questionMsg) {
							return
						}
						continue
					}
				}

				// Yield message to consumer.
				if !yield(msg) {
					return
				}

				// Stop on result message.
				if _, ok := msg.(ResultMessage); ok {
					return
				}
			}
		}
	}
}

// extractQuestionMessage checks if the message contains an AskUserQuestion tool call
// and returns a QuestionMessage if found. Returns nil if no question is present.
//
// The responder uses context.Background() to ensure the answer can be sent even if
// the original query context has been canceled. This allows users to respond to
// questions asynchronously without worrying about context lifecycle.
func (c *Client) extractQuestionMessage(_ context.Context, msg Message) *QuestionMessage {
	assistant, ok := msg.(AssistantMessage)
	if !ok {
		return nil
	}

	for _, block := range assistant.Message.Content {
		if block.Type == "tool_use" && block.Name == "AskUserQuestion" {
			// Parse the question input.
			var input AskUserQuestionInput
			if err := json.Unmarshal(block.Input, &input); err != nil {
				continue
			}

			// Capture for closure.
			toolUseID := block.ID

			// Create QuestionMessage with embedded QuestionSet.
			// Use context.Background() for responder to allow async responses
			// even after the original query context is canceled.
			return &QuestionMessage{
				QuestionSet: QuestionSet{
					ToolUseID:       toolUseID,
					Questions:       input.Questions,
					SessionID:       c.options.SessionOptions.SessionID,
					ParentToolUseID: assistant.ParentToolUseID,
				},
				responder: func(answers Answers) error {
					return c.sendToolResult(context.Background(), toolUseID, answers)
				},
			}
		}
	}

	return nil
}

// handleAskUserQuestion checks if the message contains an AskUserQuestion tool call
// and handles it using the configured handler. Returns true if the message was handled.
func (c *Client) handleAskUserQuestion(ctx context.Context, msg Message) bool {
	assistant, ok := msg.(AssistantMessage)
	if !ok {
		return false
	}

	for _, block := range assistant.Message.Content {
		if block.Type == "tool_use" && block.Name == "AskUserQuestion" {
			// Parse the question input.
			var input AskUserQuestionInput
			if err := json.Unmarshal(block.Input, &input); err != nil {
				continue
			}

			// Create QuestionSet.
			qs := QuestionSet{
				ToolUseID:       block.ID,
				Questions:       input.Questions,
				SessionID:       c.options.SessionOptions.SessionID,
				ParentToolUseID: assistant.ParentToolUseID,
			}

			// Call the handler.
			answers, err := c.options.AskUserQuestionHandler(ctx, qs)
			if err != nil {
				// Send error back to Claude so conversation doesn't hang.
				// Ignore sendToolError result - we've already logged the original error.
				_ = c.sendToolError(ctx, block.ID, fmt.Sprintf("question handler error: %v", err))
				return true
			}

			// Send the tool result.
			if err := c.sendToolResult(ctx, block.ID, answers); err != nil {
				// Send error back to Claude so conversation doesn't hang.
				// Ignore sendToolError result - best effort notification.
				_ = c.sendToolError(ctx, block.ID, fmt.Sprintf("failed to send answer: %v", err))
				return true
			}

			return true
		}
	}

	return false
}

// Questions returns an iterator for interactive Q&A sessions.
//
// This method combines message streaming with question handling. When Claude
// invokes the AskUserQuestion tool, the iterator yields a QuestionSet and an
// AnswerFunc. Call the AnswerFunc with your answers to continue the conversation.
//
// The iterator yields (QuestionSet, AnswerFunc) pairs. Regular messages are
// processed internally but not yielded. Use Query() or Stream() if you need
// access to all messages.
//
// Example:
//
//	for qs, answer := range client.Questions(ctx, "Help me configure the project") {
//	    fmt.Printf("Claude asks: %s\n", qs.Questions[0].Question)
//
//	    // Use helper methods to construct answers
//	    if err := answer(qs.Answer(0, "Yes")); err != nil {
//	        log.Fatal(err)
//	    }
//	}
func (c *Client) Questions(ctx context.Context, prompt string) iter.Seq2[QuestionSet, AnswerFunc] {
	return func(yield func(QuestionSet, AnswerFunc) bool) {
		// Ensure connected.
		if !c.connected {
			if err := c.Connect(ctx); err != nil {
				return
			}
		}

		// Send user message.
		userMsg := UserMessage{
			Type:      "user",
			SessionID: c.options.SessionOptions.SessionID,
			Message: APIUserMessage{
				Role: "user",
				Content: []UserContentBlock{
					{Type: "text", Text: prompt},
				},
			},
			ParentToolUseID: nil,
		}

		if err := c.protocol.SendMessage(ctx, userMsg); err != nil {
			return
		}

		// Read messages from channel until result.
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-c.msgCh:
				if !ok {
					return // Channel closed.
				}

				// Check for AskUserQuestion tool calls in assistant messages.
				if assistant, ok := msg.(AssistantMessage); ok {
					for _, block := range assistant.Message.Content {
						if block.Type == "tool_use" && block.Name == "AskUserQuestion" {
							// Parse the question input.
							var input AskUserQuestionInput
							if err := json.Unmarshal(block.Input, &input); err != nil {
								continue
							}

							// Create QuestionSet.
							qs := QuestionSet{
								ToolUseID:       block.ID,
								Questions:       input.Questions,
								SessionID:       c.options.SessionOptions.SessionID,
								ParentToolUseID: assistant.ParentToolUseID,
							}

							// Create answer function that sends tool result.
							toolUseID := block.ID
							answerFunc := func(answers Answers) error {
								return c.sendToolResult(ctx, toolUseID, answers)
							}

							// Yield to consumer.
							if !yield(qs, answerFunc) {
								return
							}
						}
					}
				}

				// Stop on result message.
				if _, ok := msg.(ResultMessage); ok {
					return
				}
			}
		}
	}
}

// sendToolResult sends a tool result back to Claude.
func (c *Client) sendToolResult(ctx context.Context, toolUseID string, answers Answers) error {
	// Format answers in the expected structure.
	result := map[string]interface{}{
		"answers": answers,
	}
	resultJSON, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("failed to marshal answers: %w", err)
	}

	// Send as a user message with tool result.
	msg := UserMessage{
		Type:            "user",
		SessionID:       c.options.SessionOptions.SessionID,
		ParentToolUseID: &toolUseID,
		ToolUseResult:   json.RawMessage(resultJSON),
		Message: APIUserMessage{
			Role: "user",
			Content: []UserContentBlock{
				{Type: "tool_result", Text: string(resultJSON)},
			},
		},
	}

	return c.protocol.SendMessage(ctx, msg)
}

// sendToolError sends an error result back to Claude for a tool use.
// This prevents the conversation from hanging when question handling fails.
func (c *Client) sendToolError(ctx context.Context, toolUseID string, errMsg string) error {
	// Format error in the expected structure.
	result := map[string]interface{}{
		"error": errMsg,
	}
	resultJSON, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("failed to marshal error: %w", err)
	}

	// Send as a user message with tool result indicating error.
	msg := UserMessage{
		Type:            "user",
		SessionID:       c.options.SessionOptions.SessionID,
		ParentToolUseID: &toolUseID,
		ToolUseResult:   json.RawMessage(resultJSON),
		Message: APIUserMessage{
			Role: "user",
			Content: []UserContentBlock{
				{Type: "tool_result", Text: string(resultJSON)},
			},
		},
	}

	return c.protocol.SendMessage(ctx, msg)
}

// Stream returns a bidirectional stream for interactive conversations.
//
// Streams allow multiple rounds of user prompts and assistant responses
// within a single session. Use Send() to submit prompts and range over
// Messages() to receive responses.
//
// Example:
//
//	stream, err := client.Stream(ctx)
//	defer stream.Close()
//
//	stream.Send(ctx, "What's the weather?")
//	for msg := range stream.Messages() {
//	    // Process messages
//	}
func (c *Client) Stream(ctx context.Context) (*Stream, error) {
	// Ensure connected
	if !c.connected {
		if err := c.Connect(ctx); err != nil {
			return nil, err
		}
	}

	return &Stream{
		client:    c,
		ctx:       ctx,
		sessionID: c.options.SessionOptions.SessionID,
		sendCh:    make(chan UserMessage, 4),
		closeCh:   make(chan struct{}),
	}, nil
}

// Close terminates the Claude CLI subprocess and cleans up resources.
//
// Close should be called when the client is no longer needed. After Close,
// the client cannot be used again.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.connected {
		return nil
	}

	c.connected = false

	// Cancel message pump.
	if c.msgCancel != nil {
		c.msgCancel()
	}

	if c.transport != nil {
		return c.transport.Close()
	}

	return nil
}

// ListSkills returns all loaded Skills (user + project).
//
// Skills are loaded during client creation based on SkillsConfig.
// The returned slice is a copy, safe for concurrent access.
func (c *Client) ListSkills() []Skill {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Return a copy to avoid external mutation
	result := make([]Skill, len(c.skills))
	copy(result, c.skills)
	return result
}

// GetSkill retrieves a Skill by name.
//
// Returns ErrSkillNotFound if the Skill does not exist.
func (c *Client) GetSkill(name string) (*Skill, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for i := range c.skills {
		if c.skills[i].Name == name {
			// Return a copy to avoid external mutation
			skill := c.skills[i]
			return &skill, nil
		}
	}

	return nil, &ErrSkillNotFound{Name: name}
}

// ReloadSkills rescans filesystem and reloads all Skills.
//
// This is useful for picking up new Skills or changes to existing Skills
// without restarting the client. Returns ErrSkillsDisabled if Skills are
// disabled in configuration.
//
// This reloads the SDK's local Skill cache only. To ask the running CLI
// subprocess to refresh its skill commands, use Stream.ReloadSkills.
func (c *Client) ReloadSkills() error {
	if !c.options.SkillsConfig.EnableSkills {
		return &ErrSkillsDisabled{}
	}

	loader := NewSkillLoader(
		c.options.SkillsConfig.UserSkillsDir,
		c.options.SkillsConfig.ProjectSkillsDir,
	)

	skills, err := loader.Load()
	if err != nil {
		return fmt.Errorf("failed to reload Skills: %w", err)
	}

	c.mu.Lock()
	c.skills = skills
	c.mu.Unlock()

	return nil
}

// ValidateSkill validates a Skill at the given path without loading it.
//
// This is useful for checking Skill validity before adding it to a Skills
// directory. The path should point to a SKILL.md file.
func (c *Client) ValidateSkill(path string) error {
	loader := NewSkillLoader("", "")
	return loader.ValidateSKILLMd(path)
}

// TaskManager returns a TaskManager for the configured task list.
//
// If TaskListID is not set, an empty string is used as the list ID.
// If TaskStore is configured, that store is used; otherwise a new
// FileTaskStore is created.
//
// The returned TaskManager can be used to create, update, and query
// tasks that are shared with the Claude CLI subprocess.
//
// Example:
//
//	client, _ := claudeagent.NewClient(
//	    claudeagent.WithTaskListID("my-project"),
//	)
//	tm, _ := client.TaskManager()
//	task, _ := tm.Create(ctx, "Build auth", "Implement OAuth2")
func (c *Client) TaskManager() (*TaskManager, error) {
	if c.options.TaskStore != nil {
		return NewTaskManagerWithStore(c.options.TaskListID, c.options.TaskStore), nil
	}
	return NewTaskManager(c.options.TaskListID)
}

// Stream represents a bidirectional conversation stream.
//
// Streams maintain session state and allow multiple rounds of interaction.
// They must be closed when done to free resources.
type Stream struct {
	client    *Client
	ctx       context.Context
	sessionID string
	sendCh    chan UserMessage
	closeCh   chan struct{}
	closeOnce sync.Once
}

// Send submits a user message to the stream.
//
// Messages are queued and sent asynchronously. The response will appear
// in the Messages() iterator.
func (s *Stream) Send(ctx context.Context, prompt string) error {
	return s.SendMessage(ctx, UserMessage{
		Message: APIUserMessage{
			Content: []UserContentBlock{{Type: "text", Text: prompt}},
		},
	})
}

// SendMessage submits a fully formed user message to the stream, the Go
// analog of handing an SDKUserMessage to the TS SDK's streamInput. Use it
// for the fields Send can't express: PastedContent, InlinePastes, a
// per-message ClientComposed, a client UUID, or a Priority.
//
// Type, SessionID and Message.Role are filled in when left empty. Like Send,
// the message is queued and written asynchronously.
func (s *Stream) SendMessage(ctx context.Context, msg UserMessage) error {
	select {
	case <-s.closeCh:
		return &ErrTransportClosed{}
	case <-ctx.Done():
		return ctx.Err()
	case s.sendCh <- msg:
		return nil
	}
}

// Messages returns an iterator over response messages.
//
// The iterator yields all messages from the stream until Close() is called
// or the context is canceled.
//
// Example:
//
//	for msg := range stream.Messages() {
//	    switch m := msg.(type) {
//	    case *AssistantMessage:
//	        fmt.Println(m.ContentText())
//	    case *StreamEvent:
//	        if m.Event == "delta" {
//	            fmt.Print(m.Delta)
//	        }
//	    }
//	}
func (s *Stream) Messages() iter.Seq[Message] {
	return func(yield func(Message) bool) {
		// Start send handler.
		go s.handleSends()

		// Read from the shared message channel.
		for {
			select {
			case <-s.closeCh:
				return
			case <-s.ctx.Done():
				return
			case msg, ok := <-s.client.msgCh:
				if !ok {
					return // Channel closed.
				}

				// Yield message to consumer.
				if !yield(msg) {
					return
				}
			}
		}
	}
}

// handleSends processes queued user messages.
func (s *Stream) handleSends() {
	for {
		select {
		case <-s.closeCh:
			return
		case <-s.ctx.Done():
			return
		case userMsg := <-s.sendCh:
			if userMsg.Type == "" {
				userMsg.Type = "user"
			}
			if userMsg.SessionID == "" {
				userMsg.SessionID = s.sessionID
			}
			if userMsg.Message.Role == "" {
				userMsg.Message.Role = "user"
			}

			if err := s.client.protocol.SendMessage(s.ctx, userMsg); err != nil {
				// Log error but continue.
				continue
			}
		}
	}
}

// Interrupt sends an interrupt signal to stop the current generation.
// It blocks until the CLI acknowledges the request or returns an error.
//
// Use InterruptWithReceipt instead when you need the interrupt receipt (the
// uuids of async user messages that survive the interrupt); this method
// discards it.
func (s *Stream) Interrupt(ctx context.Context) error {
	_, err := s.InterruptWithReceipt(ctx)
	return err
}

// InterruptReceipt is the receipt returned by an interrupt on CLIs advertising
// the "interrupt_receipt_v1" capability (see SystemMessage.Capabilities).
type InterruptReceipt struct {
	// StillQueued holds the uuids of async user messages that survive this
	// interrupt: queued commands, any batch already dequeued for the
	// imminent turn but not yet reachable by the abort, and (as of v0.3.319)
	// any user message the CLI has read but not yet queued, held behind a
	// model change check or start-up work. They will run unless cancelled
	// first. A held one is not cancellable yet: CancelAsyncMessage answers
	// false for it but plants a mark the queue honors once it lands
	// (sdk.d.ts v0.3.319 L4896). Empty on older CLIs, which do not report a receipt.
	// Always empty when the interrupt requested cancel_queued (see
	// InterruptCancelQueued) — the survivors move to Cancelled instead.
	StillQueued []string `json:"still_queued"`
	// Cancelled is populated only when the interrupt set cancel_queued:true
	// (InterruptCancelQueued) on a CLI advertising "interrupt_cancel_queued_v1":
	// the uuids of main-thread commands cancelled by this interrupt — every
	// survivor that would otherwise have appeared in StillQueued. Each emitted a
	// terminal "cancelled" lifecycle and none will run. Absent on a plain
	// interrupt and on older CLIs. When one of them was the re-run of an
	// interrupted turn that also answered for other client messages, those
	// messages' uuids are listed after the commands. They were never queued
	// and never in StillQueued (sdk.d.ts v0.3.310 L4843).
	Cancelled []string `json:"cancelled,omitempty"`
}

// InterruptWithReceipt sends an interrupt and returns its receipt. It blocks
// until the CLI acknowledges the request or returns an error.
//
// On CLIs advertising the "interrupt_receipt_v1" capability the receipt carries
// StillQueued — the uuids of async user messages that will still run unless
// cancelled first. Older CLIs report no receipt, so the receipt is non-nil with
// an empty StillQueued.
func (s *Stream) InterruptWithReceipt(ctx context.Context) (*InterruptReceipt, error) {
	return s.interrupt(ctx, false)
}

// InterruptCancelQueued sends an interrupt that also cancels every uuid-stamped
// main-thread command still queued or pending dispatch for the imminent turn,
// rather than leaving them to run after the abort. The cancelled uuids are
// returned in the receipt's Cancelled field and StillQueued is always empty.
//
// This is the "Stop means stop everything" behavior a remote UI's Stop button
// wants: one round-trip halts the running turn and drops the queue. It requires
// a CLI advertising the "interrupt_cancel_queued_v1" capability (see
// SystemMessage.Capabilities); older CLIs ignore the flag and behave like
// InterruptWithReceipt, leaving queued commands to run.
func (s *Stream) InterruptCancelQueued(ctx context.Context) (*InterruptReceipt, error) {
	return s.interrupt(ctx, true)
}

func (s *Stream) interrupt(ctx context.Context, cancelQueued bool) (*InterruptReceipt, error) {
	body := SDKControlRequestBody{Subtype: "interrupt"}
	if cancelQueued {
		body.CancelQueued = &cancelQueued
	}
	resp, err := s.sendSDKControlRequest(ctx, body)
	if err != nil {
		return nil, err
	}

	receipt := &InterruptReceipt{}
	if len(resp.Response.Response) > 0 {
		bytes, err := json.Marshal(resp.Response.Response)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(bytes, receipt); err != nil {
			return nil, err
		}
	}
	return receipt, nil
}

// SetPermissionMode dynamically changes the permission mode for this session.
// It blocks until the CLI acknowledges the request or returns an error. Use
// SetPermissionModeWithResult to learn the mode the CLI actually put in force.
func (s *Stream) SetPermissionMode(ctx context.Context, mode PermissionMode) error {
	_, err := s.SetPermissionModeWithResult(ctx, mode)
	return err
}

// SetPermissionModeResult is the CLI's answer to set_permission_mode
// (SDKControlSetPermissionModeResponse in sdk.d.ts v0.3.332 L5764).
type SetPermissionModeResult struct {
	// Mode is the permission mode now in effect, which is not always the one
	// asked for: record Mode, not the argument. It is empty when the answer
	// names no mode, or one outside the known PermissionMode values; the
	// argument is then only a best guess.
	Mode PermissionMode
}

// SetPermissionModeWithResult changes the permission mode for this session
// and returns the mode the CLI put in force. A refused mode comes back as an
// *ErrControlRequest (sdk.d.ts v0.3.332 L3240).
func (s *Stream) SetPermissionModeWithResult(
	ctx context.Context, mode PermissionMode,
) (SetPermissionModeResult, error) {
	resp, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "set_permission_mode",
		Mode:    string(mode),
	})
	if err != nil {
		return SetPermissionModeResult{}, err
	}

	got, _ := resp.Response.Response["mode"].(string)
	return SetPermissionModeResult{Mode: effectivePermissionMode(got)}, nil
}

// effectivePermissionMode maps a set_permission_mode answer onto a known
// PermissionMode the way the TS SDK does: some hosts name the default mode
// "manual", and anything else unrecognized yields "".
func effectivePermissionMode(mode string) PermissionMode {
	if mode == "manual" {
		return PermissionModeDefault
	}
	if m := PermissionMode(mode); m.known() {
		return m
	}
	return ""
}

// SetModel dynamically changes the model for this session.
// Pass empty string to reset to default.
// It blocks until the CLI acknowledges the request or returns an error.
func (s *Stream) SetModel(ctx context.Context, model string) error {
	_, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "set_model",
		Model:   model,
	})
	return err
}

// RenameSessionSource says who chose a session title.
type RenameSessionSource string

const (
	// RenameSessionSourceRemote is a rename made on claude.ai and relayed to
	// this process. It is the CLI's default when the field is omitted.
	RenameSessionSourceRemote RenameSessionSource = "remote"
	// RenameSessionSourceHost is a rename the user made in the hosting
	// application, such as an IDE. The CLI counts it as a user rename, which
	// is what an SDK host driving a title field wants.
	RenameSessionSourceHost RenameSessionSource = "host"
	// RenameSessionSourceModel is a title Claude chose through a tool of the
	// hosting application. Unlike RenameSessionSourceHost, the CLI does not
	// count it as a user rename (sdk.d.ts v0.3.346 L5876).
	RenameSessionSourceModel RenameSessionSource = "model"
)

// RenameSessionOption configures Stream.RenameSession.
type RenameSessionOption func(*renameSessionOptions)

type renameSessionOptions struct {
	source    RenameSessionSource
	sessionID string
}

// WithRenameSource sets who chose the title. Omitting it leaves the field off
// the wire, and the CLI then treats the rename as RenameSessionSourceRemote.
func WithRenameSource(source RenameSessionSource) RenameSessionOption {
	return func(o *renameSessionOptions) {
		o.source = source
	}
}

// WithRenameSessionID guards the rename against a session switch. Pass the
// session the title is meant for: if this process has since moved to another
// one, through /clear or an in-session resume, the CLI refuses the request
// rather than naming the new session.
//
// Worth using whenever the title was composed against a session the caller
// observed earlier, since the alternative failure is silent and lands a
// user-visible title on the wrong conversation.
func WithRenameSessionID(sessionID string) RenameSessionOption {
	return func(o *renameSessionOptions) {
		o.sessionID = sessionID
	}
}

// RenameSession sets the user-facing title for the current session.
//
// Only available in streaming input mode.
func (s *Stream) RenameSession(
	ctx context.Context, title string, opts ...RenameSessionOption,
) error {
	var cfg renameSessionOptions
	for _, opt := range opts {
		opt(&cfg)
	}

	_, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype:         "rename_session",
		Title:           title,
		SettingsSource:  string(cfg.source),
		RenameSessionID: cfg.sessionID,
	})
	return err
}

// McpPermissionOverrideMode is a per-MCP-server permission-mode override. The
// override is tighten-only: it applies only when the session mode would
// already auto-allow (bypassPermissions/auto), so it can never widen
// privilege.
type McpPermissionOverrideMode string

const (
	// McpPermissionOverrideModeDefault forces per-action permission prompts
	// for the server.
	McpPermissionOverrideModeDefault McpPermissionOverrideMode = "default"
	// McpPermissionOverrideModeAuto routes the server through the auto-mode
	// classifier.
	McpPermissionOverrideModeAuto McpPermissionOverrideMode = "auto"
)

// McpPermissionModeOverrideResult is the result of SetMcpPermissionModeOverride.
type McpPermissionModeOverrideResult struct {
	// Warning is set when serverName matched no currently known MCP server.
	// The override is stored regardless and applies once a server with that
	// exact name connects; the warning is informational (typo detection).
	Warning string
}

// mcpPermissionModeOverrideRequest is the wire envelope for
// set_mcp_permission_mode_override. It is sent instead of the shared
// SDKControlRequestBody because mode must serialize as an explicit JSON null
// (to clear the override), which the shared body's omitempty mode field cannot
// express.
type mcpPermissionModeOverrideRequest struct {
	Type      string                               `json:"type"`
	RequestID string                               `json:"request_id"`
	Request   mcpPermissionModeOverrideRequestBody `json:"request"`
}

type mcpPermissionModeOverrideRequestBody struct {
	Subtype    string                     `json:"subtype"`
	ServerName string                     `json:"serverName"`
	Mode       *McpPermissionOverrideMode `json:"mode"`
}

// MessageType implements Message so the envelope can be written to the transport.
func (m mcpPermissionModeOverrideRequest) MessageType() string { return "control_request" }

// SetMcpPermissionModeOverride pins (or, with a nil mode, clears) a
// per-MCP-server permission-mode override. Only McpPermissionOverrideModeDefault,
// McpPermissionOverrideModeAuto, or nil (clear) are accepted; the override is
// tighten-only and can never widen privilege. Only available in streaming
// input mode. It blocks until the CLI acknowledges the request or returns an
// error.
func (s *Stream) SetMcpPermissionModeOverride(
	ctx context.Context, serverName string, mode *McpPermissionOverrideMode,
) (McpPermissionModeOverrideResult, error) {
	requestID := s.client.protocol.nextRequestID()
	req := mcpPermissionModeOverrideRequest{
		Type:      "control_request",
		RequestID: requestID,
		Request: mcpPermissionModeOverrideRequestBody{
			Subtype:    "set_mcp_permission_mode_override",
			ServerName: serverName,
			Mode:       mode,
		},
	}
	resp, err := s.dispatchControlRequest(ctx, requestID, req.Request.Subtype, req)
	if err != nil {
		return McpPermissionModeOverrideResult{}, err
	}

	var result McpPermissionModeOverrideResult
	if w, ok := resp.Response.Response["warning"].(string); ok {
		result.Warning = w
	}
	return result, nil
}

// setMaxThinkingTokensOptions accumulates optional set_max_thinking_tokens
// parameters.
type setMaxThinkingTokensOptions struct {
	display *ThinkingDisplayOverride
}

// SetMaxThinkingTokensOption configures Stream.SetMaxThinkingTokens.
type SetMaxThinkingTokensOption func(*setMaxThinkingTokensOptions)

// WithThinkingDisplay sets the thinking display mode for the rest of the
// session. The supplied value replaces the current session display mode.
//
// This is the only path that accepts ThinkingDisplayHighlights; the
// spawn-time ThinkingConfig.Display does not. Note that highlights is honored
// by the API only for Anthropic-hosted Claude Code sessions. Where the session
// cannot send it, the request returns an error naming the cause and the
// display stays as it was; the token budget still applies. The causes are:
// experimental betas switched off, a Claude 3 model (except on Microsoft
// Foundry), the API having already rejected it once, or Amazon Bedrock
// (Mantle included), Google Vertex AI or a Claude apps gateway with a model
// released before Claude Opus 4.7 (sdk.d.ts v0.3.310 L5309). Older CLIs
// instead accepted the request and quietly fell back to
// ThinkingDisplayOmitted.
func WithThinkingDisplay(mode ThinkingDisplay) SetMaxThinkingTokensOption {
	return func(o *setMaxThinkingTokensOptions) {
		o.display = &ThinkingDisplayOverride{Mode: &mode}
	}
}

// WithThinkingDisplayAPIDefault clears the thinking display mode back to the
// API default for the rest of the session (wire null). Use this rather than
// omitting the option when the goal is to reset rather than keep the
// session-start display mode.
func WithThinkingDisplayAPIDefault() SetMaxThinkingTokensOption {
	return func(o *setMaxThinkingTokensOptions) {
		o.display = &ThinkingDisplayOverride{}
	}
}

// SetMaxThinkingTokens dynamically changes the max thinking tokens limit.
// Pass nil tokens to reset thinking to the session default: any mid-session
// override is cleared, back to the spawn-time budget if one was set.
//
// An optional WithThinkingDisplay / WithThinkingDisplayAPIDefault controls the
// thinking display mode for the rest of the session; when no display option is
// given the display mode from session start is kept. Note a session started
// with thinking disabled has no display mode, so re-enabling thinking without
// a display option yields the API's default display.
//
// It blocks until the CLI acknowledges the request or returns an error.
func (s *Stream) SetMaxThinkingTokens(ctx context.Context, tokens *int, opts ...SetMaxThinkingTokensOption) error {
	var cfg setMaxThinkingTokensOptions
	for _, opt := range opts {
		opt(&cfg)
	}
	_, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype:           "set_max_thinking_tokens",
		MaxThinkingTokens: &MaxThinkingTokensValue{Tokens: tokens},
		ThinkingDisplay:   cfg.display,
	})
	return err
}

// SetHasSubscribers tells the CLI whether anyone is watching the output the
// host reads from stdout and passes on: false for nobody, true for somebody,
// nil when the host does not know (counted as true).
//
// It only matters to a CLI started with CLAUDE_CODE_STREAM_EVENT_HOLD_MS,
// which holds content_block_delta and thinking_tokens lines to join them,
// and CLAUDE_CODE_STREAM_EVENT_NO_SUBSCRIBER_HOLD_MS, whose longer hold
// applies after false. No line is dropped. Each request also ends the hold
// that is running, so send one only when the answer changes. A new CLI
// process starts as watched. An older CLI answers with an unsupported
// subtype error, and a CLI driving a cloud-hosted session refuses it
// (sdk.d.ts v0.3.319 L5380).
func (s *Stream) SetHasSubscribers(ctx context.Context, hasSubscribers *bool) error {
	_, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype:        "set_has_subscribers",
		HasSubscribers: &HasSubscribersValue{Watched: hasSubscribers},
	})
	return err
}

type registerRepoRootOptions struct {
	reloadClaudeMD *bool
	reloadPlugins  *bool
	reloadSkills   *bool
}

// RegisterRepoRootOption configures Stream.RegisterRepoRoot.
type RegisterRepoRootOption func(*registerRepoRootOptions)

// WithReloadClaudeMD configures whether CLAUDE.md is reloaded after
// registering the repo root. Calling it without an argument enables reload.
func WithReloadClaudeMD(reload ...bool) RegisterRepoRootOption {
	return func(opts *registerRepoRootOptions) {
		value := true
		if len(reload) > 0 {
			value = reload[0]
		}
		opts.reloadClaudeMD = &value
	}
}

// WithReloadPlugins configures whether plugins are reloaded after registering
// the repo root. Calling it without an argument enables reload.
func WithReloadPlugins(reload ...bool) RegisterRepoRootOption {
	return func(opts *registerRepoRootOptions) {
		value := true
		if len(reload) > 0 {
			value = reload[0]
		}
		opts.reloadPlugins = &value
	}
}

// WithReloadSkills configures whether skills are reloaded after registering
// the repo root. Calling it without an argument enables reload.
func WithReloadSkills(reload ...bool) RegisterRepoRootOption {
	return func(opts *registerRepoRootOptions) {
		value := true
		if len(reload) > 0 {
			value = reload[0]
		}
		opts.reloadSkills = &value
	}
}

// RegisterRepoRoot adds a subdirectory of the session cwd as a working-directory
// root and optionally asks the CLI to reload repo-scoped resources.
//
// Use WithReloadClaudeMD, WithReloadPlugins, and WithReloadSkills to trigger
// the matching CLI-side reload as part of the same request. Only available
// in streaming input mode.
func (s *Stream) RegisterRepoRoot(
	ctx context.Context,
	directory string,
	opts ...RegisterRepoRootOption,
) error {
	var o registerRepoRootOptions
	for _, opt := range opts {
		opt(&o)
	}

	_, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype:        "register_repo_root",
		Directory:      directory,
		ReloadClaudeMD: o.reloadClaudeMD,
		ReloadPlugins:  o.reloadPlugins,
		ReloadSkills:   o.reloadSkills,
	})
	return err
}

// RewindFiles restores tracked files to their state at the specified user
// message checkpoint. EnableFileCheckpointing must be true when the session is
// started for the CLI to have checkpoint data.
func (s *Stream) RewindFiles(
	ctx context.Context,
	userMessageID string,
	opts *RewindFilesOptions,
) (*RewindFilesResult, error) {
	body := SDKControlRequestBody{
		Subtype:       "rewind_files",
		UserMessageID: userMessageID,
	}
	if opts != nil && opts.DryRun {
		body.DryRun = &opts.DryRun
	}
	resp, err := s.sendSDKControlRequest(ctx, body)
	if err != nil {
		return nil, err
	}
	bytes, err := json.Marshal(resp.Response.Response)
	if err != nil {
		return nil, fmt.Errorf("rewind_files: marshal: %w", err)
	}
	var out RewindFilesResult
	if err := json.Unmarshal(bytes, &out); err != nil {
		return nil, fmt.Errorf("rewind_files: unmarshal: %w", err)
	}
	return &out, nil
}

// SeedReadState seeds the CLI read-file cache with a path and mtime observed
// by the caller. The CLI uses the mtime to avoid seeding stale reads.
func (s *Stream) SeedReadState(ctx context.Context, path string, mtime int64) error {
	_, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "seed_read_state",
		Path:    path,
		MTime:   &mtime,
	})
	return err
}

// ReadFile reads a file from the session filesystem using CLI read permissions.
// Use ReadFileOptions.Encoding="base64" when reading binary content.
// Unlike the TypeScript SDK, CLI errors are returned to the caller instead of
// being swallowed as a nil response.
func (s *Stream) ReadFile(
	ctx context.Context,
	path string,
	opts *ReadFileOptions,
) (*SDKControlReadFileResponse, error) {
	body := SDKControlRequestBody{
		Subtype: "read_file",
		Path:    path,
	}
	if opts != nil {
		if opts.MaxBytes > 0 {
			body.MaxBytes = &opts.MaxBytes
		}
		if opts.Encoding != "" {
			body.Encoding = opts.Encoding
		}
	}
	resp, err := s.sendSDKControlRequest(ctx, body)
	if err != nil {
		return nil, err
	}
	bytes, err := json.Marshal(resp.Response.Response)
	if err != nil {
		return nil, fmt.Errorf("read_file: marshal: %w", err)
	}
	var out SDKControlReadFileResponse
	if err := json.Unmarshal(bytes, &out); err != nil {
		return nil, fmt.Errorf("read_file: unmarshal: %w", err)
	}
	return &out, nil
}

// ReloadPluginsOptions configures Stream.ReloadPlugins.
type ReloadPluginsOptions struct {
	// HoldOnCacheImpact asks the CLI to run the same check the interactive
	// /reload-plugins makes before it asks for --force: if applying the
	// reload would change the session's tool list while the conversation's
	// prompt cache depends on that list, nothing is applied.
	//
	// The response then carries Held == true and a CacheImpact describing
	// what applying would change, and the session keeps its current plugins.
	// Call again without the option to apply anyway.
	HoldOnCacheImpact bool

	// AddPlugins are loaded by the reload as well, as if each had been in
	// WithPlugins at launch. Plugins already loaded stay; nothing is
	// removed. Each Path must be absolute. The CLI refuses the list when it
	// is malformed, when managed settings set disableSideloadFlags, on a
	// Remote Control or cloud connection, and when a running sandbox cannot
	// keep shell commands out of the folders; a held or failed reload adds
	// none of them (sdk.d.ts v0.3.310 L5156). A CLI that predates the field
	// ignores it and reloads without them.
	AddPlugins []PluginConfig

	// RefuseIfBusy makes a request that finds the session busy reload
	// nothing and fail with an *ErrControlRequest whose Code is
	// ControlErrorReloadPluginsBusy; ask again once the session is idle.
	// Busy means a turn is running or still ending, a message is queued for
	// one, a permission prompt taken over from an earlier process is
	// unanswered, background work such as an agent or a workflow is live,
	// or an in-process teammate is at work. A session that only waits on a
	// background shell command is not busy.
	//
	// It is for a host whose request can arrive late, since a reload swaps
	// the commands, agents, hooks and servers under a running turn. Only a
	// CLI that lists CapabilityReloadPluginsRefuseIfBusy in its init
	// capabilities is sure to honor it; any other may ignore it and reload
	// in a turn too (sdk.d.ts v0.3.325 L3282, L5361).
	RefuseIfBusy bool
}

const (
	// CapabilityReloadPluginsRefuseIfBusy is the init capability a CLI
	// lists when reload_plugins honors ReloadPluginsOptions.RefuseIfBusy.
	CapabilityReloadPluginsRefuseIfBusy = "reload_plugins_refuse_if_busy_v1"

	// ControlErrorReloadPluginsBusy is the ErrControlRequest.Code of a
	// reload_plugins request that RefuseIfBusy turned away.
	ControlErrorReloadPluginsBusy = "reload_plugins_busy"
)

// ReloadPlugins reloads plugins from disk and returns refreshed session
// metadata.
//
// By default the reload applies unconditionally, which can invalidate the
// conversation's prompt cache when it changes the tool list. Pass
// ReloadPluginsOptions{HoldOnCacheImpact: true} to have the CLI check first
// and report back instead of applying; see SDKControlReloadPluginsResponse.Held.
func (s *Stream) ReloadPlugins(
	ctx context.Context, opts ...ReloadPluginsOptions,
) (*SDKControlReloadPluginsResponse, error) {
	var o ReloadPluginsOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	resp, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype:           "reload_plugins",
		HoldOnCacheImpact: o.HoldOnCacheImpact,
		AddPlugins:        o.AddPlugins,
		RefuseIfBusy:      o.RefuseIfBusy,
	})
	if err != nil {
		return nil, err
	}
	bytes, err := json.Marshal(resp.Response.Response)
	if err != nil {
		return nil, fmt.Errorf("reload_plugins: marshal: %w", err)
	}
	var out SDKControlReloadPluginsResponse
	if err := json.Unmarshal(bytes, &out); err != nil {
		return nil, fmt.Errorf("reload_plugins: unmarshal: %w", err)
	}
	return &out, nil
}

// ReloadSkills asks the running CLI subprocess to rescan its skills
// directories and returns the refreshed skill command list.
//
// This is the streaming control RPC counterpart to Client.ReloadSkills, which
// only refreshes the SDK's local Skill cache. Only available in streaming
// input mode.
func (s *Stream) ReloadSkills(
	ctx context.Context,
) (*SDKControlReloadSkillsResponse, error) {
	resp, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "reload_skills",
	})
	if err != nil {
		return nil, err
	}
	bytes, err := json.Marshal(resp.Response.Response)
	if err != nil {
		return nil, fmt.Errorf("reload_skills: marshal: %w", err)
	}
	var out SDKControlReloadSkillsResponse
	if err := json.Unmarshal(bytes, &out); err != nil {
		return nil, fmt.Errorf("reload_skills: unmarshal: %w", err)
	}
	return &out, nil
}

// ReloadOutputStyles asks the running CLI to rescan its output-style
// directories and returns the refreshed names, built-in and custom.
//
// The reload also drops the shared markdown-file scan cache, so agents, skills
// and routines re-read their directories on next use — a wider effect than the
// name suggests. Only available in streaming input mode.
func (s *Stream) ReloadOutputStyles(
	ctx context.Context,
) (*SDKControlReloadOutputStylesResponse, error) {
	resp, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "reload_output_styles",
	})
	if err != nil {
		return nil, err
	}
	bytes, err := json.Marshal(resp.Response.Response)
	if err != nil {
		return nil, fmt.Errorf("reload_output_styles: marshal: %w", err)
	}
	var out SDKControlReloadOutputStylesResponse
	if err := json.Unmarshal(bytes, &out); err != nil {
		return nil, fmt.Errorf("reload_output_styles: unmarshal: %w", err)
	}
	return &out, nil
}

// ApplyFlagSettings merges the provided settings into the flag settings layer,
// updating the active configuration. Top-level keys are shallow-merged by the
// CLI across successive calls and fall back to lower-precedence sources when
// absent (an omitted key is a no-op).
//
// To clear a previously-set top-level key from the flag layer, pass it
// explicitly with a nil value - this marshals to JSON null on the wire, which
// the CLI treats as a clear-this-key signal. Passing nil as the whole settings
// map sends an empty object (no-op for all keys).
//
// Four keys clear to a session reset rather than to a lower-precedence value:
// "effortLevel" goes to the model's default effort, "model" to Claude Code's
// default model (not ANTHROPIC_MODEL or settings.model), "agent" to no
// main-thread agent, and "ultracode" to off with the current effort kept.
// "effortLevel" also accepts "max", which is session-only (never written to a
// settings file): it runs as "high" on a model without max support and no
// higher than the organization's effort limit for the model.
//
// As of v0.3.325 a call fails if one of its values would make Claude Code
// discard the flag settings layer. Then nothing in it applies, its valid
// keys included, and settings from earlier calls stay in force, so check
// the error. A value Claude Code ignores on its own does not fail the call,
// and its key still replaces the earlier value: a "permissions" object
// whose only deny rule is malformed leaves no deny rules (sdk.d.ts v0.3.325
// L3117).
//
// Only available in streaming input mode.
func (s *Stream) ApplyFlagSettings(
	ctx context.Context,
	settings map[string]interface{},
) error {
	if settings == nil {
		settings = map[string]interface{}{}
	}
	_, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype:  "apply_flag_settings",
		Settings: &settings,
	})
	return err
}

// SettingsSource names the settings file or config entry Stream.UpdateSettings
// writes to.
type SettingsSource string

const (
	// SettingsSourceLocal is the project's local settings file, where
	// /config's own writes land. Its allowlist is outputStyle.
	SettingsSourceLocal SettingsSource = "localSettings"
	// SettingsSourceUser is the user's settings file. Its allowlist is
	// effortLevel, and the write is scoped to the session's current model
	// (sdk.d.ts v0.3.278 L4820).
	//
	// Writing it saves a default the way /effort does, under modelSettings
	// for whichever model the session is on. It does NOT change the running
	// session's effort level — that is ApplyFlagSettings. A host that wants
	// both has to send both.
	SettingsSourceUser SettingsSource = "userSettings"
	// SettingsSourceProjectConfig is the project's entry in ~/.claude.json.
	// Its allowlist is hasClaudeMdExternalIncludesApproved, as "true" or
	// "false": the person's answer to whether instruction files from outside
	// the project load (sdk.d.ts v0.3.346 L6046). Claude Code refuses it to
	// a program that a Claude Code session started, so an agent cannot
	// approve its own includes. --setting-sources doesn't gate it.
	SettingsSourceProjectConfig SettingsSource = "projectConfig"
)

// UpdateSettings writes settings to a settings file on disk, the durable
// counterpart to ApplyFlagSettings' in-memory flag layer. The CLI persists the
// merge to the named file rather than holding it for the session, through its
// own writer: canonical store root, gitignore upkeep, hardened write, the same
// path /config uses.
//
// The allowlist is per file, not shared, because each file feeds hook and
// permission-rule loading and so every writable key is a security decision:
//
//   - SettingsSourceLocal accepts outputStyle.
//   - SettingsSourceUser accepts effortLevel.
//   - SettingsSourceProjectConfig accepts hasClaudeMdExternalIncludesApproved.
//
// Values must be strings and deletion is unsupported, so a key cannot be
// cleared this way. The CLI refuses remote transports and any session whose
// --setting-sources excludes source. Violations surface as an error response.
//
// Only available in streaming input mode.
func (s *Stream) UpdateSettings(
	ctx context.Context, source SettingsSource,
	settings map[string]interface{},
) error {
	if settings == nil {
		settings = map[string]interface{}{}
	}
	_, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype:        "update_settings",
		SettingsSource: string(source),
		Settings:       &settings,
	})
	return err
}

// ListPermissionRules returns the session's live permission rules and
// workspace directories — the same data /permissions lists in the terminal:
// rules from settings files plus session-only approvals, slash-command grants
// and --allowedTools flag rules, each with its source. A connection that
// stores its answers (a cloud or self-hosted session) cuts the state; see
// SDKControlPermissionRulesState.Withheld.
//
// Read-only; this never changes a rule. The rule strings come back verbatim
// and may carry invisible or control characters by design, so escape them
// before display (see PermissionRuleEntry.Rule).
//
// Only available in streaming input mode.
func (s *Stream) ListPermissionRules(
	ctx context.Context,
) (*SDKControlPermissionRulesState, error) {
	resp, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "list_permission_rules",
	})
	if err != nil {
		return nil, err
	}
	bytes, err := json.Marshal(resp.Response.Response)
	if err != nil {
		return nil, fmt.Errorf("list_permission_rules: marshal: %w", err)
	}
	var out SDKControlListPermissionRulesResponse
	if err := json.Unmarshal(bytes, &out); err != nil {
		return nil, fmt.Errorf("list_permission_rules: unmarshal: %w", err)
	}
	return &out.State, nil
}

// GetHooksListing returns the read-only snapshot the CLI's /hooks menu renders:
// settings-file, session and plugin hooks grouped by event and matcher, with
// display-ready strings and the policy and safe-mode state the menu banners on.
//
// Every display string comes back with control characters revealed, not
// escaped for a host's own surface — escape again before rendering. It is a
// snapshot at request time; re-request when a hooks surface reopens.
//
// Only available in streaming input mode.
func (s *Stream) GetHooksListing(
	ctx context.Context,
) (*SDKControlGetHooksListingResponse, error) {
	resp, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "get_hooks_listing",
	})
	if err != nil {
		return nil, err
	}
	bytes, err := json.Marshal(resp.Response.Response)
	if err != nil {
		return nil, fmt.Errorf("get_hooks_listing: marshal: %w", err)
	}
	var out SDKControlGetHooksListingResponse
	if err := json.Unmarshal(bytes, &out); err != nil {
		return nil, fmt.Errorf("get_hooks_listing: unmarshal: %w", err)
	}
	return &out, nil
}

// GetTaskOutput reads the end of one background shell or Monitor task's
// output: at most the last 8 KiB the command wrote, the same tail the
// terminal's /tasks view shows. It's read-only and starts no model turn, so a
// host can poll it while the task runs and read it once more after it ends.
//
// The output is whatever the command printed, escape sequences included;
// render it as plain text. The CLI refuses a taskID that is not a shell or
// Monitor task of this session, and lanes that redact what they persist
// (Remote Control bridge and tenant workers) refuse the request outright.
//
// Only available in streaming input mode.
func (s *Stream) GetTaskOutput(
	ctx context.Context, taskID string,
) (*SDKControlGetTaskOutputResponse, error) {
	resp, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "get_task_output",
		TaskID:  taskID,
	})
	if err != nil {
		return nil, err
	}
	bytes, err := json.Marshal(resp.Response.Response)
	if err != nil {
		return nil, fmt.Errorf("get_task_output: marshal: %w", err)
	}
	var out SDKControlGetTaskOutputResponse
	if err := json.Unmarshal(bytes, &out); err != nil {
		return nil, fmt.Errorf("get_task_output: unmarshal: %w", err)
	}
	return &out, nil
}

// StopTask asks the CLI to stop a running task.
func (s *Stream) StopTask(ctx context.Context, taskID string) error {
	_, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "stop_task",
		TaskID:  taskID,
	})
	return err
}

// SubmitFeedbackOptions configures Stream.SubmitFeedback.
type SubmitFeedbackOptions struct {
	// Surface identifies the UI surface that originated the feedback.
	Surface string
}

// SubmitFeedback sends free-form session feedback to the CLI.
//
// Only available in streaming input mode.
func (s *Stream) SubmitFeedback(
	ctx context.Context, description string, opts ...SubmitFeedbackOptions,
) error {
	var o SubmitFeedbackOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	_, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype:     "submit_feedback",
		Description: description,
		Surface:     o.Surface,
	})
	return err
}

// BackgroundTasks backgrounds in-flight foreground tasks (Bash commands and
// subagents). When toolUseID is non-empty, only the task started by that
// tool_use block is backgrounded; when empty, all foreground tasks are
// backgrounded, equivalent to pressing Ctrl+B in the terminal.
//
// Each blocking tool call returns immediately with a "running in the
// background" tool_result and the turn continues; the task keeps running
// and emits a task_notification when it settles.
//
// Returns true when at least one task was backgrounded; returns false only
// when toolUseID was non-empty and matched no foreground task.
func (s *Stream) BackgroundTasks(
	ctx context.Context, toolUseID string,
) (bool, error) {
	resp, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype:   "background_tasks",
		ToolUseID: toolUseID,
	})
	if err != nil {
		return false, err
	}

	backgrounded := true
	if v, ok := resp.Response.Response["backgrounded"]; ok {
		if b, ok := v.(bool); ok {
			backgrounded = b
		}
	}
	return backgrounded, nil
}

// sendSDKControlRequest sends an SDK-format control request and waits for the
// matching response.
func (s *Stream) sendSDKControlRequest(
	ctx context.Context, body SDKControlRequestBody,
) (*SDKControlResponse, error) {
	requestID := s.client.protocol.nextRequestID()
	req := SDKControlRequest{
		Type:      "control_request",
		RequestID: requestID,
		Request:   body,
	}
	return s.dispatchControlRequest(ctx, requestID, body.Subtype, req)
}

// dispatchControlRequest writes a pre-built control-request envelope and waits
// for its correlated response. envelope is marshaled as-is, so callers whose
// payload does not fit SDKControlRequestBody (e.g. a field that must serialize
// as an explicit JSON null) can supply their own request struct.
func (s *Stream) dispatchControlRequest(
	ctx context.Context, requestID, subtype string, envelope Message,
) (*SDKControlResponse, error) {
	p := s.client.protocol

	// Register before writing so a fast CLI response cannot race the waiter.
	ch := make(chan SDKControlResponse, 1)
	p.pendingReqs.Store(requestID, ch)

	if err := s.client.transport.Write(ctx, envelope); err != nil {
		p.pendingReqs.Delete(requestID)
		return nil, fmt.Errorf("control request %q: write: %w", subtype, err)
	}

	select {
	case <-ctx.Done():
		p.pendingReqs.Delete(requestID)
		return nil, ctx.Err()
	case resp := <-ch:
		if resp.Response.Subtype == "error" {
			return nil, newErrControlRequest(subtype, resp.Response)
		}
		return &resp, nil
	}
}

// InitializationResult returns the cached initialize response.
func (s *Stream) InitializationResult() (*SDKControlInitializeResponse, error) {
	initResp := s.client.protocol.initResult()
	if initResp == nil {
		return nil, ErrNotInitialized
	}
	return cloneInitializeResponse(initResp), nil
}

// Reinitialize re-sends the initialize control request to the running CLI and
// returns the fresh response. Unlike InitializationResult, which returns the
// cached first-connect result, this always issues a new request. Use it after
// a transport gap so the CLI redelivers any can_use_tool / request_user_dialog
// control requests the loop is still blocked on; the SDK dedupes in-flight
// request_ids, but callbacks should be idempotent per request_id since a
// request whose response was lost in the gap is dispatched again.
//
// With a HookConfig set to HookOnFailureBlock it fails with
// *ErrHookBlockNotHonored when the reply does not say the CLI honors it,
// and closes the client and this stream the way the TS SDK tears its query
// down: carrying on would run with block hooks that do not block. Under
// SettingsDeliveryInitialize it fails with *ErrSettingsNotDelivered, and
// closes both the same way, when the answering process doesn't confirm the
// settings, as when a different process than the one launched with them
// answers after a reattach. Messages then ends without an error of its own.
func (s *Stream) Reinitialize(ctx context.Context) (*SDKControlInitializeResponse, error) {
	initResp, err := s.client.protocol.Reinitialize(ctx)
	if err != nil {
		var (
			notHonored   *ErrHookBlockNotHonored
			notDelivered *ErrSettingsNotDelivered
		)
		if errors.As(err, &notHonored) || errors.As(err, &notDelivered) {
			_ = s.Close()
			_ = s.client.Close()
		}
		return nil, err
	}
	if initResp == nil {
		return nil, ErrNotInitialized
	}
	return cloneInitializeResponse(initResp), nil
}

// SupportedCommands returns the cached list of available slash commands.
// The context is accepted for API compatibility and is not used.
func (s *Stream) SupportedCommands(ctx context.Context) ([]SlashCommand, error) {
	_ = ctx
	initResp := s.client.protocol.initResult()
	if initResp == nil {
		return nil, ErrNotInitialized
	}
	return append([]SlashCommand(nil), initResp.Commands...), nil
}

// SupportedModels returns the cached list of available models.
// The context is accepted for API compatibility and is not used.
func (s *Stream) SupportedModels(ctx context.Context) ([]ModelInfo, error) {
	_ = ctx
	initResp := s.client.protocol.initResult()
	if initResp == nil {
		return nil, ErrNotInitialized
	}
	return append([]ModelInfo(nil), initResp.Models...), nil
}

// SupportedAgents returns the cached list of available agents.
// The context is accepted for API compatibility and is not used.
func (s *Stream) SupportedAgents(ctx context.Context) ([]AgentInfo, error) {
	_ = ctx
	initResp := s.client.protocol.initResult()
	if initResp == nil {
		return nil, ErrNotInitialized
	}
	return append([]AgentInfo(nil), initResp.Agents...), nil
}

// McpServerStatus returns the connection status of all MCP servers.
func (s *Stream) McpServerStatus(ctx context.Context) ([]McpServerStatus, error) {
	resp, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "mcp_status",
	})
	if err != nil {
		return nil, err
	}
	raw, ok := resp.Response.Response["mcpServers"]
	if !ok {
		return nil, fmt.Errorf("mcp_status: missing mcpServers in response")
	}
	bytes, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("mcp_status: marshal: %w", err)
	}
	var out []McpServerStatus
	if err := json.Unmarshal(bytes, &out); err != nil {
		return nil, fmt.Errorf("mcp_status: unmarshal: %w", err)
	}
	return out, nil
}

// AccountInfo returns account information for the current session.
func (s *Stream) AccountInfo(ctx context.Context) (*AccountInfo, error) {
	_ = ctx
	initResp := s.client.protocol.initResult()
	if initResp == nil {
		return nil, ErrNotInitialized
	}
	account := initResp.Account
	return &account, nil
}

// ContextUsageDetail selects how GetContextUsage computes its answer.
type ContextUsageDetail string

const (
	// ContextUsageDetailFull counts each category with the token-count API.
	// This is the CLI's default when the field is omitted.
	ContextUsageDetailFull ContextUsageDetail = "full"

	// ContextUsageDetailSummary answers from the last response's usage and
	// local estimates, skipping the per-category token-count API calls.
	ContextUsageDetailSummary ContextUsageDetail = "summary"
)

// GetContextUsageOptions configures Stream.GetContextUsage.
type GetContextUsageOptions struct {
	// Detail selects the accounting method. The empty value defers to the
	// CLI's default (full).
	Detail ContextUsageDetail
}

// GetContextUsage fetches the current context usage from the CLI.
func (s *Stream) GetContextUsage(
	ctx context.Context, opts ...GetContextUsageOptions,
) (*SDKControlGetContextUsageResponse, error) {
	var o GetContextUsageOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	resp, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype: "get_context_usage",
		Detail:  string(o.Detail),
	})
	if err != nil {
		return nil, err
	}
	bytes, err := json.Marshal(resp.Response.Response)
	if err != nil {
		return nil, fmt.Errorf("get_context_usage: marshal: %w", err)
	}
	var out SDKControlGetContextUsageResponse
	if err := json.Unmarshal(bytes, &out); err != nil {
		return nil, fmt.Errorf("get_context_usage: unmarshal: %w", err)
	}
	return &out, nil
}

// GetUsageOptions configures Stream.GetUsageExperimental.
type GetUsageOptions struct {
	// SkipBehaviors drops the transcript scan that fills the response's
	// Behaviors section, which comes back null. The scan reads every
	// transcript touched in the last seven days, so a caller that needs only
	// the plan rate limits (a usage meter, say) can set this to avoid it.
	SkipBehaviors bool
}

// GetUsageExperimental fetches the structured data behind the `/usage`
// command: session cost/usage totals plus claude.ai plan rate-limit
// utilization windows (5-hour, 7-day, per-model) when available.
// RateLimitsAvailable is false (and RateLimits nil) for API key, Bedrock,
// Vertex, and other sessions where plan limits do not apply.
//
// EXPERIMENTAL: this control request is unstable upstream and may change or
// be removed in any release without notice — do not rely on it yet. The
// method name will change when the API stabilizes.
//
// Pass a GetUsageOptions with SkipBehaviors set to drop the transcript scan
// when only the plan rate limits are needed.
func (s *Stream) GetUsageExperimental(
	ctx context.Context, opts ...GetUsageOptions,
) (*SDKControlGetUsageResponse, error) {
	var o GetUsageOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	resp, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype:       "get_usage",
		SkipBehaviors: o.SkipBehaviors,
	})
	if err != nil {
		return nil, err
	}
	bytes, err := json.Marshal(resp.Response.Response)
	if err != nil {
		return nil, fmt.Errorf("get_usage: marshal: %w", err)
	}
	var out SDKControlGetUsageResponse
	if err := json.Unmarshal(bytes, &out); err != nil {
		return nil, fmt.Errorf("get_usage: unmarshal: %w", err)
	}
	return &out, nil
}

// ReconnectMcpServer asks the CLI to reconnect the named MCP server.
// Returns an error if the server is unknown or reconnection fails.
func (s *Stream) ReconnectMcpServer(ctx context.Context, serverName string) error {
	_, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype:       "mcp_reconnect",
		MCPServerName: serverName,
	})
	return err
}

// ReadMcpResource reads one MCP Apps (SEP-1865) UI resource from a connected
// MCP server the CLI itself dialed, so the host can render a tool's widget.
// uri must use the ui:// scheme, typically McpServerStatusTool.UIResourceURI.
// It's read-only and starts no model turn.
//
// The contents are untrusted third-party HTML: render them sandboxed. The CLI
// refuses in-process SDK servers (the host can read those itself), servers
// that policy blocks, are disabled or unapproved, and servers that are not
// connected (send ReconnectMcpServer first). Requires a CLI that advertises
// mcp_read_resource_v1 in the init capabilities.
//
// Only available in streaming input mode.
func (s *Stream) ReadMcpResource(
	ctx context.Context, serverName, uri string,
) (*SDKControlMcpReadResourceResponse, error) {
	resp, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype:       "mcp_read_resource",
		MCPServerName: serverName,
		URI:           uri,
	})
	if err != nil {
		return nil, err
	}
	bytes, err := json.Marshal(resp.Response.Response)
	if err != nil {
		return nil, fmt.Errorf("mcp_read_resource: marshal: %w", err)
	}
	var out SDKControlMcpReadResourceResponse
	if err := json.Unmarshal(bytes, &out); err != nil {
		return nil, fmt.Errorf("mcp_read_resource: unmarshal: %w", err)
	}
	return &out, nil
}

// ToggleMcpServer enables or disables the named MCP server.
// Returns an error if the server is unknown or the toggle fails.
func (s *Stream) ToggleMcpServer(
	ctx context.Context,
	serverName string,
	enabled bool,
) error {
	_, err := s.sendSDKControlRequest(ctx, SDKControlRequestBody{
		Subtype:       "mcp_toggle",
		MCPServerName: serverName,
		Enabled:       &enabled,
	})
	return err
}

// SetMcpServers replaces the dynamically-added MCP servers for this session
// with the supplied set. Servers omitted from the new map are disconnected;
// new entries are connected. Plugin servers stay up when omitted, and as of
// v0.3.319 so do the .mcp.json and local-scope servers of the session's
// current folder until a payload names one, after which a later payload
// that omits it removes it. An empty map therefore does not guarantee zero
// dynamic MCP servers (sdk.d.ts v0.3.319 L3321).
//
// Process-based servers only: stdio, sse, http. In-process SDK MCP servers
// (Options.SDKMcpServers) are static for the lifetime of the client, so
// every call re-sends them and they stay connected. That is needed because
// the CLI treats mcp_set_servers as replacing SDK servers too, and drops one
// a payload leaves out (sdk.d.ts v0.3.325 L3390); the TS SDK re-sends the
// ones its caller keeps the same way. A key in servers that names an SDK
// server is an error.
//
// Outside a cloud session, a stdio, sse or http server passed to
// WithMcpServers at launch is not disconnected or listed in Removed when a
// call leaves it out, unless an earlier call named it. To be able to remove
// a server later, add it with this method instead (sdk.d.ts v0.3.325
// L3399).
func (s *Stream) SetMcpServers(
	ctx context.Context,
	servers map[string]MCPServerConfig,
) (*McpSetServersResult, error) {
	payload := make(map[string]interface{}, len(servers))
	for name, cfg := range servers {
		payload[name] = cfg
	}
	for name, server := range s.client.protocol.sdkMcpServers {
		if _, ok := servers[name]; ok {
			return nil, fmt.Errorf("mcp_set_servers: %q is an in-process "+
				"SDK MCP server and cannot be replaced", name)
		}
		payload[name] = sdkMcpSetServersEntry(name, server)
	}

	requestID := s.client.protocol.nextRequestID()
	resp, err := s.dispatchControlRequest(ctx, requestID, "mcp_set_servers",
		mcpSetServersRequest{
			Type:      "control_request",
			RequestID: requestID,
			Request: mcpSetServersBody{
				Subtype: "mcp_set_servers",
				Servers: payload,
			},
		})
	if err != nil {
		return nil, err
	}
	bytes, err := json.Marshal(resp.Response.Response)
	if err != nil {
		return nil, fmt.Errorf("mcp_set_servers: marshal: %w", err)
	}
	var out McpSetServersResult
	if err := json.Unmarshal(bytes, &out); err != nil {
		return nil, fmt.Errorf("mcp_set_servers: unmarshal: %w", err)
	}
	return &out, nil
}

// mcpSetServersRequest is the mcp_set_servers envelope. Its servers map
// mixes process configs with SDK entries, which MCPServerConfig does not
// describe, so it does not go through SDKControlRequestBody.
type mcpSetServersRequest struct {
	Type      string            `json:"type"`
	RequestID string            `json:"request_id"`
	Request   mcpSetServersBody `json:"request"`
}

type mcpSetServersBody struct {
	Subtype string                 `json:"subtype"`
	Servers map[string]interface{} `json:"servers"`
}

// MessageType implements Message.
func (mcpSetServersRequest) MessageType() string { return "control_request" }

// sdkMcpSetServersEntry is the entry that keeps an SDK server registered
// across mcp_set_servers, with the settings initialize sent for it, as the
// TS SDK builds it.
func sdkMcpSetServersEntry(name string, server *McpServer) map[string]interface{} {
	entry := map[string]interface{}{"type": "sdk", "name": name}
	if server == nil {
		return entry
	}
	if timeout := server.Timeout(); timeout != nil {
		entry["timeout"] = *timeout
	}
	if tools := server.ToolPolicies(); len(tools) > 0 {
		entry["tools"] = tools
	}
	return entry
}

func cloneInitializeResponse(
	src *SDKControlInitializeResponse,
) *SDKControlInitializeResponse {
	out := *src
	out.Commands = append([]SlashCommand(nil), src.Commands...)
	out.Agents = append([]AgentInfo(nil), src.Agents...)
	out.AvailableOutputStyles = append([]string(nil), src.AvailableOutputStyles...)
	out.Models = append([]ModelInfo(nil), src.Models...)
	return &out
}

// SessionID returns the current session ID.
func (s *Stream) SessionID() string {
	return s.sessionID
}

// Close terminates the stream.
//
// After Close, no more messages can be sent or received on this stream.
// The underlying client connection remains active for other streams.
func (s *Stream) Close() error {
	s.closeOnce.Do(func() {
		close(s.closeCh)
	})
	return nil
}

// stderrCallbackWriter adapts a func(string) callback to the io.Writer
// interface so it can be passed to SubprocessTransport.SetStderrLogger.
// Each Write call invokes the callback with the written data as a string.
type stderrCallbackWriter struct {
	callback func(data string)
}

// Write implements io.Writer. It passes the data to the callback as a string
// and reports all bytes as written.
func (w *stderrCallbackWriter) Write(p []byte) (n int, err error) {
	w.callback(string(p))
	return len(p), nil
}

// validateOptions validates client configuration.
func validateOptions(opts *Options) error {
	// Validate model
	if opts.Model == "" {
		return &ErrInvalidConfiguration{
			Field:  "Model",
			Reason: "model must be specified",
		}
	}

	// Validate permission mode
	if opts.PermissionMode != "" && !opts.PermissionMode.known() {
		return &ErrInvalidConfiguration{
			Field:  "PermissionMode",
			Reason: fmt.Sprintf("invalid permission mode: %s", opts.PermissionMode),
		}
	}

	// Validate session options
	if opts.SessionOptions.Resume != "" && opts.SessionOptions.ForkFrom != "" {
		return &ErrInvalidConfiguration{
			Field:  "SessionOptions",
			Reason: "cannot specify both Resume and ForkFrom",
		}
	}

	return nil
}

// isControlMessage checks if a message is a control protocol message.
func isControlMessage(msg Message) bool {
	switch msg.(type) {
	case ControlRequest, ControlResponse,
		SDKControlRequest, SDKControlResponse, SDKControlCancelRequest,
		KeepAliveMessage:
		return true
	default:
		return false
	}
}
