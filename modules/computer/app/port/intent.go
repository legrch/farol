package port

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/connector"
)

// A read intent is one admitted preview of the Chat owner: it may read through
// Computer before anything is sent. These are its values and the ports of its
// owner. Every value is comparable where the owner compares replays.

// IntentReceipt is the admission receipt exactly as it was returned. It selects
// a captured preview only by comparison and never creates one.
type IntentReceipt struct {
	OwnerID, SessionID, TaskID, TaskEpoch, ParticipantID, TurnID, Generation string
	OperationID, StoreRevision                                               string
}

// IntentBinding is the Chat identity of one preview and of its turns.
type IntentBinding struct {
	ProfileID, BackendGeneration, OwnerID, SessionID, TaskID string
	TaskEpoch                                                uint64
	ParticipantID, TurnID, OperationID                       string
	TurnGeneration                                           uint64
}

// IntentSelection is one model selection.
type IntentSelection struct {
	Provider, Alias, AccountID, ModelID, Effort, Mode string
	ToolsEnabled                                      bool
	ConnectorID, ConnectorGrantID                     string
}

// IntentResolution records how a requested selection was resolved.
type IntentResolution struct {
	RequestedAlias, RequestedExecutor, RequestedEffort, RequestedMode string
	Resolved                                                          IntentSelection
	ConfigSHA256, TranslationID                                       string
}

// IntentControls names the controls a selection requires.
type IntentControls struct{ Model, Effort, Mode, Connector bool }

// IntentCapture is the one resolved selection of a preview.
type IntentCapture struct {
	Selection  IntentSelection
	Resolution IntentResolution
	Required   IntentControls
}

// IntentPromotion is the explicit Send of a preview.
type IntentPromotion struct {
	Selection  IntentSelection
	Resolution IntentResolution
	Required   IntentControls
	Prompt     string
}

// IntentHandle names the retained turn of a promoted preview.
type IntentHandle struct {
	ID      string
	Binding IntentBinding
}

// IntentRequest is the model a host asks for; an absent field takes the
// configured default.
type IntentRequest struct{ Harness, Model, Effort, Mode *string }

// IntentObservation is a detached account fact, never a grant or an approval.
type IntentObservation struct {
	State, Source, PrincipalKey       string
	ObservedAtMillis, ExpiresAtMillis uint64
}

// IntentRefusal is a known refusal: nothing was granted, sent or changed. Every
// other error of a read intent leaves its outcome unknown.
type IntentRefusal string

func (r IntentRefusal) Error() string { return string(r) }

// IntentClock reads wall-clock milliseconds for account approvals.
type IntentClock interface{ NowMillis() uint64 }

// IntentCatalogue resolves one trusted host's configured models.
type IntentCatalogue interface {
	Resolve(IntentRequest, string) (*IntentCapture, error)
}

// IntentChat admits previews in the Chat owner.
type IntentChat interface {
	// Admit returns no owner with an error.
	Admit(context.Context, IntentBinding, string) (IntentOwner, error)
}

// IntentOwner is the one Chat owner of an admitted preview.
type IntentOwner interface {
	// Current is the owner's admission guard.
	Current() (CurrentTaskAdmission, error)
	// Account opens a private one-shot approval owner for the preview.
	Account(IntentClock) (IntentAccount, error)
	// Promote turns the preview into a staged turn whose every Send is
	// authorized by the callback. It returns no turn with an error, and an
	// IntentRefusal when Chat stayed busy, so that nothing was captured.
	Promote(context.Context, IntentPromotion, func(context.Context, IntentSend) error) (IntentTurn, error)
	Withdraw(context.Context) error
}

// IntentAccount is one private account approval owner. Its grant never leaves
// it and cannot be rebuilt from identifiers.
type IntentAccount interface {
	Approve(context.Context, string, uint64, IntentObservation) error
	Revoke(context.Context, uint64) (uint64, error)
	// Guard reads the Send's account facts now and returns the admission that
	// checks the grant and then the exact Send.
	Guard(context.Context, IntentSend) (CurrentTaskAdmission, error)
}

// IntentSend is the live dispatch capability of one Send.
type IntentSend interface {
	CurrentTaskAdmission
	AccountSnapshot(context.Context) (*IntentObservation, error)
}

// IntentTurn is a promoted turn. It is staged: Chat does not queue it, and it
// cannot Send, before Confirm.
type IntentTurn interface {
	// Retain registers the turn under id with a check ahead of every Send.
	Retain(string, func(context.Context) error) IntentHandle
	// Confirm queues the staged turn and holds Chat's writer until live answers:
	// true publishes the turn, false cancels it before any preparation could
	// reserve it. live must not call into Chat. The context bounds only the wait
	// for the writer. An error leaves the outcome unknown.
	Confirm(ctx context.Context, live func() bool) error
}

// IntentRoot is the root publication state as read intents use it. The
// composition root owns its gates; each method names what the caller holds.
type IntentRoot interface {
	// Known is the published record; the caller holds the root state gate.
	Known() (connector.Publication, authority.Approval, bool)
	// Unknown is the root's uncertainty; the caller holds the root state gate.
	Unknown() bool
	// Retiring is the root's retirement; the caller holds the effects gate.
	Retiring() bool
	Inactive(uint64) bool
	Active(uint64) bool
	Admission(uint64, CurrentTaskAdmission) CurrentTaskAdmission
	Commit(uint64, bool, func()) error
	Poison()
}

// IntentStore is the access Store as a read admission uses it.
type IntentStore interface {
	Status(context.Context) (ApprovalStatus, error)
	Admit(context.Context, uint64, authority.Admission, authority.ParticipantAdmission) (*authority.Participant, error)
}

// IntentIssuer reissues time under one sealed ceiling.
type IntentIssuer interface {
	Admit(context.Context, authority.Capability) (ExecutionAccessRepository, error)
}

// IntentRoute is the route the composition root selected for one admission.
// Install publishes it and runs only inside the admission's commit.
type IntentRoute struct {
	Access  AccessRepository
	Issuer  IntentIssuer
	Clock   Clock
	Install func()
}
