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
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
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
	Admit(context.Context, intent.AdmitRequest) (*intent.AdmitResponse, error)
	Approve(context.Context, intent.ApproveRequest) (*intent.ApproveResponse, error)
	Resolve(context.Context, intent.ResolveRequest) (*intent.ResolveResponse, error)
	Promote(context.Context, intent.PromoteRequest) (*intent.PromoteResponse, error)
	Withdraw(context.Context, intent.WithdrawRequest) (*intent.WithdrawResponse, error)
}

// Read reads one file over the route that the admission installed.
type Read func(context.Context, workspace.ReadRequest) (*workspace.ReadResponse, error)

// Client is Chat's read intents over the Computer contract.
type Client struct {
	computer contract
	read     Read
	newID    func() (string, error)
}

var _ peer.ReadIntents = (*Client)(nil)

// New adapts the contract. read must check the installed route's own fence.
func New(owner contract, fetched Read, newID func() (string, error)) *Client {
	return &Client{computer: owner, read: fetched, newID: newID}
}

func (p *Client) Admit(ctx context.Context, admission peer.ReadAdmission) (peer.ReadReceipt, error) {
	out, err := p.computer.Admit(ctx, intent.AdmitRequest{OperationID: admission.OperationID, Publication: intent.Publication(admission.Publication),
		SessionID: admission.SessionID, TaskID: admission.TaskID, TurnID: admission.TurnID, WorkspaceID: admission.Workspace, Digest: admission.Digest})
	if err != nil {
		return peer.ReadReceipt{}, err
	}
	return peer.ReadReceipt(out.Receipt), nil
}

// Read asks for the whole file. The receipt's counters were minted by the
// admission as decimals.
func (p *Client) Read(ctx context.Context, receipt peer.ReadReceipt, folder, path string) (peer.ReadFile, error) {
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

func (p *Client) Approve(ctx context.Context, operation string, receipt peer.ReadReceipt, principal string, seen approval.AccountObservation) error {
	_, err := p.computer.Approve(ctx, intent.ApproveRequest{OperationID: operation, Receipt: intent.Receipt(receipt), ConfirmedPrincipalKey: principal,
		State: seen.State, Source: seen.Source, PrincipalKey: seen.PrincipalKey, ObservedAtMillis: seen.ObservedAtMillis, ExpiresAtMillis: seen.ExpiresAtMillis})
	return err
}

func (p *Client) Resolve(ctx context.Context, operation string, receipt peer.ReadReceipt, digest [32]byte, choose func(string) (selection.Capture, error)) (selection.Capture, error) {
	out, err := p.computer.Resolve(ctx, intent.ResolveRequest{OperationID: operation, Receipt: intent.Receipt(receipt), Digest: digest,
		Select: func(account string) (*intent.Capture, error) {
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

func (p *Client) Promote(ctx context.Context, operation string, receipt peer.ReadReceipt, capture selection.Capture, prompt string) (read.Turn, bool, error) {
	out, err := p.computer.Promote(ctx, intent.PromoteRequest{OperationID: operation, Receipt: intent.Receipt(receipt), Capture: given(capture), Prompt: prompt})
	if err != nil {
		var refused *failure.Error
		busy := errors.As(err, &refused) && refused.Kind() == failure.Refused && refused.Code() == busyCode
		return read.Turn{}, busy, err
	}
	return read.Turn{HandleID: out.HandleID, Binding: turn.TurnBinding(out.Binding)}, false, nil
}

func (p *Client) Withdraw(ctx context.Context, operation string, receipt peer.ReadReceipt) error {
	_, err := p.computer.Withdraw(ctx, intent.WithdrawRequest{OperationID: operation, Receipt: intent.Receipt(receipt)})
	return err
}

func given(c selection.Capture) intent.Capture {
	r := c.Resolution
	return intent.Capture{Selection: intent.Selection(c.Selection), Required: intent.Controls(c.Required),
		Resolution: intent.Resolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode,
			Resolved: intent.Selection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID}}
}

func taken(c intent.Capture) selection.Capture {
	r := c.Resolution
	return selection.Capture{Selection: selection.Selection(c.Selection), Required: selection.RequiredControls(c.Required),
		Resolution: selection.ModelResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode,
			Resolved: selection.Selection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID}}
}
