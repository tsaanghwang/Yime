// Package tsffrontend delivers final edits to the activated independent 18u TIP.
// Installed four-board edits use one-shot reservations. The old transport
// cannot supply completion proof by reporting delivery of an application key.
package tsffrontend

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode/utf8"
)

// ErrDeleteBoundary confirms a no-op in the current TSF range. The host
// may display additional text outside that range. The session remains valid.
var ErrDeleteBoundary = errors.New("当前输入区未提供可删文字，未删除")

// ErrNavigationLimit means no new position was available within the TSF
// range. It does not establish that the visible document ends here.
var ErrNavigationLimit = errors.New("当前输入区未提供可移动位置")

// Host-key no-ops. The key never reached the application and the session
// remains valid. The user decides whether to tap again; nothing is resent.
var (
	ErrKeyExpired      = errors.New("应用暂时没有响应，按键未送达")
	ErrKeyModifierHeld = errors.New("实体键盘的修饰键被按住，按键未送达")
	ErrKeyNotSent      = errors.New("系统没有接受这次按键，按键未送达")
	ErrHoldStopped     = errors.New("本次长按已停止")
)

// ActionSettledError ends a session whose action outcome is known. Delivered
// reports host-key delivery, not application mutation. EditRejected means the
// TIP explicitly rejected the edit before dispatching a write. Neither requires
// review; subsequent input requires a fresh binding and action.
type ActionSettledError struct {
	Delivered     bool
	EditRejected  bool
	NotDispatched bool // no request crossed the transport
	Reason        string
}

// Keep existing host-key callers on the same common outcome type.
type KeySettledError = ActionSettledError

func (e *ActionSettledError) Error() string {
	if e.NotDispatched {
		return "请求尚未发送；重新连接当前输入区"
	}
	if e.EditRejected {
		return "编辑请求在写入前被拒绝；等待当前正文：" + e.Reason
	}
	if e.Delivered {
		return "按键已交给应用；输入目标随后变化，等待当前正文"
	}
	return "输入目标已变化，按键未送达：" + e.Reason
}

// HostKey reports the edit keys the application interprets itself. They are
// delivered as key events, never as TSF selection or deletion.
func HostKey(key string) bool {
	switch key {
	case "CtrlA", "CtrlC", "CtrlX", "CtrlV", "CtrlZ", "CtrlY", "CtrlS",
		"ShiftLeft", "ShiftRight", "ShiftUp", "ShiftDown":
		return true
	case "ArrowLeft", "ArrowRight", "LineUp", "LineDown", "LineStart", "LineEnd", "PageUp", "PageDown", "Backspace", "Delete":
		return true
	}
	return false
}

// ConfirmedNoOp matches only the operation for which no write was issued.
func ConfirmedNoOp(key string, err error) bool {
	if err == ErrNoTerminalCapability || err == ErrNotExecuted {
		return true
	}
	if HostKey(key) && (err == ErrKeyExpired || err == ErrKeyModifierHeld || err == ErrKeyNotSent || err == ErrHoldStopped) {
		return true
	}
	switch key {
	case "Backspace", "Delete":
		return err == ErrDeleteBoundary
	case "ArrowLeft", "ArrowRight", "LineUp", "LineDown", "LineStart", "LineEnd", "PageUp", "PageDown":
		return err == ErrNavigationLimit
	}
	return false
}

// Only the transport can attest that its write primitive was never invoked.
// WriteFile/overlapped/read errors after starting a write are deliberately NOT
// included: absence of a response cannot prove absence of an edit.
type requestNotWrittenError struct{ reason string }

func (e *requestNotWrittenError) Error() string { return e.reason }

type Transport interface {
	Exchange([]byte) ([]byte, error)
	Close() error
}
type Client struct {
	reservation  string
	lastProof    TerminalProof
	mu           sync.Mutex
	transport    Transport
	sequence     uint64
	activationID string
	generation   uint64
	closed       bool
	trace        *Trace
	session      uint64
}
type Reply struct {
	Version      int    `json:"version"`
	Sequence     uint64 `json:"sequence"`
	OK           bool   `json:"ok"`
	Outcome      string `json:"outcome"`
	RetryAllowed bool   `json:"retryAllowed"`
	ActivationID string `json:"activationId"`
	Generation   uint64 `json:"generation"`
	Reason       string `json:"reason,omitempty"`
}

