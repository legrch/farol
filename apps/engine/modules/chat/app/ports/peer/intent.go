package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

// ReadReceipt names one read intent that Computer admitted, exactly as it was
// admitted. It is a name: it grants nothing.
type ReadReceipt struct {
	OwnerID       string
	SessionID     string
	TaskID        string
	TaskEpoch     string
	ParticipantID string
	TurnID        string
	Generation    string
	OperationID   string
	StoreRevision string
}

// ReadAdmission asks for the intent of one preview over one folder.
type ReadAdmission struct {
	OperationID string
	Publication read.Publication
	SessionID   string
	TaskID      string
	TurnID      string
	Workspace   string
	Digest      string
}

// ReadFile is the text of one file as the intent may read it.
type ReadFile struct {
	Text  string
	Bytes uint64
}

// ReadIntents is what Chat asks of Computer for one read-only task. A failure of
// kind failure.Refused changed nothing; any other one may have, and is never
// asked again. Every effect names an operation of its own.
type ReadIntents interface {
	Admit(ctx context.Context, admission ReadAdmission) (ReadReceipt, error)
	// Read reads one file. Its failure carries the code of the refusal.
	Read(context.Context, ReadParams) (ReadFile, error)
	Approve(context.Context, ApproveParams) error
	// Resolution consults the approved account at most once.
	Resolve(context.Context, ResolveParams, func(string) (selection.Capture, error)) (selection.Capture, error)
	// Promote reports busy where Chat's writer held it off and nothing changed.
	Promote(context.Context, PromoteParams) (*PromoteResult, error)
	Withdraw(context.Context, WithdrawParams) error
}

type ReadParams struct {
	Receipt   ReadReceipt
	Workspace string
	Path      string
}

type ApproveParams struct {
	Operation string
	Receipt   ReadReceipt
	Principal string
	Seen      approval.AccountObservation
}

type ResolveParams struct {
	Operation string
	Receipt   ReadReceipt
	Digest    [32]byte
}

type PromoteParams struct {
	Operation string
	Receipt   ReadReceipt
	Capture   selection.Capture
	Prompt    string
}

type PromoteResult struct {
	Turn read.Turn
	Busy bool
}

type WithdrawParams struct {
	Operation string
	Receipt   ReadReceipt
}
