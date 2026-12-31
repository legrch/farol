package delivery

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// begin binds the original preview selection, refuses a changed current
// generation or existing pending, and saves before issuing one live permit.
// A failed publication never yields a permit; no subsequent Load can repair an
// uncertain save in this owner. Operation IDs cannot be reused in a lifetime.
func (s *owner) begin(ctx context.Context, selected capability.EditSelection, request capability.EditInput) (*permit, error) {
	if err := s.writable(ctx); err != nil {
		return nil, err
	}
	operationID := selected.OperationID
	if !s.identity.Same(delivery.Identity{ProfileID: selected.ProfileID, OwnerID: selected.OwnerID, ComputerID: selected.ComputerID}) || selected.ComputerGeneration == 0 || selected.ComputerGeneration > mutation.MaxSafeInteger {
		return nil, errInvalid
	}
	edit := request.Operation
	edit.Edits = slices.Clone(edit.Edits)
	request = capability.EditInput{WorkspaceID: request.WorkspaceID, Operation: edit}
	if validateRequest(request) != nil || !uuid.V4(operationID) {
		return nil, errInvalid
	}
	if s.attempts[operationID] != nil {
		return nil, errConsumed
	}
	if len(s.attempts) >= maxAttempts {
		return nil, errCapacity
	}
	snapshot, err := s.load(ctx)
	if errors.Is(err, errInvalid) {
		return nil, err
	}
	if err != nil {
		return nil, &unread{cause: err}
	}
	if err := s.fenced(snapshot, request.WorkspaceID); err != nil {
		return nil, err
	}
	if snapshot.Pending != nil || snapshot.Current.Generation != selected.ComputerGeneration {
		return nil, errConflict
	}
	pending := delivery.Pending{Backend: "go-owner-v2", OperationID: operationID, ProfileID: s.identity.ProfileID, ComputerGeneration: selected.ComputerGeneration,
		WorkspaceID: request.WorkspaceID, RelativePath: edit.RelativePath, BeforeSHA256: edit.ExpectedSHA256, SubmittedAt: s.clock.Now().UTC().Format(time.RFC3339Nano)}
	if !pending.Valid() {
		return nil, errInvalid
	}
	a := &attempt{binding: pending}
	s.attempts[operationID] = a
	if err := s.save(ctx, snapshot, &pending, false); err != nil {
		a.settled = !s.publicationFence
		return nil, err
	}
	a.permit = &permit{pending: pending, request: capability.EditInput{WorkspaceID: request.WorkspaceID, Operation: edit}}
	return a.permit, nil
}

// execute consumes the permit before Load or any outcome call, even on refusal.
// It performs no native admission/journal work itself: one injected invocation
// dispatches the captured original edit through the existing owner engine.
func (s *owner) execute(ctx context.Context, permit *permit, publication wire.Publication) (*mutation.Outcome, error) {
	if permit == nil {
		return nil, errConsumed
	}
	a := s.attempts[permit.pending.OperationID]
	if a == nil || a.permit != permit || permit.consumed {
		return nil, errConsumed
	}
	permit.consumed = true
	request := permit.request
	permit.request = capability.EditInput{} // Retain no edit after dispatch consumption.
	if err := s.writable(ctx); err != nil {
		return nil, err
	}
	snapshot, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.fenced(snapshot, a.binding.WorkspaceID); err != nil {
		return nil, err
	}
	if !snapshot.Pending.Same(&a.binding) || snapshot.Current.Generation != a.binding.ComputerGeneration {
		return nil, errConflict
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Only the publication of this edit's generation dispatches it, and the edit
	// is made under that publication alone.
	var out *mutation.Outcome
	var callErr error
	if selected := s.selection(a.binding); publication.Generation == strconv.FormatUint(selected.ComputerGeneration, 10) {
		request.Authority = publication
		out, callErr = s.outcomes.Execute(ctx, selected, request)
	}
	if callErr != nil || out == nil {
		out = a.binding.Unknown()
	}
	if !a.binding.Answered(s.identity.OwnerID, s.identity.ComputerID, out) {
		s.retain(a, a.binding.Unknown())
		return nil, errInvalid
	}
	s.retain(a, out)
	if ctx.Err() != nil {
		a.uncertain = true
		return nil, ctx.Err()
	}
	return a.result.Clone(), nil
}

// Validate text/path/hash policy through the existing domain. UUID validation preserves the current Settings storage contract.
func validateRequest(r capability.EditInput) error {
	if !uuid.V4(r.WorkspaceID) {
		return errInvalid
	}
	return mutation.ValidateInput(r.Operation)
}
