package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

// ReadReceipt names one read intent that Computer admitted, exactly as it was
// admitted. It is a name: it grants nothing.
type ReadReceipt struct {
	OwnerID, SessionID, TaskID, TaskEpoch, ParticipantID, TurnID, Generation string
	OperationID, StoreRevision                                               string
}

// ReadPublication is the publication of the approved folders that one admission
// uses up.
type ReadPublication struct {
	Fence, StoreRevision, SettingsRevision, Generation, ApprovalDigest, PublishOperationID string
}

// ReadAdmission asks for the intent of one preview over one folder.
type ReadAdmission struct {
	OperationID                          string
	Publication                          ReadPublication
	SessionID, TaskID, TurnID, Workspace string
	Digest                               string
}

// ReadFile is the text of one file as the intent may read it.
type ReadFile struct {
	Text  string
	Bytes uint64
}

// ReadCapture is the one resolved model of a preview.
type ReadCapture struct {
	Selection  selection.Selection
	Resolution selection.ModelResolution
	Required   selection.RequiredControls
}

// ReadTurn is the queued turn of a promoted preview. It is not sent.
type ReadTurn struct {
	HandleID string
	Binding  ReadBinding
}

// ReadBinding is the identity of a promoted turn.
type ReadBinding struct {
	ProfileID, BackendGeneration, OwnerID, SessionID, TaskID string
	TaskEpoch                                                uint64
	ParticipantID, TurnID, OperationID                       string
	TurnGeneration                                           uint64
}

// ReadIntents is what Chat asks of Computer for one read-only task. A failure of
// kind failure.Refused changed nothing; any other one may have, and is never
// asked again. Every effect names an operation of its own.
type ReadIntents interface {
	Admit(ctx context.Context, admission ReadAdmission) (ReadReceipt, error)
	// Read reads one file. Its failure carries the code of the refusal.
	Read(ctx context.Context, receipt ReadReceipt, workspace, path string) (ReadFile, error)
	Approve(ctx context.Context, operation string, receipt ReadReceipt, principal string, seen approval.AccountObservation) error
	// Resolve asks choose at most once, for the approved account.
	Resolve(ctx context.Context, operation string, receipt ReadReceipt, digest [32]byte, choose func(account string) (ReadCapture, error)) (ReadCapture, error)
	// Promote reports busy where Chat's writer held it off and nothing changed.
	Promote(ctx context.Context, operation string, receipt ReadReceipt, capture ReadCapture, prompt string) (turn ReadTurn, busy bool, err error)
	Withdraw(ctx context.Context, operation string, receipt ReadReceipt) error
}
