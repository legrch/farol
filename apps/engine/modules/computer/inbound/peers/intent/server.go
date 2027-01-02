// Package intent publishes Computer's read intents to the owner of the
// read-only ChatGPT task: one preview is admitted, approved, resolved, promoted
// or withdrawn in process. It maps values only, and it is not registered with
// desktop IPC or any tool.
//
// A failure of kind failure.Refused changed nothing. Every other failure leaves
// the outcome unknown and must not be followed by a second attempt, save a
// withdrawal, which may be asked again.
package intent

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

// errAbsent refuses a call to a contract without its service.
var errAbsent = failure.New(failure.Refused, "COMPUTER_ADMISSION_REFUSED")

// owner is what this contract asks of the read intent service.
type owner interface {
	Available() bool
	AdmitIntent(context.Context, intentsvc.AdmitIntentCommand) (*intentsvc.AdmitIntentResult, error)
	ApproveIntent(context.Context, intentsvc.ApproveIntentCommand) (*intentsvc.ApproveIntentResult, error)
	For(func() (peerport.IntentCatalogue, error), func(intent.Capture) bool) intentsvc.Resolver
	PromoteIntent(context.Context, intentsvc.PromoteIntentCommand) (*intentsvc.PromoteIntentResult, error)
	WithdrawIntent(context.Context, intentsvc.WithdrawIntentCommand) error
}

// Server is the read intents of one launch root.
type Server struct {
	owner owner
}

// New publishes the service that also admits every other preview of the root.
func New(service owner) *Server {
	if service == nil || !service.Available() {
		return &Server{}
	}
	return &Server{owner: service}
}

// Receipt names one admitted preview exactly as it was admitted.
type Receipt struct {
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

// Publication is the owner's publication an admission uses up.
type Publication struct {
	Fence              string
	StoreRevision      string
	SettingsRevision   string
	Generation         string
	ApprovalDigest     string
	PublishOperationID string
}

// AdmitRequest asks for one preview of a fresh Task and Turn over one workspace.
// Digest is that of the whole request.
type AdmitRequest struct {
	OperationID string
	Publication Publication
	SessionID   string
	TaskID      string
	TurnID      string
	WorkspaceID string
	Digest      string
}

type AdmitResponse struct {
	Receipt Receipt
}

// Admit admits one preview.
func (c *Server) Admit(ctx context.Context, request AdmitRequest) (*AdmitResponse, error) {
	if c == nil || c.owner == nil {
		return nil, errAbsent
	}
	out, err := c.owner.AdmitIntent(ctx, intentsvc.AdmitIntentCommand{
		OperationID:  request.OperationID,
		Publication:  identity.Publication(request.Publication),
		SessionID:    request.SessionID,
		TaskID:       request.TaskID,
		TurnID:       request.TurnID,
		WorkspaceIDs: []string{request.WorkspaceID},
		Digest:       request.Digest,
	})
	if err != nil {
		return nil, classified(err)
	}
	return &AdmitResponse{Receipt: Receipt(out.Receipt)}, nil
}

// ApproveRequest is the owner's explicit confirmation of an observed account.
type ApproveRequest struct {
	OperationID           string
	Receipt               Receipt
	ConfirmedPrincipalKey string
	State                 string
	Source                string
	PrincipalKey          string
	ObservedAtMillis      uint64
	ExpiresAtMillis       uint64
}

type ApproveResponse struct{}

// Approve records the confirmation for this preview only.
func (c *Server) Approve(ctx context.Context, request ApproveRequest) (*ApproveResponse, error) {
	if c == nil || c.owner == nil {
		return nil, errAbsent
	}
	_, err := c.owner.ApproveIntent(ctx, intentsvc.ApproveIntentCommand{
		OperationID: request.OperationID,
		Receipt:     intent.Receipt(request.Receipt),
		Confirmation: intentsvc.Confirmation{
			ConfirmedPrincipalKey: request.ConfirmedPrincipalKey,
			State:                 request.State,
			Source:                request.Source,
			PrincipalKey:          request.PrincipalKey,
			ObservedAtMillis:      strconv.FormatUint(request.ObservedAtMillis, 10),
			ExpiresAtMillis:       strconv.FormatUint(request.ExpiresAtMillis, 10),
		},
	})
	if err != nil {
		return nil, classified(err)
	}
	return &ApproveResponse{}, nil
}

type WithdrawRequest struct {
	OperationID string
	Receipt     Receipt
}

type WithdrawResponse struct{}

// Withdraw closes a preview that was never promoted. A failure says nothing of
// an earlier withdrawal, so none of them is named a refusal. A repeat with a new
// operation ID withdraws nothing twice: a known withdrawal is answered as done.
func (c *Server) Withdraw(ctx context.Context, request WithdrawRequest) (*WithdrawResponse, error) {
	if c == nil || c.owner == nil {
		return nil, errAbsent
	}
	if err := c.owner.WithdrawIntent(ctx, intentsvc.WithdrawIntentCommand{
		OperationID: request.OperationID,
		Receipt:     intent.Receipt(request.Receipt),
	}); err != nil {
		return nil, err
	}
	return &WithdrawResponse{}, nil
}

// classified names a known refusal by its kind and keeps every other error.
func classified(err error) error {
	var refusal domain.IntentRefusal
	if errors.As(err, &refusal) {
		return failure.Wrap(failure.Refused, refusal.Error(), err)
	}
	return err
}
