package tsffrontend

import (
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
	ErrUnverified           = errors.New("没有匹配的终局证据")
)

// Only the bound endpoint can issue the ticket. No mutation is sent here.
func (c *Client) Reserve() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.reservation != "" {
		return "", errors.New("occupied reservation")
	}
	if err := c.callLocked("reserve32", nil, "", 0); err != nil {
		return "", err
	}
	return c.reservation, nil
}

func (c *Client) EditReserved(id, text, key string, extend bool, action uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !validRecoveryID(id) || c.reservation != id {
		return ErrUnverified
	}
	c.reservation = ""
	if HostKey(key) && !extend || validateEdit(text, key, extend) != nil {
		return &ActionSettledError{NotDispatched: true, Reason: "unsupported"}
	}
	return c.callLocked("edit32", map[string]any{"text": text, "key": key, "extend": extend, "recoveryId": id}, id, action)
}

// A query supplies no ID. The original endpoint must independently produce it.
func (c *Client) VerifyTerminal(id string) error {
	if !validRecoveryID(id) {
		return ErrUnverified
	}
	return c.call("proof32", nil, id, 0)
}
func (c *Client) ReleaseTerminal(id string) error {
	if !validRecoveryID(id) {
		return ErrUnverified
	}
	return c.call("settle32", map[string]any{"recoveryId": id}, id, 0)
}
