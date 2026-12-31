package delivery

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

var (
	errInvalid         = errors.New("settings_delivery_invalid")
	errConflict        = errors.New("settings_delivery_conflict")
	errConsumed        = errors.New("settings_delivery_attempt_consumed")
	errFenced          = errors.New("settings_delivery_publication_unknown")
	errNotWritten      = errors.New("settings_delivery_not_written")
	errNotReady        = errors.New("settings_delivery_result_not_ready")
	errCapacity        = errors.New("settings_delivery_retention_full")
	errEffectUnsettled = errors.New("settings_delivery_effect_unsettled")
)

const maxAttempts = 4096

// permit is an opaque live-owner capability. Copies and restored Pending
// values cannot mint execution. Its captured edit is never returned or persisted.
type permit struct {
	pending  Pending
	request  capability.EditInput
	consumed bool
}

func (p *permit) Binding() Pending {
	if p == nil {
		return Pending{}
	}
	return p.pending
}

type Retention uint8

const (
	durable Retention = iota + 1
	memoryOnly
)

// receipt binds the original pending, exact offered result and retention.
// Pointer identity is authority; ID is a bounded owner-local correlation
// projection ONLY. Root must correlate it within this live owner lifetime.
// A copied receipt or an ID from the wire cannot authorize ACK.
type receipt struct {
	id                      uint64
	pending                 Pending
	result                  Outcome
	retention               Retention
	attempted, acknowledged bool
	ackErr                  error
}

func (r *receipt) ID() string {
	if r == nil {
		return ""
	}
	return strconv.FormatUint(r.id, 10)
}
func (r *receipt) Binding() Pending {
	if r == nil {
		return Pending{}
	}
	return r.pending
}
func (r *receipt) Outcome() *Outcome {
	if r == nil {
		return nil
	}
	return r.result.Clone()
}
func (r *receipt) Retention() Retention {
	if r == nil {
		return 0
	}
	return r.retention
}

type attempt struct {
	binding   Pending
	permit    *permit
	result    *Outcome
	receipt   *receipt
	settled   bool
	uncertain bool
	// checkedAt is when its folder had last passed a check as its receipt was
	// acknowledged. over says that the folder passed another one since, or is no
	// longer approved: what the lost edit left there is known, or out of reach.
	checkedAt string
	over      bool
}

// owner holds the attempts of one lifetime.
type owner struct {
	identity                  Identity
	store                     Store
	outcomes                  capability.SettingsEdits
	clock                     port.Clock
	gate                      Gate
	attempts                  map[string]*attempt
	publicationFence, retired bool
	nextReceipt               uint64
}

// newOwner injects all identity, storage, outcome, clock and serialization sources.
// identity.Generation is ignored; current generation comes from a typed Load.
func newOwner(identity Identity, store Store, outcomes capability.SettingsEdits, clock port.Clock, gate Gate) (*owner, error) {
	if !identity.Valid() || store == nil || outcomes == nil || clock == nil || gate == nil {
		return nil, errInvalid
	}
	return &owner{identity: identity, store: store, outcomes: outcomes, clock: clock, gate: gate, attempts: make(map[string]*attempt)}, nil
}

