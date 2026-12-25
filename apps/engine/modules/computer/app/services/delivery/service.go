package delivery

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

var (
	ErrInvalid         = errors.New("settings_delivery_invalid")
	ErrConflict        = errors.New("settings_delivery_conflict")
	ErrConsumed        = errors.New("settings_delivery_attempt_consumed")
	ErrFenced          = errors.New("settings_delivery_publication_unknown")
	ErrNotWritten      = errors.New("settings_delivery_not_written")
	ErrNotReady        = errors.New("settings_delivery_result_not_ready")
	ErrCapacity        = errors.New("settings_delivery_retention_full")
	ErrEffectUnsettled = errors.New("settings_delivery_effect_unsettled")
)

const MaxAttempts = 4096

// Permit is an opaque live-service capability. Copies and restored Pending
// values cannot mint execution. Its captured edit is never returned or persisted.
type Permit struct {
	pending  Pending
	request  EditInput
	consumed bool
}

func (p *Permit) Binding() Pending {
	if p == nil {
		return Pending{}
	}
	return p.pending
}

type Retention uint8

const (
	Durable Retention = iota + 1
	MemoryOnly
)

// Receipt binds the original pending, exact offered result and retention.
// Pointer identity is authority; ID is a bounded service-local correlation
// projection ONLY. Root must correlate it within this live service lifetime.
// A copied Receipt or an ID from the wire cannot authorize ACK.
type Receipt struct {
	id                      uint64
	pending                 Pending
	result                  Outcome
	retention               Retention
	attempted, acknowledged bool
	ackErr                  error
}

func (r *Receipt) ID() string {
	if r == nil {
		return ""
	}
	return strconv.FormatUint(r.id, 10)
}
func (r *Receipt) Binding() Pending {
	if r == nil {
		return Pending{}
	}
	return r.pending
}
func (r *Receipt) Outcome() *Outcome {
	if r == nil {
		return nil
	}
	return cloneResult(&r.result)
}
func (r *Receipt) Retention() Retention {
	if r == nil {
		return 0
	}
	return r.retention
}

type attempt struct {
	binding   Pending
	permit    *Permit
	result    *Outcome
	receipt   *Receipt
	settled   bool
	uncertain bool
	// checkedAt is when its folder had last passed a check as its receipt was
	// acknowledged. over says that the folder passed another one since, or is no
	// longer approved: what the lost edit left there is known, or out of reach.
	checkedAt string
	over      bool
}

type Service struct {
	identity                  Identity
	store                     Store
	outcomes                  Outcomes
	clock                     port.Clock
	gate                      Gate
	attempts                  map[string]*attempt
	publicationFence, retired bool
	nextReceipt               uint64
}

// New injects all identity, storage, outcome, clock and serialization sources.
// identity.Generation is ignored; current generation comes from a typed Load.
func New(identity Identity, store Store, outcomes Outcomes, clock port.Clock, gate Gate) (*Service, error) {
	if !validIdentity(identity) || store == nil || outcomes == nil || clock == nil || gate == nil {
		return nil, ErrInvalid
	}
	return &Service{identity: identity, store: store, outcomes: outcomes, clock: clock, gate: gate, attempts: make(map[string]*attempt)}, nil
}

