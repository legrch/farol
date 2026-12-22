// Package handoff owns clean retirement of empty, never-dispatched or exactly
// retained completed registries. It creates no restored conversation handles.
// Trusted boot owns root/host qualification and exact successor construction.
package handoff

import (
	"bytes"
	"context"
	"encoding/json"
	"math"

	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	domainhandoff "github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/modules/chat/domain/owner"
	"github.com/legrch/farol/modules/chat/domain/turn"
	opaque "github.com/legrch/farol/pkg/kernel/domain/id"
)

// The handoff codes live in the Chat domain; these names keep their identity.
type Code = domainhandoff.Code

const (
	Invalid   = domainhandoff.Invalid
	Refused   = domainhandoff.Refused
	Nonempty  = domainhandoff.Nonempty
	Unknown   = domainhandoff.Unknown
	Cancelled = domainhandoff.Cancelled
)

func validBinding(b domainhandoff.Binding) bool {
	return opaque.Valid(b.ProfileID) && opaque.Valid(b.BackendGeneration) && opaque.Valid(b.BuildID) && opaque.Valid(b.HostLifetimeID) && opaque.Valid(b.ChildLaunchID) && b.ParentRoot.Valid() && b.ChatRoot.Valid() && b.ParentRoot.OwnerUID == b.ChatRoot.OwnerUID && b.ParentRoot.Device == b.ChatRoot.Device && b.ParentRoot != b.ChatRoot
}

func validReceipt(p domainhandoff.Publication, r journal.RetirementReceipt) error {
	w := r.Write
	if !validBinding(p.Binding) || !opaque.Valid(p.HandoffID) || p.ReceiptDigest == ([32]byte{}) || p.ReceiptDigest != r.PublicationDigest || w.Scope != (journal.Scope{ProfileID: p.Binding.ProfileID, BackendGeneration: p.Binding.BackendGeneration}) || w.Root != p.Binding.ChatRoot || w.Turns == nil || w.PreviousRevision >= math.MaxUint64-1 || w.Revision != w.PreviousRevision+1 {
		return Invalid
	}
	if len(w.Turns) == 0 {
		// Empty cannot explain any previous journal activity.
		if w.PreviousRevision != 0 {
			return Refused
		}
		return nil
	}
	if len(w.Turns) > turn.MaxRequests || w.PreviousRevision < 3*uint64(len(w.Turns)) {
		return Nonempty
	}
	previousID := ""
	identities := make(map[turn.Identity]bool, len(w.Turns))
	acknowledgements := make(map[uint64]bool, len(w.Turns))
	cleanupRevisions := make(map[uint64]bool, len(w.Turns)*2)
	publications := make(map[[32]byte]bool)
	var storageRoot journal.Root
	for _, actual := range w.Turns {
		completed := completedRetained(actual, w.Scope, w.Root, w.PreviousRevision)
		if (!neverDispatched(actual, w.Scope) && !completed) || actual.Binding.OperationID <= previousID || actual.AcknowledgedRevision < 3 || actual.AcknowledgedRevision > w.PreviousRevision || acknowledgements[actual.AcknowledgedRevision] || cleanupRevisions[actual.AcknowledgedRevision] {
			return Nonempty
		}
		if completed {
			p := actual.ResultPublication
			if publications[p.Digest] || (storageRoot != (journal.Root{}) && storageRoot != p.StorageRoot) {
				return Nonempty
			}
			publications[p.Digest], storageRoot = true, p.StorageRoot
			for _, revision := range []uint64{actual.SettledRevision, actual.ReleasedRevision} {
				if acknowledgements[revision] || cleanupRevisions[revision] || revision == actual.AcknowledgedRevision {
					return Nonempty
				}
				cleanupRevisions[revision] = true
			}
		}
		// Match the live queue's logical-turn uniqueness as well as operation order.
		logical := actual.Snapshot.Identity
		logical.OperationID = ""
		if identities[logical] {
			return Nonempty
		}
		identities[logical] = true
		acknowledgements[actual.AcknowledgedRevision] = true
		previousID = actual.Binding.OperationID
	}
	return nil
}