// begin binds the original preview selection, refuses a changed current
// generation or existing pending, and saves before issuing one live permit.
// A failed publication never yields a permit; no subsequent Load can repair an
// uncertain save in this owner. Operation IDs cannot be reused in a lifetime.
func (s *owner) begin(ctx context.Context, selected capability.EditSelection, request capability.EditInput) (*permit, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if err := s.writable(ctx); err != nil {
		return nil, err
	}
	operationID := selected.OperationID
	if !s.identity.Same(Identity{ProfileID: selected.ProfileID, OwnerID: selected.OwnerID, ComputerID: selected.ComputerID}) || selected.ComputerGeneration == 0 || selected.ComputerGeneration > state.MaxSafeInteger {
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
	pending := Pending{Backend: "go-owner-v2", OperationID: operationID, ProfileID: s.identity.ProfileID, ComputerGeneration: selected.ComputerGeneration,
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
func (s *owner) execute(ctx context.Context, permit *permit) (*Outcome, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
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
	out, callErr := s.outcomes.Execute(ctx, s.selection(a.binding), request)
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

// observe never mints a permit or dispatches. Original generation is retained
// across restart/current generation changes. A retained result is immutable.
// Known durable ACK replays from memory without loading or saving again.
func (s *owner) observe(ctx context.Context, pending Pending) (*Outcome, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	a, err := s.reconcile(ctx, pending)
	if err != nil {
		return nil, err
	}
	return a.result.Clone(), nil
}

// offer exposes a delivery receipt, not an ACK or execution permission.
// Prepared is observable but cannot be offered for terminal UI delivery.
func (s *owner) offer(ctx context.Context, pending Pending) (*receipt, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	a, err := s.reconcile(ctx, pending)
	if err != nil {
		return nil, err
	}
	if a.result.Phase == "prepared" {
		return nil, errNotReady
	}
	if a.uncertain && (a.receipt == nil || !a.receipt.acknowledged) {
		if err := s.invalidate(ctx, a.binding); err != nil {
			return nil, err
		}
	}
	if a.receipt == nil {
		retention := memoryOnly
		if a.result.Publication == "durable" {
			retention = durable
		}
		s.nextReceipt++
		a.receipt = &receipt{id: s.nextReceipt, pending: a.binding, result: *a.result.Clone(), retention: retention}
	}
	return a.receipt, nil
}

// ack validates pointer identity and exact still-current pending, then makes
// exactly one conditional clear. Known ACK is replayable without another save.
// ACK preserves the already confirmed verification invalidation.
// An uncertainty/memory-only warning may close UI delivery, but the effect and
// retirement stay fenced until the folder's next check. Unknown clear publication
// fences forever.
// A proven NotWritten receipt retains that refusal; it is not silently retried.
func (s *owner) ack(ctx context.Context, receipt *receipt) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	if receipt == nil {
		return errInvalid
	}
	a := s.attempts[receipt.pending.OperationID]
	if a == nil || a.receipt != receipt {
		return errInvalid
	}
	if receipt.attempted {
		return receipt.ackErr
	}
	if s.publicationFence {
		return errFenced
	}
	if s.retired {
		return errEffectUnsettled
	}
	if err := live(ctx); err != nil {
		return err
	}
	snapshot, err := s.load(ctx)
	if err != nil {
		return err
	}
	if !snapshot.Pending.Same(&a.binding) || a.uncertain && !snapshot.VerificationInvalidated {
		return errConflict
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	receipt.attempted = true
	receipt.ackErr = s.save(ctx, snapshot, nil, false)
	receipt.acknowledged = receipt.ackErr == nil
	a.checkedAt = snapshot.Folders[a.binding.WorkspaceID]
	return receipt.ackErr
}

// freeze blocks new writes before checking this lifetime. ACK is
// delivery only; unresolved/restored/memory-only effects forbid clean retirement
// until the folder of each was checked after it or is no longer approved.
// This never retires the actual engine/journal; root must check that owner too.
func (s *owner) freeze(ctx context.Context) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	s.retired = true
	if s.publicationFence {
		return errFenced
	}
	uncertain := false
	for _, a := range s.attempts {
		switch {
		case a.uncertain:
			uncertain = uncertain || !a.over
		case !a.settled:
			return errEffectUnsettled
		}
	}
	if uncertain {
		if _, err := s.load(ctx); err != nil {
			return err
		}
	}
	for _, a := range s.attempts {
		if a.uncertain && !a.over {
			return errEffectUnsettled
		}
	}
	s.reread(ctx)
	return nil
}

// reread asks once more for the outcome of each uncertain attempt, and changes
// nothing that was offered. The owner of the edits keeps a record of its own for
// each and judges it after this: only a read that finds the durable end of the
// edit settles that, so an answer without one, or none, leaves it as it was.
func (s *owner) reread(ctx context.Context) {
	for _, a := range s.attempts {
		if a.uncertain {
			_, _ = s.outcomes.Observe(ctx, s.selection(a.binding), capability.EditObservation{WorkspaceID: a.binding.WorkspaceID, RelativePath: a.binding.RelativePath})
		}
	}
}

// note keeps what a load shows of the folders of the uncertain attempts. Each is
// remembered for itself: the check of one says nothing about another, and what a
// later change makes of a check does not undo that it passed. A load that names no
// folders at all says nothing about them.
func (s *owner) note(snapshot delivery.Snapshot) {
	if snapshot.Folders == nil {
		return
	}
	for _, a := range s.attempts {
		if !a.uncertain || a.receipt == nil || !a.receipt.acknowledged {
			continue
		}
		at, approved := snapshot.Folders[a.binding.WorkspaceID]
		a.over = a.over || !approved || at != "" && at != a.checkedAt
	}
}

// fenced refuses while the effect of an attempt is uncertain. That ends for the
// attempts after it, never for itself: once its receipt is acknowledged, which
// takes the recorded invalidation, only a later check can name a folder as
// checked, and what a new edit then replaces is read anew. The check has to be
// of the folder asked about: that of another says nothing about it.
func (s *owner) fenced(snapshot delivery.Snapshot, folder string) error {
	for _, a := range s.attempts {
		if !a.uncertain {
			continue
		}
		if a.receipt == nil || !a.receipt.acknowledged || snapshot.Checked != folder {
			return errEffectUnsettled
		}
	}
	return nil
}

func (s *owner) reconcile(ctx context.Context, pending Pending) (*attempt, error) {
	if err := live(ctx); err != nil {
		return nil, err
	}
	if !pending.Valid() || !s.owns(pending) {
		return nil, errInvalid
	}
	a := s.attempts[pending.OperationID]
	if a != nil && a.binding != pending {
		return nil, errConflict
	}
	if a != nil && a.receipt != nil && a.receipt.acknowledged {
		return a, nil
	}
	if a != nil && a.permit != nil && !a.permit.consumed {
		return nil, errNotReady
	}
	snapshot, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	if !snapshot.Pending.Same(&pending) {
		return nil, errConflict
	}
	if a == nil {
		if len(s.attempts) >= maxAttempts {
			return nil, errCapacity
		}
		a = &attempt{binding: pending}
		s.attempts[pending.OperationID] = a
	}
	if a.result == nil || a.result.Phase == "prepared" {
		out, callErr := s.outcomes.Observe(ctx, s.selection(pending), capability.EditObservation{WorkspaceID: pending.WorkspaceID, RelativePath: pending.RelativePath})
		if callErr != nil || out == nil {
			out = pending.Unknown()
		}
		if !pending.Answered(s.identity.OwnerID, s.identity.ComputerID, out) {
			s.retain(a, pending.Unknown())
			return nil, errInvalid
		}
		s.retain(a, out)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return a, nil
}
func (s *owner) retain(a *attempt, out *Outcome) {
	a.result = out.Clone()
	a.settled = out.Settled()
	if !a.settled && out.Phase != "prepared" {
		a.uncertain = true
	}
}

// Invalidation belongs to this policy; the existing writer performs only the
// requested mechanical projection. A refusal produces no delivery receipt.
func (s *owner) invalidate(ctx context.Context, pending Pending) error {
	if s.retired {
		return errEffectUnsettled
	}
	if s.publicationFence {
		return errFenced
	}
	if err := live(ctx); err != nil {
		return err
	}
	snapshot, err := s.load(ctx)
	if err != nil {
		return err
	}
	if !snapshot.Pending.Same(&pending) {
		return errConflict
	}
	if snapshot.VerificationInvalidated {
		return nil
	}
	return s.save(ctx, snapshot, &pending, true)
}
func live(ctx context.Context) error {
	if ctx == nil {
		return errInvalid
	}
	return ctx.Err()
}
func (s *owner) writable(ctx context.Context) error {
	if s.publicationFence {
		return errFenced
	}
	if s.retired {
		return errEffectUnsettled
	}
	return live(ctx)
}
func (s *owner) owns(p Pending) bool { return p.ProfileID == s.identity.ProfileID }

// Validate text/path/hash policy through the existing domain. UUID validation preserves the current Settings storage contract.
func validateRequest(r capability.EditInput) error {
	if !uuid.V4(r.WorkspaceID) {
		return errInvalid
	}
	return state.ValidateInput(r.Operation)
}

func (s *owner) load(ctx context.Context) (delivery.Snapshot, error) {
	snapshot, err := s.store.Load(ctx)
	if err != nil {
		return delivery.Snapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return delivery.Snapshot{}, err
	}
	if snapshot.Revision == 0 || snapshot.Revision >= state.MaxSafeInteger || !snapshot.Current.Valid() || !snapshot.Current.Same(s.identity) || snapshot.Pending != nil && (!snapshot.Pending.Valid() || !s.owns(*snapshot.Pending)) {
		return delivery.Snapshot{}, errInvalid
	}
	s.note(snapshot)
	return snapshot.Clone(), nil
}
func (s *owner) save(ctx context.Context, expected delivery.Snapshot, next *Pending, invalidate bool) error {
	if err := live(ctx); err != nil {
		return err
	}
	out, err := s.store.CompareAndSet(ctx, delivery.Change{Expected: expected.Clone(), Next: next.Clone(), InvalidateVerification: invalidate})
	if err == nil && out.Publication == delivery.NotWritten && out.Readback == nil {
		return errNotWritten
	}
	if err != nil || ctx.Err() != nil || out.Publication != delivery.Committed || out.Readback == nil || !out.Readback.Same(expected.After(next, invalidate, out.Readback)) {
		s.publicationFence = true
		return errFenced
	}
	return nil
}
func (s *owner) selection(p Pending) capability.EditSelection {
	return capability.EditSelection{OperationID: p.OperationID, ProfileID: p.ProfileID, OwnerID: s.identity.OwnerID, ComputerID: s.identity.ComputerID, ComputerGeneration: p.ComputerGeneration}
}
