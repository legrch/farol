package fault

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Only a refusal that names the client of the record tells another client that
// the record is foreign to it.
func TestOnlyAnOwnedRefusalIsForeignToTheOtherClient(t *testing.T) {
	var owned *Failure
	if !errors.As(Foreign(identity.ChatGPT), &owned) || owned.Error() != "WORKSPACE_MUTATION_STATE_CORRUPT" {
		t.Fatal("owned refusal")
	}
	if owned.ForeignTo(identity.ChatGPT) || !owned.ForeignTo(identity.ClaudeLocal) {
		t.Fatal("owned refusal")
	}
	var plain *Failure
	if !errors.As(NewFailure("CODE"), &plain) || plain.Error() != "CODE" || plain.ForeignTo(identity.ChatGPT) {
		t.Fatal("plain refusal")
	}
}