// Exact projection excludes even stale reservation/provider/call evidence hidden
// behind false flags. Closure and original ACK revisions come from the actual
// owner's callback; native successor qualification checks the original journal.
// This admits no restored handles, conversation history or result bytes.
func neverDispatched(actual journal.RetirementTurn, scope journal.Scope) bool {
	b := actual.Binding
	if b.ProfileID != scope.ProfileID || b.BackendGeneration != scope.BackendGeneration || b.TurnGeneration == 0 {
		return false
	}
	for _, id := range []string{b.OwnerID, b.SessionID, b.TaskID, b.ParticipantID, b.TurnID, b.OperationID, actual.Snapshot.Result.ID} {
		if !opaque.Valid(id) {
			return false
		}
	}
	want := turn.Snapshot{
		Identity: turn.Identity{ProfileID: b.ProfileID, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TurnID: b.TurnID, OperationID: b.OperationID, Generation: b.TurnGeneration},
		Phase:    turn.Cancelled, HasResult: true,
		Result:               turn.Result{ID: actual.Snapshot.Result.ID, Outcome: turn.CancelledOutcome, Code: "NOT_DISPATCHED"},
		DeliveryAcknowledged: true, LifecycleSettled: true,
	}
	return actual.Snapshot == want && actual.SettledRevision == 0 && actual.ReleasedRevision == 0 && actual.Quiescence == (turn.QuiescenceEvidence{}) && actual.Disposal == (turn.DisposalEvidence{}) && actual.ResultPublication == (journal.ResultPublication{})
}

// ValidateRecord validates closed persisted data, never manufactures a proof.
func ValidateRecord(r domainhandoff.Record) error {
	if r.Version != 1 || r.Origin != domainhandoff.LiveOwner {
		return Invalid
	}
	if err := validReceipt(r.Publication, r.Receipt); err != nil {
		return err
	}
	switch r.Stage {
	case domainhandoff.Captured:
		if r.ACK != nil || r.Terminal != nil || r.Consumption != nil {
			return Invalid
		}
		return nil
	case domainhandoff.Acknowledged, domainhandoff.Terminated, domainhandoff.Consumed:
	default:
		return Invalid
	}
	if r.ACK == nil || r.ACK.Publication != r.Publication {
		return Invalid
	}
	if r.Stage == domainhandoff.Acknowledged {
		if r.Terminal != nil || r.Consumption != nil {
			return Invalid
		}
		return nil
	}
	if r.Terminal == nil {
		return Invalid
	}
	t := r.Terminal
	if t.Publication != r.Publication || t.Kind != domainhandoff.NormalExit || t.StopMode != domainhandoff.GracefulStop || t.ExitCode == nil || *t.ExitCode != 0 || t.Signal != "" {
		return Refused
	}
	if t.KnownACKDigest == ([32]byte{}) {
		return Refused
	}
	if r.Stage == domainhandoff.Terminated {
		if r.Consumption != nil {
			return Invalid
		}
		return nil
	}
	if r.Consumption == nil || !r.Consumption.PreviousHostDrainConfirmed || r.Consumption.Next.ProfileID != r.Publication.Binding.ProfileID || !opaque.Valid(r.Consumption.Next.BackendGeneration) || r.Consumption.Next.BackendGeneration == r.Publication.Binding.BackendGeneration || !opaque.Valid(r.Consumption.AttemptID) {
		return Refused
	}
	c, b := r.Consumption, r.Publication.Binding
	n := c.NextBinding
	if !validBinding(n) || n.ProfileID != c.Next.ProfileID || n.BackendGeneration != c.Next.BackendGeneration || n.ParentRoot != b.ParentRoot || n.ChatRoot != b.ChatRoot || n.HostLifetimeID == b.HostLifetimeID || n.ChildLaunchID == b.ChildLaunchID {
		return Refused
	}
	// v1's explicit empty receipt is build-independent. Consume and the store
	// also require the complete retained prefix to be empty; this record alone
	// cannot establish that. Nonempty compatibility remains same-build only.
	if n.BuildID != b.BuildID && len(r.Receipt.Write.Turns) != 0 {
		return Refused
	}
	return nil
}

