package process

import (
	"context"
	"errors"
	"slices"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// ReadQuery reads one connector process's output window.
type ReadQuery struct {
	OperationID string
	Handle      string
	Window      process.Window
}

// ReadResult is one output window.
type ReadResult struct {
	Reading *process.Reading
}

// Read observes the original attempt through a fresh READ lease, or the
// stored original result when this root holds no record of the operation.
func (on Slotted) Read(ctx context.Context, q ReadQuery) (*ReadResult, error) {
	c := on.c
	if !c.valid(q.OperationID) {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	lease, err := on.lease(ctx)
	if err != nil {
		return nil, err
	}
	found, err := c.d.Commands.FindCommand(capabilityport.FindCommandParams{
		Operation: q.OperationID,
		Reader:    lease,
	})
	if err != nil {
		return nil, err
	}
	switch {
	case found.Missing:
		return c.cold(ctx, lease, q, found)
	case found.Stored != nil:
		return c.stored(ctx, found, q)
	}
	return observed(found.Process.Read(ctx, capabilityport.ProcessReadParams{
		Reader:    found.Reader,
		Workspace: found.Workspace,
		Handle:    q.Handle,
		Window:    q.Window,
	}))
}

// cold looks up a stored result. It belongs only to an already admitted
// qualified root lifetime whose original operation is absent. No disk result
// can clear a retained owner, claim a new operation, renew its execution,
// settle retirement, or reconstruct a child. The fixed original seal selects
// the physical workspace; a request supplies no roots or callbacks.
func (c *Service) cold(ctx context.Context, lease *readLease, q ReadQuery, found *capabilityport.FindCommandResult) (*ReadResult, error) {
	if !c.d.Commands.Ready() || lease == nil || ctx == nil || c.d.Observe == nil ||
		!c.valid(q.OperationID) || !c.valid(q.Handle) || !q.Window.Valid(true) {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	operation := q.OperationID
	current := found.Reader
	// Gate internal journal IO by the current authenticated READ lifetime.
	// Full original-path and fresh physical authority checks follow the sealed
	// load, before any output or retained metadata may leave the root.
	if err := current.Check(ctx); err != nil {
		return nil, err
	}
	scope := lease.ConnectorScope()
	identity := mutation.Identity{
		Scope:       mutation.ScopeConnector,
		OperationID: operation,
		OwnerID:     scope.OwnerID,
		ProfileID:   scope.Host.ProfileID,
		ComputerID:  scope.ComputerID,
	}
	result, err := found.Journal.LoadProcessTerminal(ctx, repoport.LoadProcessTerminalParams{
		Identity: identity,
		Client:   scope.Host.Client,
	})
	if currentErr := current.Check(ctx); currentErr != nil {
		return nil, currentErr
	}
	if err != nil {
		var other repoport.OtherKind
		if errors.As(err, &other) && other.ForeignTo(scope.Host.Client) {
			return nil, refuse("PROCESS_RESULT_UNAVAILABLE")
		}
		return nil, uncertain()
	}
	if result == nil || result.Scope.Host.Client != scope.Host.Client || !result.Scope.BelongsTo(scope.ConnectionID) {
		return nil, refuse("PROCESS_RESULT_UNAVAILABLE")
	}
	if !result.Valid() || result.Intent.OperationID != operation ||
		result.Scope.OwnerID != identity.OwnerID || result.Scope.Host.ProfileID != identity.ProfileID || result.Scope.ComputerID != identity.ComputerID {
		return nil, uncertain()
	}
	var workspace clientport.ObservationWorkspace
	if !result.Intent.Seal.Full {
		workspace, err = c.d.Observe.Observe(result.Intent.Seal)
		if err != nil || workspace == nil {
			return nil, refuse("PROCESS_UNAVAILABLE")
		}
	}
	reader, err := c.d.Engine.Retained(capabilityport.ProcessRetainedParams{
		Result:    *result,
		State:     result.State(),
		Reader:    current,
		Workspace: workspace,
	})
	if err != nil {
		return nil, err
	}
	return observed(reader.Read(ctx, capabilityport.RetainedProcessReadParams{
		Handle: q.Handle,
		Window: q.Window,
	}))
}

// stored reads a released command from the store under the same READ
// authority. The facts are the ones held, and the store gives only the chunks
// this window needs, which must be the published ones: a store that cannot give
// them back is an unknown outcome, never other or empty output.
func (c *Service) stored(ctx context.Context, found *capabilityport.FindCommandResult, q ReadQuery) (*ReadResult, error) {
	operation, kept, workspace, current := q.OperationID, found.Stored, found.Workspace, found.Reader
	facts := kept.Facts
	if workspace == nil && !facts.Intent.Seal.Full {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	if err := current.Check(ctx); err != nil {
		return nil, err
	}
	reader, err := c.d.Engine.Retained(capabilityport.ProcessRetainedParams{
		Result:    facts,
		State:     kept.State,
		Reader:    current,
		Workspace: workspace,
	})
	if err != nil {
		return nil, err
	}
	// A request that names no part of this result does not reach the store.
	window, err := reader.Select(capabilityport.SelectParams{
		Handle: q.Handle,
		Window: q.Window,
	})
	if err != nil {
		return nil, process.Refused(err)
	}
	published := facts.Observation
	stdout := process.WindowChunks("stdout", kept.Stdout, published.StdoutBytes, window.StdoutOffset)
	stderr := process.WindowChunks("stderr", kept.Stderr, published.StderrBytes, window.StderrOffset)
	chosen := slices.Concat(stdout, stderr)
	loaded, err := found.Journal.LoadProcessOutput(ctx, repoport.LoadProcessOutputParams{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeConnector,
			OperationID: operation,
			OwnerID:     facts.Scope.OwnerID,
			ProfileID:   facts.Scope.Host.ProfileID,
			ComputerID:  facts.Scope.ComputerID,
		},
		Digest: kept.Publication,
		Chunks: chosen,
	})
	if currentErr := current.Check(ctx); currentErr != nil {
		return nil, currentErr
	}
	if err != nil || len(loaded) != len(chosen) {
		return nil, uncertain()
	}
	out, outHeld := process.WindowOf(stdout, loaded[:len(stdout)], published.StdoutBytes, window.StdoutOffset)
	errs, errsHeld := process.WindowOf(stderr, loaded[len(stdout):], published.StderrBytes, window.StderrOffset)
	if !outHeld || !errsHeld {
		return nil, uncertain()
	}
	return observed(reader.Answer(ctx, capabilityport.AnswerParams{
		Window: window,
		Stdout: out,
		Stderr: errs,
	}))
}

// observed maps one engine read to its answer. Facts that do not
// allow the state they are answered with are an unknown outcome.
func observed(out *process.Reading, err error) (*ReadResult, error) {
	if err != nil {
		return nil, process.Refused(err)
	}
	if out == nil {
		return nil, &domain.ProcessFailure{
			Code:    "PROCESS_OBSERVATION_UNKNOWN",
			Unknown: true,
		}
	}
	if !out.Observation.Consistent(out.State) {
		return nil, uncertain()
	}
	return &ReadResult{Reading: out}, nil
}

// ObserveOver observes the physical workspace of one original seal through the
// native observer open builds over that workspace's identity.
func ObserveOver[W clientport.ObservationWorkspace](open func(clientport.ObservedWorkspace) (W, error)) clientport.ObservationSource {
	return observer[W]{open: open}
}

type observer[W clientport.ObservationWorkspace] struct {
	open func(clientport.ObservedWorkspace) (W, error)
}

func (o observer[W]) Observe(seal process.Seal) (clientport.ObservationWorkspace, error) {
	return o.open(clientport.ObservedWorkspace{
		WorkspaceID:  seal.WorkspaceID,
		Root:         seal.Root,
		RootIdentity: seal.RootIdentity,
	})
}
