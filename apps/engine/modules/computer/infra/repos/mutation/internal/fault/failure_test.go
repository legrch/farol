package fault

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Only a refusal that names the client of the record tells another client that
// the record is foreign to it.
func TestOnlyAnOwnedRefusalIsForeignToTheOtherClient(t *testing.T) {
	owned := &Failure{
		Code:  "WORKSPACE_MUTATION_STATE_CORRUPT",
		Owner: identity.ChatGPT,
	}
	if owned.ForeignTo(identity.ChatGPT) || !owned.ForeignTo(identity.ClaudeLocal) {
		t.Fatal("owned refusal")
	}
	var plain *Failure
	if !errors.As(NewFailure("CODE"), &plain) || plain.Error() != "CODE" || plain.ForeignTo(identity.ChatGPT) {
		t.Fatal("plain refusal")
	}
}