// sameRecord compares complete values without depending on native hashing.
func sameRecord(a, b domainhandoff.Record) bool {
	left, e := json.Marshal(a)
	right, f := json.Marshal(b)
	return e == nil && f == nil && bytes.Equal(left, right)
}

// ValidateTransition enforces adjacent durable steps. Only a new actual owner
// matching a consumed successor may begin the next cycle. Native storage also
// rejects reuse against its complete bounded immutable chain.
func ValidateTransition(previous *domainhandoff.Record, previousDigest [32]byte, next domainhandoff.Record) error {
	if err := ValidateRecord(next); err != nil {
		return err
	}
	if previous == nil {
		if next.Stage != domainhandoff.Captured {
			return Refused
		}
		return nil
	}
	if err := ValidateRecord(*previous); err != nil {
		return err
	}
	p := previous
	if p.Stage == domainhandoff.Consumed {
		b, n := p.Publication.Binding, next.Publication.Binding
		if next.Stage != domainhandoff.Captured || n.ProfileID != b.ProfileID || n.ParentRoot != b.ParentRoot || n.ChatRoot != b.ChatRoot || n != p.Consumption.NextBinding || n.HostLifetimeID == b.HostLifetimeID || n.ChildLaunchID == b.ChildLaunchID || next.Publication.HandoffID == p.Publication.HandoffID {
			return Refused
		}
		return nil
	}
	if p.Publication != next.Publication || p.Origin != next.Origin || !journal.SameRetirement(p.Receipt.Write, next.Receipt.Write) || p.Receipt.PublicationDigest != next.Receipt.PublicationDigest {
		return Refused
	}
	switch p.Stage {
	case domainhandoff.Captured:
		if next.Stage != domainhandoff.Acknowledged {
			return Refused
		}
	case domainhandoff.Acknowledged:
		if next.Stage != domainhandoff.Terminated || *p.ACK != *next.ACK || next.Terminal.KnownACKDigest != previousDigest {
			return Refused
		}
	case domainhandoff.Terminated:
		if next.Stage != domainhandoff.Consumed || *p.ACK != *next.ACK || !sameTerminal(*p.Terminal, *next.Terminal) {
			return Refused
		}
	default:
		return Refused
	}
	return nil
}
func sameTerminal(a, b domainhandoff.Terminal) bool {
	return a.Publication == b.Publication && a.KnownACKDigest == b.KnownACKDigest && a.Kind == b.Kind && a.StopMode == b.StopMode && a.Signal == b.Signal && a.ExitCode != nil && b.ExitCode != nil && *a.ExitCode == *b.ExitCode
}

type Service struct {
	guard     domainowner.Gate
	store     repo.HandoffStore
	uncertain bool
	knownHead [32]byte
}

func New(store repo.HandoffStore) (*Service, error) {
	if store == nil {
		return nil, Invalid
	}
	guard := store.Guard()
	if guard == nil {
		return nil, Invalid
	}
	return &Service{store: store, guard: guard}, nil
}
func (s *Service) check(ctx context.Context) error {
	if s == nil || s.store == nil || ctx == nil {
		return Invalid
	}
	if s.uncertain {
		return Unknown
	}
	if ctx.Err() != nil {
		return Cancelled
	}
	return nil
}
func (s *Service) load(ctx context.Context) (*repo.HandoffHead, error) {
	h, err := s.store.Load(ctx)
	if err != nil || ctx.Err() != nil || h == nil {
		s.markUnknown(ctx)
		return nil, Unknown
	}
	if h.Record == nil {
		if h.Digest != ([32]byte{}) || h.EmptyRetirementChain {
			s.markUnknown(ctx)
			return nil, Unknown
		}
		return &repo.HandoffHead{}, nil
	}
	d, e := s.store.Digest(domainhandoff.CopyRecord(*h.Record))
	if ValidateRecord(*h.Record) != nil || e != nil || h.Digest == ([32]byte{}) || d != h.Digest || (h.EmptyRetirementChain && len(h.Record.Receipt.Write.Turns) != 0) {
		s.markUnknown(ctx)
		return nil, Unknown
	}
	r := domainhandoff.CopyRecord(*h.Record)
	return &repo.HandoffHead{Record: &r, Digest: h.Digest, EmptyRetirementChain: h.EmptyRetirementChain}, nil
}

