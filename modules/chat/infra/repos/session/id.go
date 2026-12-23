package session

import (
	"crypto/rand"
	"fmt"
)

// IDs names new checkpoints as the desktop app named them.
type IDs struct{}

// Checkpoint is "checkpoint-" and a random version 4 UUID.
func (IDs) Checkpoint() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", refused(err)
	}
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("checkpoint-%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}
