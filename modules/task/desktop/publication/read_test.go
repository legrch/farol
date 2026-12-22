package publication

import (
	"errors"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	"github.com/legrch/farol/modules/task/domain/task"
)

func TestReferenceNamesOnlyACarriedPair(t *testing.T) {
	got, err := Reference(&wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"})
	if err != nil || got != (controlct.Reference{ThreadID: "thread", TurnID: "turn"}) {
		t.Fatal(got, err)
	}
	if got, err = Reference(nil); !errors.Is(err, task.ErrUnavailable) || got != (controlct.Reference{}) {
		t.Fatal("absent pair was named", got, err)
	}
}