// admit judges the transition from h to r before any store IO and returns the
// digest the store's reply must carry.
func (s *Service) admit(h *repo.HandoffHead, r domainhandoff.Record) ([32]byte, error) {
	if err := ValidateTransition(h.Record, h.Digest, r); err != nil {
		return [32]byte{}, err
	}
	want, e := s.store.Digest(domainhandoff.CopyRecord(r))
	if e != nil || want == ([32]byte{}) {
		return [32]byte{}, Invalid
	}
	return want, nil
}
func (s *Service) publish(ctx context.Context, h *repo.HandoffHead, r domainhandoff.Record) (*repo.HandoffHead, error) {
	want, err := s.admit(h, r)
	if err != nil {
		return nil, err
	}
	got, err := s.store.Publish(ctx, h.Digest, domainhandoff.CopyRecord(r))
	return s.confirm(ctx, h, r, want, got, err)
}

// confirm accepts a store reply only if it is exactly the admitted record at
// its digest; any other is unknown.
func (s *Service) confirm(ctx context.Context, h *repo.HandoffHead, r domainhandoff.Record, want [32]byte, got *repo.HandoffHead, err error) (*repo.HandoffHead, error) {
	if err != nil || ctx.Err() != nil || got == nil || got.Record == nil || got.Digest != want {
		s.markUnknown(ctx)
		return nil, Unknown
	}
	emptyChain := (h.Record == nil || h.EmptyRetirementChain) && len(r.Receipt.Write.Turns) == 0
	if ValidateRecord(*got.Record) != nil || !sameRecord(*got.Record, r) || got.EmptyRetirementChain != emptyChain {
		s.markUnknown(ctx)
		return nil, Unknown
	}
	copy := domainhandoff.CopyRecord(r)
	s.knownHead = got.Digest
	return &repo.HandoffHead{Record: &copy, Digest: got.Digest, EmptyRetirementChain: emptyChain}, nil
}

// CaptureCommand names one publication of the actual origin's retirement.
type CaptureCommand struct {
	Binding   domainhandoff.Binding
	HandoffID string
	Origin    repo.CleanRetirement
}

type CaptureResult struct{ Publication domainhandoff.Publication }

// Capture copies only inside the actual owner's callback. Store IO happens after
// WithRetirement has returned, outside that owner's gate. No public receipt-only
// entrypoint exists. The store is a trusted injected authority boundary.
func (s *Service) Capture(ctx context.Context, cmd CaptureCommand) (*CaptureResult, error) {
	b, id, origin := cmd.Binding, cmd.HandoffID, cmd.Origin
	if s == nil || s.guard == nil {
		return nil, Invalid
	}
	s.guard.Lock()
	defer s.guard.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	if origin == nil || !validBinding(b) || !opaque.Valid(id) {
		return nil, Invalid
	}
	var receipt journal.RetirementReceipt
	calls := 0
	err := origin.WithRetirement(ctx, func(r *journal.RetirementReceipt) error {
		calls++
		if calls != 1 || r == nil {
			return Invalid
		}
		receipt = *r
		receipt.Write = journal.CopyRetirement(r.Write)
		return nil
	})
	if err != nil || calls != 1 || ctx.Err() != nil {
		return nil, Refused
	}
	p := domainhandoff.Publication{Binding: b, HandoffID: id, ReceiptDigest: receipt.PublicationDigest}
	r := domainhandoff.Record{Version: 1, Stage: domainhandoff.Captured, Origin: domainhandoff.LiveOwner, Publication: p, Receipt: receipt}
	if err := ValidateRecord(r); err != nil {
		return nil, err
	}
	h, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	if _, err = s.publish(ctx, h, r); err != nil {
		return nil, err
	}
	return &CaptureResult{Publication: p}, nil
}