func Bind(t Transport, window, focus uint64) (*Client, error) {
	return BindWithTrace(t, window, focus, nil)
}

func BindWithTrace(t Transport, window, focus uint64, trace *Trace) (*Client, error) {
	c := &Client{transport: t, trace: trace, session: trace.nextSession()}
	if window == 0 || focus == 0 {
		t.Close()
		return nil, errors.New("missing foreground/focus window")
	}
	if err := c.call("bind32r2", map[string]any{"window": window, "focus": focus}, "bound32r2", 0); err != nil {
		return nil, err
	}
	return c, nil
}
func (c *Client) call(operation string, fields map[string]any, outcome string, action uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.callLocked(operation, fields, outcome, action)
}
func (c *Client) callLocked(operation string, fields map[string]any, outcome string, action uint64) error {
	var event TraceEvent
	if c.trace != nil {
		event = TraceEvent{Session: c.session, Action: action, Generation: c.generation, Operation: operation}
		if operation == "edit" {
			switch fields["key"] {
			case "Backspace":
				event.Operation = "backspace"
			case "":
				event.Operation = "insert"
			default:
				event.Operation = "other-edit"
			}
		}
		if operation == "key" {
			// Labels only. The trace never carries the request itself.
			event.Operation = "host-key"
			if fields["key"] == "Backspace" {
				event.Operation = "backspace"
			}
		}
	}
	mutating := operation == "edit" || operation == "key" || operation == "edit32r2"
	if c.closed {
		c.record(event, "closed")
		if mutating {
			return &ActionSettledError{NotDispatched: true, Reason: "client-closed"}
		}
		return errors.New("TSF session stopped; a new session is required, no replay")
	}
	stage := "not-sent"
	fail := func(err error) error {
		c.record(event, stage)
		c.closed = true
		_ = c.transport.Close()
		return err
	}
	if c.sequence == ^uint64(0) {
		if mutating {
			return fail(&ActionSettledError{NotDispatched: true, Reason: "sequence-exhausted"})
		}
		return fail(errors.New("TSF sequence exhausted"))
	}
	c.sequence++
	event.Sequence = c.sequence
	request := map[string]any{"version": 2, "sequence": c.sequence, "operation": operation}
	if operation != "bind32r2" {
		request["activationId"], request["generation"] = c.activationID, c.generation
	}
	for k, v := range fields {
		request[k] = v
	}
	if mutating && operation != "edit32r2" && c.reservation != "" {
		return fail(&ActionSettledError{NotDispatched: true, Reason: "reserved"})
	}
	raw, err := json.Marshal(request)
	if err != nil || len(raw) >= 16384 {
		if mutating {
			return fail(&ActionSettledError{NotDispatched: true, Reason: "request-not-encoded"})
		}
		return fail(errors.New("TSF request exceeds limit"))
	}
	c.record(event, "exchange")
	stage = "transport-error"
	raw, err = c.transport.Exchange(append(raw, '\n'))
	if err != nil {
		var notWritten *requestNotWrittenError
		if mutating && errors.As(err, &notWritten) {
			stage = "not-sent"
			return fail(&ActionSettledError{NotDispatched: true, Reason: "transport-before-write"})
		}
		if mutating {
			return fail(fmt.Errorf("TSF %s result unknown; no replay: %w", operation, err))
		}
		return fail(fmt.Errorf("TSF %s transport failed; no replay: %w", operation, err))
	}
	stage = "invalid-reply"
	if len(raw) > 4096 {
		return fail(errors.New("TSF response exceeds limit"))
	}
	if !validReplyObject(raw) {
		return fail(errors.New("incomplete TSF response"))
	}
	var r Reply
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&r) != nil || decoder.Decode(new(any)) != io.EOF || r.Version != 2 || r.Sequence != c.sequence || r.RetryAllowed || !validActivationID(r.ActivationID) || r.Generation == 0 {
		return fail(errors.New("invalid TSF response; session stopped, no replay"))
	}
	event.ReplyGeneration = r.Generation
	event.ActivationChanged = operation != "bind32r2" && r.ActivationID != c.activationID
	changed := operation != "bind32r2" && (r.ActivationID != c.activationID || r.Generation != c.generation)
	// Protected replies never fall through to the legacy key/applied parser.
	switch operation {
	case "reserve32r2", "edit32r2", "proof32r2", "settle32r2":
		if changed || !r.OK || r.Reason != "" {
			return fail(ErrUnverified)
		}
		switch operation {
		case "reserve32r2":
			id, ok := strings.CutPrefix(r.Outcome, "reserved32r2-")
			if !ok || !validRecoveryID(id) {
				return fail(ErrUnverified)
			}
			c.reservation = id
		case "settle32r2":
			if r.Outcome != "settled32r2-"+outcome {
				return fail(ErrUnverified)
			}
		default:
			switch r.Outcome {
			case "closed32r2-" + outcome:
				// An immediate closed receipt pauses just like a lost reply.
				// Only independent read-only queries can arm human review.
				if operation == "edit32r2" {
					stage = "review-required"
					return fail(ErrReviewRequired)
				}
			case "done32r2-" + outcome:
			case "none32r2-" + outcome:
				if operation == "edit32r2" {
					return ErrNotExecuted
				}
			case "busy32r2-" + outcome:
				return fail(ErrInTransit)
			default:
				return fail(ErrUnverified)
			}
		}
		if operation == "proof32r2" {
			c.lastProof = TerminalProof{Endpoint: c.endpoint(), ID: outcome, Receipt: r.Outcome}
		}
		c.record(event, "verified")
		return nil
	}
	if operation == "key" {
		if r.Outcome == "delivered" {
			return fail(ErrUnverified)
		}
		rejected := !r.OK && r.Outcome == "key-rejected" && knownStatusReason(r.Reason)
		var noOp error
		if r.OK && r.Reason == "" {
			switch r.Outcome {
			case "key-expired":
				noOp = ErrKeyExpired
			case "key-modifier-held":
				noOp = ErrKeyModifierHeld
			case "key-not-sent":
				noOp = ErrKeyNotSent
			case "hold-stopped":
				if fields["hold"] != nil {
					noOp = ErrHoldStopped
				}
			}
		}
		switch {
		case rejected:
			stage = "key-rejected"
			return fail(&KeySettledError{Reason: r.Reason})
		case noOp != nil && changed:
			stage = "key-settled"
			return fail(&KeySettledError{Reason: "identity-changed"})
		case noOp != nil:
			c.record(event, r.Outcome)
			return noOp
		}
	}
	if operation == "edit" && !r.OK && r.Outcome == "edit-not-sent" && r.Reason == "" && r.ActivationID == c.activationID {
		stage = "edit-not-sent"
		return fail(&ActionSettledError{EditRejected: true, Reason: "no-write-started"})
	}
	// The native endpoint emits failed + a fixed session rejection reason only
	// before dispatching an edit. A failed reply without such a reason (including
	// callback failures) remains uncertain. Never infer success or replay here.
	if operation == "edit" && !r.OK && r.Outcome == "failed" && knownStatusReason(r.Reason) {
		stage = "edit-rejected"
		return fail(&ActionSettledError{EditRejected: true, Reason: r.Reason})
	}
	// A new activation or context generation is never adopted from a response.
	// Only a fresh bind may establish an identity for future user actions.
	if changed {
		stage = "identity-changed"
		return fail(fmt.Errorf("TSF %s identity changed; session stopped, no replay", operation))
	}
	if operation == "edit" && fields["text"] == "" && r.OK && r.Reason == "" {
		var noOp error
		switch r.Outcome {
		case "delete-boundary":
			noOp = ErrDeleteBoundary
		case "navigation-limit":
			noOp = ErrNavigationLimit
		}
		key, _ := fields["key"].(string)
		if noOp != nil && ConfirmedNoOp(key, noOp) {
			c.record(event, r.Outcome)
			return noOp
		}
	}
	if !r.OK || r.Outcome != outcome || r.Reason != "" {
		stage = "unconfirmed"
		if !r.OK && operation == "bind32r2" && r.Outcome == "bind-rejected" && knownBindReason(r.Reason) {
			return fail(fmt.Errorf("TSF bind rejected: %s", r.Reason))
		}
		if operation == "status" && r.OK && r.Outcome == "unavailable" && knownStatusReason(r.Reason) {
			stage = "unavailable"
			return fail(fmt.Errorf("TSF target unavailable: %s", r.Reason))
		}
		return fail(fmt.Errorf("TSF %s was not confirmed; session stopped, no replay", operation))
	}
	if operation == "bind32r2" {
		c.activationID, c.generation = r.ActivationID, r.Generation
	}
	c.record(event, outcome)
	return nil
}

