package port

import (
	"context"

	"github.com/legrch/farol/modules/task/domain/task"
)

// ProfileSelection is the trusted provider selection a lifetime is bound to.
// Implementations are comparable values: equality is exact selection equality.
type ProfileSelection interface {
	Binding() task.Binding
	// Follows reports whether a follow-up dispatch was independently qualified.
	Follows() bool
}

// ProfileClient is one original lazy provider client. Implementations are
// comparable handles of that exact object, never of its selection or an ID.
type ProfileClient interface {
	Close(context.Context) error
}

// ProfileClients constructs an inert client with its fixed grant and dispatch
// guards. A client may be returned together with an error.
type ProfileClients interface {
	Open(ProfileSelection, func(context.Context, task.Binding) error, func(context.Context, task.Intent) error) (ProfileClient, error)
}

// ProfileOwner is the one journal owner of a Task ID. Implementations are
// comparable handles of that exact owner.
type ProfileOwner interface {
	Select(CurrentBinding) (SelectedJournal, error)
}

// ProfileJournal is the already qualified Task journal of one lifetime.
type ProfileJournal interface {
	Owner(taskID string) (ProfileOwner, error)
	// Unreadable is AdmissionJournal's: no new turn can ever work over it.
	Unreadable() bool
	Close() error
}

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

// ProfileGate serializes retained state. Production supplies a mutex.
type ProfileGate interface {
	Lock()
	Unlock()
}

// ProfileFlag is the closed state, which is read without the gate.
type ProfileFlag interface {
	Load() bool
	Store(bool)
}

// ProfileBuild composes one turn's runtime over the retained route and original
// client and returns its control facade, which the lifetime keeps opaque.
type ProfileBuild func(SelectedJournal, ProfileClient, Authority) (any, error)

// ProfileTurn is a trusted turn selection, never a renderer or wire body.
type ProfileTurn struct {
	Scope      CurrentBinding
	Selection  ProfileSelection
	Authority  Authority
	Delivery   Delivery
	Parent     task.Parent
	ChatHandle string
}

// ProfileSurface publishes a selected turn and returns its opaque address.
type ProfileSurface func(context.Context, ProfileTurn) (string, error)

// ProfileAuthority is the parent-independent part of Authority, which stays
// fixed across the follow-up turns of one selection.
type ProfileAuthority interface {
	Resolve(context.Context, Selection) (task.Binding, error)
	Recheck(context.Context, task.Binding) error
}

// ProfilePublication is a live publication a current selection follows. Every
// read of it asks available first.
type ProfilePublication interface {
	Follow(ctx context.Context, available func(context.Context) error) (ProfileSelection, func() (ProfileAuthority, error), error)
}

// ProfileSeal is one observation of the publication a selected read is claimed
// from. Source, Snapshot and Selected are comparable and together seal the slot.
type ProfileSeal struct {
	Selection                  ProfileSelection
	Source, Snapshot, Selected any
	// Authority builds the fresh check over the sealed snapshot. The fence
	// refuses a withdrawn lifetime around every current read.
	Authority func(fence func(context.Context) error) (func(context.Context, task.Binding) error, error)
	// Reader composes the one sealed reader over the retained original client.
	Reader func(ProfileClient, func(context.Context, task.Binding) error) (any, error)
}

// ProfileSource reads an existing publication once per call.
type ProfileSource interface {
	Seal(context.Context) (ProfileSeal, error)
}
