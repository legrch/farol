package registry

import "testing"

func TestRefusalTexts(t *testing.T) {
	for err, code := range map[error]string{
		ErrCapacity: "TASK_CAPACITY_REACHED", ErrDuplicate: "LIVE_TASK_IDENTITY_DUPLICATE",
		ErrOccupied: "LIVE_TASK_REGISTRY_NOT_EMPTY", ErrValue: "live task value is not storable",
		ErrRevision: "live task revision is exhausted", ErrMissing: "TASK_NOT_FOUND", ErrIdle: "TASK_NOT_RUNNING",
		ErrStale: "live task turn was replaced", ErrBusy: "AGENT_ALREADY_RUNNING",
		ErrUnresolved: "AGENT_ASSIGNMENT_OUTCOME_UNKNOWN",
	} {
		if err.Error() != code {
			t.Errorf("%v, want %s", err, code)
		}
	}
}