func validActivationID(id string) bool {
	return len(id) > 0 && len(id) <= 128 && utf8.ValidString(id) && !strings.ContainsRune(id, 0)
}

func validReplyObject(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		t, err = d.Token()
		key, ok := t.(string)
		if err != nil || !ok || seen[key] {
			return false
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return false
		}
	}
	t, err = d.Token()
	return err == nil && t == json.Delim('}') && seen["version"] && seen["sequence"] && seen["ok"] && seen["outcome"] && seen["retryAllowed"] && seen["activationId"] && seen["generation"] && (len(seen) == 7 || len(seen) == 8 && seen["reason"]) && d.Decode(new(any)) == io.EOF
}

func knownBindReason(reason string) bool {
	switch reason {
	case "peer-process-unavailable", "peer-image-mismatch", "peer-session-mismatch", "peer-token-unavailable", "peer-user-mismatch", "peer-logon-mismatch", "peer-integrity-mismatch", "native-host-required", "native-peer-required":
		return true
	case "lease-inactive", "callback-thread-mismatch", "foreground-changed", "focus-changed", "focus-owner-mismatch", "no-focused-document", "document-changed", "no-top-context", "context-changed":
		return true
	case "activation-ended", "key-focus-missing", "thread-focus-unavailable", "thread-focus-missing", "profile-unavailable", "profile-inactive", "generation-exhausted", "context-status-unavailable", "context-read-only", "context-loading":
		return true
	}
	return false
}

