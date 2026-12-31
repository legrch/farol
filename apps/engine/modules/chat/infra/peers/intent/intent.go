// Package intent adapts Computer's published read intents to Chat's ReadIntents
// port: the read-only task admits, reads, approves, promotes and withdraws in
// process, with no round trip over the desktop. It maps values only.
package intent

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	domainread "github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	domainturn "github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	computer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

// busyCode is Computer's refusal of a promotion that Chat's own writer held off.
const busyCode = "CHAT_LIFECYCLE_BUSY"

// excludedCode is told of a file under a path that the owner excluded.
const excludedCode = "WORKSPACE_PATH_EXCLUDED"

// errCrossed: the file that came back is not the one that was asked for.
var errCrossed = errors.New("crossed_computer_result")

// contract is the published Computer surface this peer uses. Tests supply a
// labelled double; production passes the actual *computer.Contract.
type contract interface {
	Admit(context.Context, computer.AdmitRequest) (*computer.AdmitResponse, error)
	Approve(context.Context, computer.ApproveRequest) (*computer.ApproveResponse, error)
	Resolve(context.Context, computer.ResolveRequest) (*computer.ResolveResponse, error)
	Promote(context.Context, computer.PromoteRequest) (*computer.PromoteResponse, error)
	Withdraw(context.Context, computer.WithdrawRequest) (*computer.WithdrawResponse, error)
}

// Read reads one file over the route that the admission installed.
type Read func(context.Context, workspace.ReadRequest) (*workspace.ReadResponse, error)

// Peer is Chat's read intents over the Computer contract.
type Peer struct {
	computer contract
	read     Read
	newID    func() (string, error)
}

var _ peer.ReadIntents = (*Peer)(nil)

// New adapts the contract. read must check the installed route's own fence.
func New(owner contract, fetched Read, newID func() (string, error)) *Peer {
	return &Peer{computer: owner, read: fetched, newID: newID}
}

func (p *Peer) Admit(ctx context.Context, admission peer.ReadAdmission) (peer.ReadReceipt, error) {
	out, err := p.computer.Admit(ctx, computer.AdmitRequest{OperationID: admission.OperationID, Publication: computer.Publication(admission.Publication),
		SessionID: admission.SessionID, TaskID: admission.TaskID, TurnID: admission.TurnID, WorkspaceID: admission.Workspace, Digest: admission.Digest})
	if err != nil {
		return peer.ReadReceipt{}, err
	}
	return peer.ReadReceipt(out.Receipt), nil
}

// Read asks for the whole file. The receipt's counters were minted by the
// admission as decimals.
func (p *Peer) Read(ctx context.Context, receipt peer.ReadReceipt, folder, path string) (peer.ReadFile, error) {
	call, err := p.newID()
	if err != nil {
		return peer.ReadFile{}, err
	}
	epoch, _ := strconv.ParseUint(receipt.TaskEpoch, 10, 64)
	generation, _ := strconv.ParseUint(receipt.Generation, 10, 64)
	request := workspace.ReadRequest{OwnerID: receipt.OwnerID, SessionID: receipt.SessionID, TaskID: receipt.TaskID, TaskEpoch: epoch,
		ParticipantID: receipt.ParticipantID, TurnID: receipt.TurnID, Generation: generation, CallID: call, WorkspaceID: folder, RelativePath: path}
	out, err := p.read(ctx, request)
	if err != nil {
		var refused *workspace.Failure
		if errors.As(err, &refused) && refused.Retry == "never" {
			if refused.Excluded {
				return peer.ReadFile{}, failure.Wrap(failure.Refused, excludedCode, err)
			}
			return peer.ReadFile{}, failure.Wrap(failure.Refused, refused.Code, err)
		}
		return peer.ReadFile{}, err
	}
	// A file of another call is never disclosed.
	if out == nil || out.TaskID != request.TaskID || out.TurnID != request.TurnID || out.CallID != call || out.WorkspaceID != folder || out.RelativePath != path {
		return peer.ReadFile{}, errCrossed
	}
	return peer.ReadFile{Text: out.Text, Bytes: out.Bytes}, nil
}

func (p *Peer) Approve(ctx context.Context, operation string, receipt peer.ReadReceipt, principal string, seen approval.AccountObservation) error {
	_, err := p.computer.Approve(ctx, computer.ApproveRequest{OperationID: operation, Receipt: computer.Receipt(receipt), ConfirmedPrincipalKey: principal,
		State: seen.State, Source: seen.Source, PrincipalKey: seen.PrincipalKey, ObservedAtMillis: seen.ObservedAtMillis, ExpiresAtMillis: seen.ExpiresAtMillis})
	return err
}

func (p *Peer) Resolve(ctx context.Context, operation string, receipt peer.ReadReceipt, digest [32]byte, choose func(string) (selection.Capture, error)) (selection.Capture, error) {
	out, err := p.computer.Resolve(ctx, computer.ResolveRequest{OperationID: operation, Receipt: computer.Receipt(receipt), Digest: digest,
		Select: func(account string) (*computer.Capture, error) {
			chosen, err := choose(account)
			if err != nil {
				return nil, err
			}
			capture := given(chosen)
			return &capture, nil
		}})
	if err != nil {
		return selection.Capture{}, err
	}
	return taken(out.Capture), nil
}

func (p *Peer) Promote(ctx context.Context, operation string, receipt peer.ReadReceipt, capture selection.Capture, prompt string) (domainread.Turn, bool, error) {
	out, err := p.computer.Promote(ctx, computer.PromoteRequest{OperationID: operation, Receipt: computer.Receipt(receipt), Capture: given(capture), Prompt: prompt})
	if err != nil {
		var refused *failure.Error
		busy := errors.As(err, &refused) && refused.Kind() == failure.Refused && refused.Code() == busyCode
		return domainread.Turn{}, busy, err
	}
	return domainread.Turn{HandleID: out.HandleID, Binding: domainturn.TurnBinding(out.Binding)}, false, nil
}

func (p *Peer) Withdraw(ctx context.Context, operation string, receipt peer.ReadReceipt) error {
	_, err := p.computer.Withdraw(ctx, computer.WithdrawRequest{OperationID: operation, Receipt: computer.Receipt(receipt)})
	return err
}

func given(c selection.Capture) computer.Capture {
	r := c.Resolution
	return computer.Capture{Selection: computer.Selection(c.Selection), Required: computer.Controls(c.Required),
		Resolution: computer.Resolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode,
			Resolved: computer.Selection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID}}
}

func taken(c computer.Capture) selection.Capture {
	r := c.Resolution
	return selection.Capture{Selection: selection.Selection(c.Selection), Required: selection.RequiredControls(c.Required),
		Resolution: selection.ModelResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode,
			Resolved: selection.Selection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID}}
}