// AcknowledgeCommand is the initiating host's explicit acknowledgement.
type AcknowledgeCommand struct{ ACK domainhandoff.ACK }

// AcknowledgeResult is the durable ACK head digest.
type AcknowledgeResult struct{ Digest [32]byte }

// Acknowledge returns a durable ACK head digest for the initiating host to retain
// before terminal observation. It is never inferred from receipt publication.
func (s *Service) Acknowledge(ctx context.Context, cmd AcknowledgeCommand) (*AcknowledgeResult, error) {
	a := cmd.ACK
	if s == nil || s.guard == nil {
		return nil, Invalid
	}
	s.guard.Lock()
	defer s.guard.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	h, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	if h.Record == nil || h.Record.Stage != domainhandoff.Captured || h.Record.Publication != a.Publication {
		return nil, Refused
	}
	r := domainhandoff.CopyRecord(*h.Record)
	r.Stage = domainhandoff.Acknowledged
	r.ACK = &a
	out, err := s.publish(ctx, h, r)
	if err != nil {
		return nil, err
	}
	return &AcknowledgeResult{Digest: out.Digest}, nil
}

// ObserveTerminalCommand is the trusted host's observation of its exact child.
type ObserveTerminalCommand struct{ Terminal domainhandoff.Terminal }

// ObserveTerminalResult is the provisional step its caller settles.
type ObserveTerminalResult struct{ Preparation repo.HandoffPreparation }

// ObserveTerminal is intended for boot's root-qualified recorder mode of the
// same attested executable. It creates no runtime, Chat owner or provider.
// The Terminated stage it returns is provisional: the caller finalizes it only
// after the host confirmed the reply, and abandons it otherwise.
func (s *Service) ObserveTerminal(ctx context.Context, cmd ObserveTerminalCommand) (*ObserveTerminalResult, error) {
	t := cmd.Terminal
	if s == nil || s.guard == nil {
		return nil, Invalid
	}
	s.guard.Lock()
	defer s.guard.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	h, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	if h.Record == nil || h.Record.Stage != domainhandoff.Acknowledged || h.Record.Publication != t.Publication || t.KnownACKDigest != h.Digest {
		return nil, Refused
	}
	r := domainhandoff.CopyRecord(*h.Record)
	r.Stage = domainhandoff.Terminated
	r.Terminal = &t
	r = domainhandoff.CopyRecord(r)
	want, err := s.admit(h, r)
	if err != nil {
		return nil, err
	}
	step, err := s.store.Prepare(ctx, h.Digest, domainhandoff.CopyRecord(r))
	if err != nil || ctx.Err() != nil || step == nil {
		s.markUnknown(ctx)
		return nil, Unknown
	}
	return &ObserveTerminalResult{Preparation: &preparation{service: s, step: step, head: h, record: r, want: want}}, nil
}

// preparation holds the store's provisional Terminated step to the same reply
// checks as every other publication.
type preparation struct {
	service *Service
	step    repo.HandoffPreparation
	head    *repo.HandoffHead
	record  domainhandoff.Record
	want    [32]byte
}

func (p *preparation) Finalize(ctx context.Context) (*repo.HandoffHead, error) {
	s := p.service
	s.guard.Lock()
	defer s.guard.Unlock()
	// A cancelled completion is not refused: the store and confirm judge it,
	// so it is unknown and fenced like any other failed reply.
	if s.uncertain {
		return nil, Unknown
	}
	got, err := p.step.Finalize(ctx)
	return s.confirm(ctx, p.head, p.record, p.want, got, err)
}