// begin binds the original preview selection, refuses a changed current
// generation or existing pending, and saves before issuing one live permit.
// A failed publication never yields a permit; no subsequent Load can repair an
// uncertain save in this service. Operation IDs cannot be reused in a lifetime.
func (s *Service) begin(ctx context.Context, selected Selection, request EditInput) (*Permit, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if err := s.writable(ctx); err != nil {
		return nil, err
	}
	operationID := selected.OperationID
	if selected.ProfileID != s.identity.ProfileID || selected.OwnerID != s.identity.OwnerID || selected.ComputerID != s.identity.ComputerID || selected.ComputerGeneration == 0 || selected.ComputerGeneration > state.MaxSafeInteger {
		return nil, ErrInvalid
	}
	edit := request.Operation
	edit.Edits = slices.Clone(edit.Edits)
	request = EditInput{WorkspaceID: request.WorkspaceID, Operation: edit}
	if validateRequest(request) != nil || !uuidV4(operationID) {
		return nil, ErrInvalid
	}
	if s.attempts[operationID] != nil {
		return nil, ErrConsumed
	}
	if len(s.attempts) >= MaxAttempts {
		return nil, ErrCapacity
	}
	snapshot, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.fenced(snapshot, request.WorkspaceID); err != nil {
		return nil, err
	}
	if snapshot.Pending != nil || snapshot.Current.Generation != selected.ComputerGeneration {
		return nil, ErrConflict
	}
	pending := Pending{Backend: "go-owner-v2", OperationID: operationID, ProfileID: s.identity.ProfileID, ComputerGeneration: selected.ComputerGeneration,
		WorkspaceID: request.WorkspaceID, RelativePath: edit.RelativePath, BeforeSHA256: edit.ExpectedSHA256, SubmittedAt: s.clock.Now().UTC().Format(time.RFC3339Nano)}
	if !validPending(pending) {
		return nil, ErrInvalid
	}
	a := &attempt{binding: pending}
	s.attempts[operationID] = a
	if err := s.save(ctx, snapshot, &pending, false); err != nil {
		a.settled = !s.publicationFence
		return nil, err
	}
	a.permit = &Permit{pending: pending, request: EditInput{WorkspaceID: request.WorkspaceID, Operation: edit}}
	return a.permit, nil
}

