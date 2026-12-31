package session

import (
	"fmt"

	"github.com/legrch/farol/pkg/id"
)

// IDs names new checkpoints as the desktop app named them.
type IDs struct{}

// Checkpoint is "checkpoint-" and a random version 4 UUID.
func (IDs) Checkpoint() (string, error) {
	made, err := id.Random{}.New()
	if err != nil {
		return "", refused(err)
	}
	return fmt.Sprintf("checkpoint-%s", made), nil
}
