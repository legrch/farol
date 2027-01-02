package domain

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestRefusalTexts(t *testing.T) {
	for err, code := range map[error]string{
		ErrCapacity:            "TASK_CAPACITY_REACHED",
		ErrDuplicate:           "LIVE_TASK_IDENTITY_DUPLICATE",
		ErrOccupied:            "LIVE_TASK_REGISTRY_NOT_EMPTY",
		ErrConversationValue:   "live task value is not storable",
		ErrRevision:            "live task revision is exhausted",
		ErrConversationMissing: "TASK_NOT_FOUND",
		ErrIdle:                "TASK_NOT_RUNNING",
		ErrStale:               "live task admission was replaced",
	} {
		if err.Error() != code {
			t.Errorf("%v, want %s", err, code)
		}
	}
}

func TestEveryReasonWroteNothing(t *testing.T) {
	for _, why := range []*failure.Error{
		ErrSettings, ErrTaskReview, ErrAccountUnverified, ErrWorkspaceMissing, ErrWorkspaceUnidentified, ErrReadPending, ErrAttachmentPending,
		ErrReadAbsent, ErrAttachmentAbsent, ErrReadExpired, ErrAttachmentExpired,
		ErrAttachmentType, ErrAttachmentSize, ErrAttachmentMissing, ErrAttachmentSelection, ErrAttachmentStaging,
	} {
		if why.Kind() != failure.Refused {
			t.Error(why.Code())
		}
	}
}

func TestARefusalSaysItsCodeAndKeepsItsCause(t *testing.T) {
	cause := errors.New("cause")
	var err error = &TurnRefusal{
		Code: "code",
		Err:  cause,
	}
	if err.Error() != "code" || !errors.Is(err, cause) {
		t.Fatal(err)
	}
}