// execute consumes the permit before Load or any outcome call, even on refusal.
// It performs no native admission/journal work itself: one injected invocation
// dispatches the captured original edit through the existing owner engine.
func (s *Service) execute(ctx context.Context, permit *Permit) (*Outcome, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if permit == nil {
		return nil, ErrConsumed
	}
	a := s.attempts[permit.pending.OperationID]
	if a == nil || a.permit != permit || permit.consumed {
		return nil, ErrConsumed
	}
	permit.consumed = true
	request := permit.request
	permit.request = EditInput{} // Retain no edit after dispatch consumption.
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
	if !samePending(snapshot.Pending, &a.binding) || snapshot.Current.Generation != a.binding.ComputerGeneration {
		return nil, ErrConflict
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, callErr := s.outcomes.Execute(ctx, s.selection(a.binding), request)
	if callErr != nil || out == nil {
		out = unknownResult(a.binding)
	}
	if !s.validResult(a.binding, out) {
		s.retain(a, unknownResult(a.binding))
		return nil, ErrInvalid
	}
	s.retain(a, out)
	if ctx.Err() != nil {
		a.uncertain = true
		return nil, ctx.Err()
	}
	return cloneResult(a.result), nil
}

// observe never mints a permit or dispatches. Original generation is retained
// across restart/current generation changes. A retained result is immutable.
// Known durable ACK replays from memory without loading or saving again.
func (s *Service) observe(ctx context.Context, pending Pending) (*Outcome, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	a, err := s.reconcile(ctx, pending)
	if err != nil {
		return nil, err
	}
	return cloneResult(a.result), nil
}

// offer exposes a delivery receipt, not an ACK or execution permission.
// Prepared is observable but cannot be offered for terminal UI delivery.
func (s *Service) offer(ctx context.Context, pending Pending) (*Receipt, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	a, err := s.reconcile(ctx, pending)
	if err != nil {
		return nil, err
	}
	if a.result.Phase == "prepared" {
		return nil, ErrNotReady
	}
	if a.uncertain && (a.receipt == nil || !a.receipt.acknowledged) {
		if err := s.invalidate(ctx, a.binding); err != nil {
			return nil, err
		}
	}
	if a.receipt == nil {
		retention := MemoryOnly
		if a.result.Publication == "durable" {
			retention = Durable
		}
		s.nextReceipt++
		a.receipt = &Receipt{id: s.nextReceipt, pending: a.binding, result: *cloneResult(a.result), retention: retention}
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
func (s *Service) ack(ctx context.Context, receipt *Receipt) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	if receipt == nil {
		return ErrInvalid
	}
	a := s.attempts[receipt.pending.OperationID]
	if a == nil || a.receipt != receipt {
		return ErrInvalid
	}
	if receipt.attempted {
		return receipt.ackErr
	}
	if s.publicationFence {
		return ErrFenced
	}
	if s.retired {
		return ErrEffectUnsettled
	}
	if err := live(ctx); err != nil {
		return err
	}
	snapshot, err := s.load(ctx)
	if err != nil {
		return err
	}
	if !samePending(snapshot.Pending, &a.binding) || a.uncertain && !snapshot.VerificationInvalidated {
		return ErrConflict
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
func (s *Service) freeze(ctx context.Context) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	s.retired = true
	if s.publicationFence {
		return ErrFenced
	}
	uncertain := false
	for _, a := range s.attempts {
		switch {
		case a.uncertain:
			uncertain = uncertain || !a.over
		case !a.settled:
			return ErrEffectUnsettled
		}
	}
	if uncertain {
		if _, err := s.load(ctx); err != nil {
			return err
		}
	}
	for _, a := range s.attempts {
		if a.uncertain && !a.over {
			return ErrEffectUnsettled
		}
	}
	s.reread(ctx)
	return nil
}

// reread asks once more for the outcome of each uncertain attempt, and changes
// nothing that was offered. The owner of the edits keeps a record of its own for
// each and judges it after this: only a read that finds the durable end of the
// edit settles that, so an answer without one, or none, leaves it as it was.
func (s *Service) reread(ctx context.Context) {
	for _, a := range s.attempts {
		if a.uncertain {
			_, _ = s.outcomes.Observe(ctx, s.selection(a.binding), Observation{WorkspaceID: a.binding.WorkspaceID, RelativePath: a.binding.RelativePath})
		}
	}
}

// note keeps what a load shows of the folders of the uncertain attempts. Each is
// remembered for itself: the check of one says nothing about another, and what a
// later change makes of a check does not undo that it passed. A load that names no
// folders at all says nothing about them.
func (s *Service) note(snapshot Snapshot) {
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
func (s *Service) fenced(snapshot Snapshot, folder string) error {
	for _, a := range s.attempts {
		if !a.uncertain {
			continue
		}
		if a.receipt == nil || !a.receipt.acknowledged || snapshot.Checked != folder {
			return ErrEffectUnsettled
		}
	}
	return nil
}

func (s *Service) reconcile(ctx context.Context, pending Pending) (*attempt, error) {
	if err := live(ctx); err != nil {
		return nil, err
	}
	if !validPending(pending) || !s.owns(pending) {
		return nil, ErrInvalid
	}
	a := s.attempts[pending.OperationID]
	if a != nil && a.binding != pending {
		return nil, ErrConflict
	}
	if a != nil && a.receipt != nil && a.receipt.acknowledged {
		return a, nil
	}
	if a != nil && a.permit != nil && !a.permit.consumed {
		return nil, ErrNotReady
	}
	snapshot, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	if !samePending(snapshot.Pending, &pending) {
		return nil, ErrConflict
	}
	if a == nil {
		if len(s.attempts) >= MaxAttempts {
			return nil, ErrCapacity
		}
		a = &attempt{binding: pending}
		s.attempts[pending.OperationID] = a
	}
	if a.result == nil || a.result.Phase == "prepared" {
		out, callErr := s.outcomes.Observe(ctx, s.selection(pending), Observation{WorkspaceID: pending.WorkspaceID, RelativePath: pending.RelativePath})
		if callErr != nil || out == nil {
			out = unknownResult(pending)
		}
		if !s.validResult(pending, out) {
			s.retain(a, unknownResult(pending))
			return nil, ErrInvalid
		}
		s.retain(a, out)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return a, nil
}
func (s *Service) retain(a *attempt, out *Outcome) {
	a.result = cloneResult(out)
	a.settled = out.Publication == "durable" && (out.Phase == "completed" || out.Phase == "failed")
	if !a.settled && out.Phase != "prepared" {
		a.uncertain = true
	}
}

// Invalidation belongs to this policy; the existing writer performs only the
// requested mechanical projection. A refusal produces no delivery receipt.
func (s *Service) invalidate(ctx context.Context, pending Pending) error {
	if s.retired {
		return ErrEffectUnsettled
	}
	if s.publicationFence {
		return ErrFenced
	}
	if err := live(ctx); err != nil {
		return err
	}
	snapshot, err := s.load(ctx)
	if err != nil {
		return err
	}
	if !samePending(snapshot.Pending, &pending) {
		return ErrConflict
	}
	if snapshot.VerificationInvalidated {
		return nil
	}
	return s.save(ctx, snapshot, &pending, true)
}
func live(ctx context.Context) error {
	if ctx == nil {
		return ErrInvalid
	}
	return ctx.Err()
}
func (s *Service) writable(ctx context.Context) error {
	if s.publicationFence {
		return ErrFenced
	}
	if s.retired {
		return ErrEffectUnsettled
	}
	return live(ctx)
}
func (s *Service) owns(p Pending) bool { return p.ProfileID == s.identity.ProfileID }
func validIdentity(i Identity) bool {
	return uuidV4(i.ProfileID) && state.Identifier(i.OwnerID, 80) && uuidV4(i.ComputerID) && i.Generation > 0 && i.Generation <= state.MaxSafeInteger
}

// Validate text/path/hash policy through the existing domain, with explicit
// DTO mapping. UUID validation preserves the current Settings storage contract.
func validateRequest(r EditInput) error {
	if !uuidV4(r.WorkspaceID) {
		return ErrInvalid
	}
	edits := make([]state.TextEdit, len(r.Operation.Edits))
	for i, edit := range r.Operation.Edits {
		edits[i] = state.TextEdit{OldText: edit.OldText, NewText: edit.NewText}
	}
	return state.ValidateInput(state.Edit{RelativePath: r.Operation.RelativePath, Edits: edits, ExpectedSHA256: r.Operation.ExpectedSHA256})
}

func uuidV4(id string) bool {
	if len(id) != 36 || id[14] != '4' || !strings.ContainsRune("89ab", rune(id[19])) {
		return false
	}
	for i, c := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func validPending(p Pending) bool {
	submitted, err := time.ParseInLocation(time.RFC3339Nano, p.SubmittedAt, time.UTC)
	return p.Backend == "go-owner-v2" && uuidV4(p.OperationID) && uuidV4(p.ProfileID) && p.ComputerGeneration > 0 && p.ComputerGeneration <= state.MaxSafeInteger && uuidV4(p.WorkspaceID) && state.RelativePath(p.RelativePath) && state.SHA256(p.BeforeSHA256) && err == nil && strings.HasSuffix(p.SubmittedAt, "Z") && submitted.UnixMilli() > 0 && uint64(submitted.UnixMilli()) <= state.MaxSafeInteger
}
func (s *Service) load(ctx context.Context) (Snapshot, error) {
	snapshot, err := s.store.Load(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if snapshot.Revision == 0 || snapshot.Revision >= state.MaxSafeInteger || !validIdentity(snapshot.Current) || snapshot.Current.ProfileID != s.identity.ProfileID || snapshot.Current.OwnerID != s.identity.OwnerID || snapshot.Current.ComputerID != s.identity.ComputerID || snapshot.Pending != nil && (!validPending(*snapshot.Pending) || !s.owns(*snapshot.Pending)) {
		return Snapshot{}, ErrInvalid
	}
	s.note(snapshot)
	return cloneSnapshot(snapshot), nil
}
func (s *Service) save(ctx context.Context, expected Snapshot, next *Pending, invalidate bool) error {
	if err := live(ctx); err != nil {
		return err
	}
	out, err := s.store.CompareAndSet(ctx, Change{Expected: cloneSnapshot(expected), Next: clonePending(next), InvalidateVerification: invalidate})
	if err == nil && out.Publication == NotWritten && out.Readback == nil {
		return ErrNotWritten
	}
	wanted := Snapshot{Revision: expected.Revision + 1, Current: expected.Current, Pending: next, VerificationInvalidated: expected.VerificationInvalidated || invalidate, Checked: expected.Checked}
	if invalidate {
		wanted.Checked = ""
	}
	// An invalidation that takes Shell away changes what is approved, so the
	// writer moves the approval generation with it, by one.
	if invalidate && out.Readback != nil && out.Readback.Current.Generation == expected.Current.Generation+1 {
		wanted.Current.Generation++
	}
	if err != nil || ctx.Err() != nil || out.Publication != Committed || out.Readback == nil || !sameSnapshot(*out.Readback, wanted) {
		s.publicationFence = true
		return ErrFenced
	}
	return nil
}
func (s *Service) selection(p Pending) Selection {
	return Selection{OperationID: p.OperationID, ProfileID: p.ProfileID, OwnerID: s.identity.OwnerID, ComputerID: s.identity.ComputerID, ComputerGeneration: p.ComputerGeneration}
}
func unknownResult(p Pending) *Outcome {
	return &Outcome{OperationID: p.OperationID, WorkspaceID: p.WorkspaceID, ComputerGeneration: p.ComputerGeneration, Phase: "outcome_unknown", Publication: "memory_only", Failure: &Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}}
}
func (s *Service) validResult(p Pending, r *Outcome) bool {
	if r == nil || r.OperationID != p.OperationID || r.WorkspaceID != p.WorkspaceID || r.ComputerGeneration != p.ComputerGeneration || r.Publication != "durable" && r.Publication != "memory_only" {
		return false
	}
	var receipt *state.Receipt
	if r.Receipt != nil {
		v := r.Receipt
		if v.Operation != "edit" || v.RelativePath != p.RelativePath || v.BeforeSHA256 == nil || *v.BeforeSHA256 != p.BeforeSHA256 || v.Replacements == 0 {
			return false
		}
		receipt = &state.Receipt{Operation: state.EditKind, RelativePath: v.RelativePath, Bytes: v.Bytes, Replacements: v.Replacements, BeforeSHA256: v.BeforeSHA256, AfterSHA256: v.AfterSHA256}
	}
	var failure *state.Failure
	if r.Failure != nil {
		failure = &state.Failure{Code: r.Failure.Code, Source: r.Failure.Source}
	}
	// Restore validates phase/receipt/failure shape only. The actual journal
	// request digest is owned by the engine; no digest/effect evidence is minted.
	binding := state.Binding{Identity: state.Identity{Scope: state.ScopeOwnerSettings, OperationID: p.OperationID, ProfileID: p.ProfileID, OwnerID: s.identity.OwnerID, ComputerID: s.identity.ComputerID}, WorkspaceID: p.WorkspaceID, ComputerGeneration: p.ComputerGeneration, RelativePath: p.RelativePath, RequestDigest: p.BeforeSHA256}
	_, err := state.Restore(binding, state.Phase(r.Phase), receipt, failure)
	return err == nil
}
func cloneResult(r *Outcome) *Outcome {
	if r == nil {
		return nil
	}
	copy := *r
	if r.Receipt != nil {
		v := *r.Receipt
		if v.BeforeSHA256 != nil {
			hash := *v.BeforeSHA256
			v.BeforeSHA256 = &hash
		}
		copy.Receipt = &v
	}
	if r.Failure != nil {
		v := *r.Failure
		copy.Failure = &v
	}
	return &copy
}
func clonePending(p *Pending) *Pending {
	if p == nil {
		return nil
	}
	copy := *p
	return &copy
}
func cloneSnapshot(s Snapshot) Snapshot { s.Pending = clonePending(s.Pending); return s }
func samePending(a, b *Pending) bool    { return a == nil && b == nil || a != nil && b != nil && *a == *b }
func sameSnapshot(a, b Snapshot) bool {
	return a.VerificationInvalidated == b.VerificationInvalidated && a.Checked == b.Checked && a.Revision == b.Revision && a.Current == b.Current && samePending(a.Pending, b.Pending)
}