// Abandon fences the store through the step, and leaves this owner unknown.
func (p *preparation) Abandon(ctx context.Context) error {
	p.service.guard.Lock()
	defer p.service.guard.Unlock()
	p.service.uncertain = true
	return p.step.Abandon(ctx)
}

// ConsumeCommand consumes the recorded terminated publication for one successor.
type ConsumeCommand struct {
	Publication domainhandoff.Publication
	Consumption domainhandoff.Consumption
}

// ConsumeResult pairs proof with the ONLY next scope consumed in durable storage.
// Existing CleanRetirement cannot inspect NewAfterRetirement's next argument:
// trusted boot MUST pass this exact Scope to that constructor. Never expose proof
// through wire DTOs. Lost launch/open/handshake cannot replay Consume.
type ConsumeResult struct {
	Scope   journal.Scope
	Proof   repo.CleanRetirement
	History *HistoryOrigin
}

func (s *Service) Consume(ctx context.Context, cmd ConsumeCommand) (*ConsumeResult, error) {
	p, c := cmd.Publication, cmd.Consumption
	if s == nil || s.guard == nil {
		return nil, Invalid
	}
	s.guard.Lock()
	defer s.guard.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	h, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	if h.Record == nil || h.Record.Stage != domainhandoff.Terminated || h.Record.Publication != p {
		return nil, Refused
	}
	// A known incompatible ancestor must refuse before Publish: an attempted
	// publication's failed reply is uncertainty, not a compatibility decision.
	if c.NextBinding.BuildID != p.Binding.BuildID && !h.EmptyRetirementChain {
		return nil, Refused
	}
	r := domainhandoff.CopyRecord(*h.Record)
	r.Stage = domainhandoff.Consumed
	r.Consumption = &c
	published, err := s.publish(ctx, h, r)
	if err != nil {
		return nil, err
	}
	return &ConsumeResult{Scope: c.Next, Proof: &retainedOrigin{receipt: domainhandoff.CopyRecord(r).Receipt, guard: s.guard}, History: &HistoryOrigin{owner: s, anchor: repo.HistoryAnchor{HeadDigest: published.Digest, Consumption: c}}}, nil
}

type retainedOrigin struct {
	guard   domainowner.Gate
	receipt journal.RetirementReceipt
	used    bool
}

func (p *retainedOrigin) WithRetirement(ctx context.Context, inspect func(*journal.RetirementReceipt) error) error {
	if p == nil || ctx == nil || inspect == nil {
		return Invalid
	}
	p.guard.Lock()
	defer p.guard.Unlock()
	if p.used {
		return Refused
	}
	if ctx.Err() != nil {
		return Cancelled
	}
	// Even a failed constructor/callback consumes this in-memory one-shot proof.
	p.used = true
	r := p.receipt
	r.Write = journal.CopyRetirement(r.Write)
	if err := inspect(&r); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return Cancelled
	}
	return nil
}

var _ repo.CleanRetirement = (*retainedOrigin)(nil)

func (s *Service) markUnknown(ctx context.Context) {
	if !s.uncertain {
		s.uncertain = true
		// Cancellation after possible publication cannot suppress its uncertainty
		// fence. This is a distinct one-shot fence, never a publication retry.
		_ = s.store.Fence(context.WithoutCancel(ctx))
	}
}

// Opener opens the handoff owner over a recovery's fresh store.
type Opener struct{}

// Open returns New's owner or its error, never a nil owner with nil error.
func (Opener) Open(store repo.HandoffStore) (capability.RecoveryHandoff, error) {
	service, err := New(store)
	if err != nil {
		return nil, err
	}
	return owner{service}, nil
}

var _ capability.RecoveryHandoffs = Opener{}
