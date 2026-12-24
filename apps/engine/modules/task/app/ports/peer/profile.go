package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ProfileParent reads the actual initiating Chat turn on every call.
type ProfileParent interface {
	RecheckParent(context.Context, task.Parent) error
}

// ProfileChatBinding is Task's independent projection of a Chat turn's identity.
type ProfileChatBinding struct {
	ProfileID, BackendGeneration, OwnerID, SessionID, TaskID string
	TaskEpoch                                                uint64
	ParticipantID, TurnID, OperationID                       string
	TurnGeneration                                           uint64
}

// ProfileChat is one retained Chat turn. Admission captures the current-owner
// projection of that exact conversation; its result selects a parent on it.
type ProfileChat struct {
	Binding   ProfileChatBinding
	Admission func() (func(task.Parent) (ProfileParent, error), error)
}

// ProfileChats is the trusted Chat registry of the same backend.
type ProfileChats func(handle string) (ProfileChat, error)