func knownStatusReason(reason string) bool {
	return knownBindReason(reason) || reason == "stale-activation" || reason == "stale-generation"
}

// Status checks the bound TIP's current identity without editing the document.
// It shares the request sequence and serialization lock with Edit. An unavailable
// target retires this client; it never silently rebinds or clears an edit fault.
func (c *Client) Status() error {
	return c.StatusForAction(0)
}
func (c *Client) StatusForAction(action uint64) error {
	return c.call("status", nil, "ready", action)
}
func (c *Client) Edit(text, key string, extend bool) error {
	return c.EditForAction(text, key, extend, 0)
}
func (c *Client) EditForAction(text, key string, extend bool, action uint64) error {
	if err := validateEdit(text, key, extend); err != nil {
		return err
	}
	return c.call("edit", map[string]any{"text": text, "key": key, "extend": extend}, "applied", action)
}

func validateEdit(text, key string, extend bool) error {
	if (text == "") == (key == "") || len(text) > 4096 || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return errors.New("invalid TSF edit")
	}
	if key != "" {
		switch key {
		case "Enter", "Tab", "Backspace", "Delete", "ArrowLeft", "ArrowRight", "Home", "End", "SelectAll",
			"LineUp", "LineDown", "LineStart", "LineEnd", "PageUp", "PageDown", "PairRound", "PairSquare", "PairBook", "PairSingle", "PairDouble", "PairASCII":
		default:
			return errors.New("unsupported TSF key")
		}
	}
	if extend && key != "ArrowLeft" && key != "ArrowRight" && key != "Home" && key != "End" {
		return errors.New("unsupported TSF selection modifier")
	}
	return nil
}

// Legacy diagnostic transport only. Application handoff is indeterminate.
func (c *Client) Key(key string) error {
	return c.KeyForAction(key, 0)
}
func (c *Client) KeyForAction(key string, action uint64) error {
	if !HostKey(key) {
		return errors.New("unsupported host key")
	}
	return c.call("key", map[string]any{"key": key}, "delivered", action)
}

// HeldKey adds a revocable contact to the existing key request. It never
// downgrades to an ordinary tap, even if the host is an older version.
func (c *Client) HeldKey(key string, window, token, started, action uint64) error {
	switch key {
	case "Backspace", "Delete", "ArrowLeft", "ArrowRight", "LineUp", "LineDown", "ShiftLeft", "ShiftRight", "ShiftUp", "ShiftDown":
	default:
		return errors.New("unsupported repeat key")
	}
	if window == 0 || token == 0 || started == 0 {
		return errors.New("invalid repeat contact")
	}
	return c.call("key", map[string]any{"key": key, "holdWindow": window, "hold": token, "holdStart": started}, "delivered", action)
}
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	return c.transport.Close()
}
