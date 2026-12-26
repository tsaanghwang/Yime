package tsffrontend

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

func validRecoveryID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == 16 && hex.EncodeToString(b) == id && id != "00000000000000000000000000000000"
}

var (
	ErrNoTerminalCapability = errors.New("此操作无法核实完成，未发送")
	ErrNotExecuted          = errors.New("正文未执行此操作，未重发")
	ErrInTransit            = errors.New("原操作仍在执行，只查询不重发")
	ErrReviewRequired       = errors.New("原操作已终止，效果待人工核对")
	ErrUnverified           = errors.New("没有匹配的终局证据")
)

// Only the bound endpoint can issue the ticket. No mutation is sent here.
func (c *Client) Reserve() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reserveLocked()
}

func (c *Client) reserveLocked() (string, error) {
	if c.reservation != "" {
		return "", errors.New("occupied reservation")
	}
	if err := c.callLocked("reserve32r2", nil, "", 0); err != nil {
		return "", err
	}
	return c.reservation, nil
}

// Range keys stay on the single edit32r2 route. Never emit a keyboard event,
// including after a range failure. Clipboard contents stay inside the TIP.
func ProtectedEdit(text, key string, extend bool) (string, bool, error) {
	if text == "" && !extend {
		switch key {
		case "CtrlC":
			return "CopyText", false, nil
		case "CtrlV":
			return "PasteText", false, nil
		case "CtrlA":
			key = "SelectAll"
		case "ShiftLeft":
			key, extend = "ArrowLeft", true
		case "ShiftRight":
			key, extend = "ArrowRight", true
		case "ShiftUp":
			return "LineUp", true, nil
		case "ShiftDown":
			return "LineDown", true, nil
		}
	}
	if validateEdit(text, key, extend) != nil {
		return "", false, ErrNoTerminalCapability
	}
	return key, extend, nil
}

func (c *Client) EditReserved(id, text, key string, extend bool, action uint64) error {
	return c.editReserved(id, text, key, extend, action, nil)
}

func (c *Client) HeldReserved(id, key string, extend bool, window, token, started, action uint64) error {
	if window == 0 || token == 0 || started == 0 {
		return ErrHoldStopped
	}
	switch key {
	case "Backspace", "Delete", "ArrowLeft", "ArrowRight", "LineUp", "LineDown", "ShiftLeft", "ShiftRight", "ShiftUp", "ShiftDown":
	default:
		return ErrHoldStopped
	}
	return c.editReserved(id, "", key, extend, action, map[string]any{"holdWindow": window, "hold": token, "holdStart": started})
}

func (c *Client) editReserved(id, text, key string, extend bool, action uint64, fields map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !validRecoveryID(id) || c.reservation != id {
		return ErrUnverified
	}
	c.reservation = ""
	key, extend, err := ProtectedEdit(text, key, extend)
	if err != nil {
		return &ActionSettledError{NotDispatched: true, Reason: "unsupported"}
	}
	if fields == nil {
		fields = map[string]any{}
	}
	fields["text"], fields["key"], fields["extend"], fields["recoveryId"] = text, key, extend, id
	return c.callLocked("edit32r2", fields, id, action)
}

// The activation is stable across pipe generations, unlike a PID or HWND.
type TerminalProof struct {
	Endpoint    [32]byte
	ID, Receipt string
}

func (c *Client) endpoint() [32]byte { return sha256.Sum256([]byte(c.activationID)) }
func (c *Client) Endpoint() [32]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.endpoint()
}

func (c *Client) QueryTerminal(id string) (TerminalProof, error) {
	if !validRecoveryID(id) {
		return TerminalProof{}, ErrUnverified
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastProof = TerminalProof{}
	if err := c.callLocked("proof32r2", nil, id, 0); err != nil {
		return TerminalProof{}, err
	}
	return c.lastProof, nil
}

// A query supplies no ID. The original endpoint must independently produce it.
func (c *Client) VerifyTerminal(id string) error {
	_, err := c.QueryTerminal(id)
	return err
}
func (c *Client) ReleaseTerminal(id string) error {
	if !validRecoveryID(id) {
		return ErrUnverified
	}
	return c.call("settle32r2", map[string]any{"recoveryId": id}, id, 0)
}
