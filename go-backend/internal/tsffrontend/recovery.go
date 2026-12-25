package tsffrontend

import (
	"encoding/hex"
	"errors"
)

func validRecoveryID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == 16 && hex.EncodeToString(b) == id && id != "00000000000000000000000000000000"
}

// Arm only the next mutation. A status probe never consumes the identifier.
func (c *Client) ArmRecovery(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !validRecoveryID(id) || c.closed || c.recoveryID != "" {
		return errors.New("invalid or occupied recovery slot")
	}
	c.recoveryID = id
	return nil
}

// No ID is sent in a probe. The verified host has to supply it from its own
// completion record, inside the usual activation/generation/sequence checks.
func (c *Client) VerifyTerminal(id string) error {
	if !validRecoveryID(id) {
		return errors.New("missing recovery identity")
	}
	return c.call("terminal", nil, "final-v2-"+id, 0)
}
