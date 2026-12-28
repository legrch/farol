// Package lifecycle owns ordinary Chat's live queue and admitted route handles.
// Native/browser/journal adapters are injected; there is no delegated task engine.
package lifecycle

import (
	"context"
	"math"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type Code string

func (c Code) Error() string { return string(c) }

const (
	Invalid     Code = "CHAT_LIFECYCLE_INVALID"
	Unavailable Code = "CHAT_LIFECYCLE_UNAVAILABLE"
	Mismatch    Code = "CHAT_LIFECYCLE_MISMATCH"
	Busy        Code = "CHAT_LIFECYCLE_BUSY"
	Unsettled   Code = "CHAT_LIFECYCLE_UNSETTLED"
	Cancelled   Code = "CHAT_LIFECYCLE_CANCELLED"
	Frozen      Code = "CHAT_LIFECYCLE_FROZEN"
)

type Dependencies struct {
	Gate    domainowner.Gate
	Journal repo.Journal
	// Browser is optional for admission-only assembly. Any browser assembly also
	// requires Results, so an effective Send never lacks terminal retention.
	// A missing capability refuses BEFORE withdrawal, persistence or any effect.
	Browser client.Browser
	Results store.ResultRetention
	// Trusted composition pins the accepted retention byte budget before admission.
	ResultBytesLimit int
	IntentDigests    client.IntentDigester
	// Codec writes the frames and intents of conversations. Every browser
	// assembly requires it.
	Codec capability.LifecycleCodec
}

type Service struct {
	scope             journal.Scope
	root              journal.Root
	frozen, retiring  bool
	retired           *retirementProof
	deps              Dependencies
	queue             *turn.Queue
	handles           map[string]*Handle
	revision, fence   uint64
	pending           *mutation
	unknown           bool
	usedVerifications map[string]bool
	providerOwners    map[string]turn.TurnBinding
}

// Handle is minted only by this owner's actual successful admission. Its fields
// are private; historical DTOs, body IDs and an unrelated owner cannot forge it.
// The same handle is captured by inbound/peers/admission for every subsequent phase.
type Handle struct {
	owner                                          *Service
	fixed                                          turn.TurnBinding
	digest                                         string
	quiescence                                     turn.QuiescenceEvidence
	disposal                                       turn.DisposalEvidence
	unresolvedCallID                               string
	ackRevision, settledRevision, releasedRevision uint64
	target                                         conversation.Target
	conversation                                   *Conversation
	verification                                   browser.SendVerification
	prompt                                         string
	output                                         output.State
	frames                                         *stream.Buffer
	observing                                      bool
	sourceSequence                                 uint64
	closed                                         bool // protected by owner's gate; monotonic membership withdrawal
	readWithdrawal                                 bool // exact bare-read withdrawal intent, never a promoted turn
	readPromoted                                   bool // known promotion receipt; ordinary Create is not promotion replay
	sendAuthorization                              capability.SendAuthorization
	retained                                       *store.RetainReceipt
	staged                                         *stagedConversation // protected by owner's gate
	// Why an admitted conversation turn is not queued: Busy while its creator is
	// still queueing it, then that creator's error. Unavailable again for a turn
	// that left the queue because no browser was given its preparation. Protected
	// by owner's gate.
	unqueued error
	// A later Follow took this never queued turn's place, so it may not be
	// queued any more. Protected by owner's gate.
	replaced bool
}

var _ capability.BoundTurn = (*Handle)(nil)

// stagedConversation is a promotion its consumer has not confirmed: the turn is
// still a bare admission, outside the queue, and nothing about it is journaled.
type stagedConversation struct {
	conversation *Conversation
	digest       string
	frames       *stream.Buffer
}

// New claims one fresh empty journal before exposing a live owner. It does not
// restore admission from durable history. Trusted boot supplies the incarnation
// and real ports. A refused/unknown claim is not retried and returns no owner.
func New(ctx context.Context, scope journal.Scope, deps Dependencies) (*Service, error) {
	if ctx == nil || deps.Gate == nil || deps.Journal == nil {
		return nil, Invalid
	}
	if ctx.Err() != nil {
		return nil, Cancelled
	}
	if (deps.Browser != nil && (deps.Results == nil || deps.Codec == nil)) || (deps.Results != nil && deps.ResultBytesLimit < 1) {
		return nil, Invalid
	}
	queue, err := turn.NewQueue(scope.ProfileID, scope.BackendGeneration)
	if err != nil {
		return nil, err
	}
	head, err := deps.Journal.OpenFresh(ctx, scope)
	if err != nil || head == nil || head.Scope != scope || head.Revision != 0 {
		return nil, Unsettled
	}
	if ctx.Err() != nil {
		return nil, Cancelled
	}
	return &Service{scope: scope, root: head.Root, deps: deps, queue: queue, handles: make(map[string]*Handle), usedVerifications: make(map[string]bool), providerOwners: make(map[string]turn.TurnBinding)}, nil
}

func (h *Handle) Binding() turn.TurnBinding {
	if h == nil {
		return turn.TurnBinding{}
	}
	return h.fixed
}

// WithCurrent only reads live memory under the owner's actual gate. No journal
// read, browser effect or Computer reacquisition occurs at entry or in this path.
func (h *Handle) WithCurrent(ctx context.Context, inspect func(*capability.CurrentTurn) error) error {
	if h == nil || h.owner == nil || ctx == nil || inspect == nil {
		return Invalid
	}
	if ctx.Err() != nil {
		return Cancelled
	}
	s := h.owner
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if ctx.Err() != nil {
		return Cancelled
	}
	if s.handles[h.fixed.OperationID] != h {
		return Mismatch
	}
	view, err := s.queue.Snapshot(identity(h.fixed))
	if err != nil {
		return Unsettled
	}
	persistence := capability.Committed
	if s.unknown || s.revision == math.MaxUint64 || s.fence == math.MaxUint64 {
		persistence = capability.UnknownCommit
	} else if s.pending != nil || s.retiring {
		persistence = capability.PendingCommit
	}
	var current *capability.CurrentTurn
	// Unknown and pending closure cannot be converted into settled absence.
	if !h.closed || persistence != capability.Committed || view.Phase == turn.Unknown {
		current = &capability.CurrentTurn{Binding: h.fixed, Turn: view, Persistence: persistence}
	}
	if err := inspect(current); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return Cancelled
	}
	return nil
}

// AdmitCommand is one new turn's route correlation and intent digest.
type AdmitCommand struct {
	Binding turn.TurnBinding
	Digest  string
}

// AdmitResult is the live handle only this owner mints.
type AdmitResult struct{ Admission *Handle }

func (s *Service) Admit(ctx context.Context, cmd AdmitCommand) (*AdmitResult, error) {
	h, err := s.admit(ctx, cmd.Binding, cmd.Digest, nil)
	if err != nil {
		return nil, err
	}
	return &AdmitResult{Admission: h}, nil
}

func (s *Service) admit(ctx context.Context, binding turn.TurnBinding, digest string, conversation *Conversation) (*Handle, error) {
	if s == nil || ctx == nil {
		return nil, Invalid
	}
	if !validBinding(binding) || binding.ProfileID != s.scope.ProfileID || binding.BackendGeneration != s.scope.BackendGeneration {
		return nil, Mismatch
	}
	s.deps.Gate.Lock()
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	if existing := s.handles[binding.OperationID]; existing != nil {
		defer s.deps.Gate.Unlock()
		if conversation != nil {
			if !existing.replays(binding, digest, conversation) {
				return nil, turn.Conflict
			}
			return existing, nil
		}
		if existing.fixed != binding || existing.digest != digest || existing.closed {
			return nil, turn.Conflict
		}
		return existing, nil
	}
	if conversation != nil && conversation.previous != nil && !conversation.previous.followable() {
		s.deps.Gate.Unlock()
		return nil, turn.Conflict
	}
	if conversation != nil && conversation.retained != nil && conversation.previous == nil {
		if _, exists := s.providerOwners[conversation.target.ConversationID]; exists {
			s.deps.Gate.Unlock()
			return nil, turn.Conflict
		}
	}
	candidate := s.queue.Clone()
	after, err := candidate.Admit(identity(binding), digest)
	if err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	h := &Handle{owner: s, fixed: binding, digest: digest}
	if conversation != nil {
		h.conversation, h.target, h.prompt = conversation, conversation.target, conversation.input.Prompt
		h.sendAuthorization = conversation.sendAuthorization
		conversation.input.Prompt = ""
		conversation.handle = h
		h.unqueued = Busy
		h.output = output.New(OutputBytesLimit, conversation.target.PreviousUserTurnID, conversation.target.PreviousReplyID)
		h.frames, err = stream.New(streamScope(binding), stream.DefaultLimits())
		if err != nil {
			s.deps.Gate.Unlock()
			return nil, err
		}
	}
	m := s.begin(candidate, h, repo.JournalEntry{Binding: binding, Kind: "admit", After: after, IntentDigest: digest})
	s.deps.Gate.Unlock()
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	return h, nil
}

// Action describes closed, content-free transitions. Browser dispatch, result
// retention and cancellation have separate owning methods. Apply persists
// metadata outside the gate; it cannot execute native/browser/tool effects.
type Action string

const (
	Enqueue         Action = "enqueue"
	Accept          Action = "accept"
	AwaitOwner      Action = "await-owner"
	Resume          Action = "resume"
	Delta           Action = "delta"
	RequestComputer Action = "request-computer"
	ResolveComputer Action = "resolve-computer"
	Acknowledge     Action = "acknowledge"
	Settle          Action = "settle"
	SettlePrepared  Action = "settle-prepared"
	Release         Action = "release"
)

type Change struct {
	Action           Action
	Binding          turn.Binding
	Reservation      turn.Reservation
	Sequence         uint64
	CallID, ResultID string
	Quiescence       turn.QuiescenceEvidence
	Disposal         turn.DisposalEvidence
}

// ApplyCommand names the admitted turn and its one closed transition.
type ApplyCommand struct {
	Admission *Handle
	Change    Change
}

// ApplyResult is the turn as its committed journal entry left it.
type ApplyResult struct{ Turn turn.Snapshot }

func (s *Service) Apply(ctx context.Context, cmd ApplyCommand) (*ApplyResult, error) {
	view, err := s.transition(ctx, cmd.Admission, cmd.Change)
	if err != nil {
		return nil, err
	}
	return &ApplyResult{Turn: *view}, nil
}

func (s *Service) transition(ctx context.Context, h *Handle, change Change) (*turn.Snapshot, error) {
	m, err := s.stage(ctx, h, false, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		after, err := apply(q, h.fixed, change)
		return repo.JournalEntry{Binding: h.fixed, Kind: string(change.Action), Before: before, After: after, CallID: change.CallID, Quiescence: change.Quiescence, Disposal: change.Disposal, Closed: h.closed}, err
	})
	if err != nil {
		return nil, err
	}
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	view := m.entry.After
	return &view, nil
}

// CancelCommand names the admitted turn and the result its cancellation takes.
// Only tests cancel here: they write the entries that a stored journal can hold.
type CancelCommand struct {
	Admission *Handle
	ResultID  string
}

type CancelResult struct{ Turn turn.Snapshot }

// Cancel withdraws membership under Gate before journal IO. If it overtakes a
// pending write/effect, it fences that write and leaves the owner unresolved;
// no second journal writer, compensating effect or optimistic absence is started.
func (s *Service) Cancel(ctx context.Context, cmd CancelCommand) (*CancelResult, error) {
	h, resultID := cmd.Admission, cmd.ResultID
	m, err := s.stage(ctx, h, true, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		after, err := q.Cancel(identity(h.fixed), resultID)
		return repo.JournalEntry{Binding: h.fixed, Kind: "cancel", Before: before, After: after, Closed: true}, err
	})
	if err != nil {
		return nil, err
	}
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	return &CancelResult{Turn: m.entry.After}, nil
}

// FinishCommand is the terminal result of one bound turn and its delivery bytes.
type FinishCommand struct {
	Admission *Handle
	Binding   turn.Binding
	Result    turn.Result
	Payload   []byte
}

type FinishResult struct{ Turn turn.Snapshot }

// Finish retains the actual delivery bytes while current membership is withdrawn,
// then commits terminal metadata. A matching known retention reply is mandatory;
// byte storage is not a journal field and is never persisted by this owner.
func (s *Service) Finish(ctx context.Context, cmd FinishCommand) (*FinishResult, error) {
	view, err := s.finish(ctx, cmd.Admission, cmd.Binding, cmd.Result, cmd.Payload, nil)
	if err != nil {
		return nil, err
	}
	return &FinishResult{Turn: *view}, nil
}

// A conversation terminal is derived only from Observe's private staged state.
// The public generic Finish cannot fabricate a completed conversation envelope.
func (s *Service) finish(ctx context.Context, h *Handle, binding turn.Binding, result turn.Result, payload []byte, observed *output.State) (*turn.Snapshot, error) {
	if s == nil || s.deps.Results == nil {
		return nil, Unavailable
	}
	if len(payload) > s.deps.ResultBytesLimit {
		return nil, Invalid
	}
	var metadata conversation.Retained
	m, err := s.stage(ctx, h, true, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		if before.HasResult {
			return repo.JournalEntry{}, turn.Transition
		}
		if binding.Reservation.Identity != identity(h.fixed) {
			return repo.JournalEntry{}, Mismatch
		}
		if h.conversation != nil {
			if observed == nil || observed.Text() != string(payload) {
				return repo.JournalEntry{}, Invalid
			}
			metadata = retainedConversation(h, *observed)
			if !metadata.Valid(result, payload) {
				return repo.JournalEntry{}, Invalid
			}
		}
		after, err := q.Finish(binding, result)
		return repo.JournalEntry{Binding: h.fixed, Kind: "finish", Before: before, After: after, Closed: true}, err
	})
	if err != nil {
		return nil, err
	}
	if err := s.effectCurrent(ctx, m); err != nil {
		return nil, err
	}
	bytes := append([]byte(nil), payload...)
	if err := s.retainResult(ctx, m, store.RetainRequest{Binding: h.fixed, Result: result, Payload: bytes, Conversation: metadata}); err != nil {
		return nil, err
	}
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	view := m.entry.After
	return &view, nil
}

type mutation struct {
	retained       *store.RetainReceipt
	readWithdrawal bool
	promotion      *stagedConversation
	candidate      *turn.Queue
	handle         *Handle
	fence          uint64
	entry          repo.JournalEntry
	// undoes: the entry takes the place of this mutation's own pending intent.
	undoes bool
	// frames is the turn's buffer with its terminal frame, published by a cancel.
	frames *stream.Buffer
}

// stage derives a private candidate under Gate and withdraws ALL positive views
// before unlocked persistence/effects. This initial owner has one journal writer
// in flight, retaining coherent global queue/slot ownership without partial merge.
func (s *Service) stage(ctx context.Context, h *Handle, closing bool, derive func(*turn.Queue, turn.Snapshot) (repo.JournalEntry, error)) (*mutation, error) {
	if s == nil || ctx == nil || h == nil || h.owner != s {
		return nil, Invalid
	}
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if s.handles[h.fixed.OperationID] != h {
		return nil, Mismatch
	}
	// Refused ahead of any closure: an Enqueue here would reserve and Send the
	// turn past its check, and a Cancel would settle what its consumer holds.
	if h.staged != nil {
		if s.unknown {
			return nil, Unsettled
		}
		return nil, turn.Transition
	}
	if h.observing && ctx.Value(observationKey{}) != h {
		if closing {
			h.closed = true
			s.unknown = true
			return nil, Unsettled
		}
		return nil, Busy
	}
	if closing && s.pending != nil && ctx.Value(rereadKey{}) != h {
		h.closed = true
		s.unknown = true
		// Pointer plus monotonic closure invalidates the exact candidate even at
		// counter saturation. No late success may publish it or re-open the route.
		return nil, Unsettled
	}
	if err := s.settlementAvailable(ctx); err != nil {
		return nil, err
	}
	before, err := s.queue.Snapshot(identity(h.fixed))
	if err != nil {
		return nil, err
	}
	candidate := s.queue.Clone()
	entry, err := derive(candidate, before)
	if err != nil {
		return nil, err
	}
	if h.replaced && entry.Kind == string(Enqueue) {
		return nil, turn.Transition
	}
	if s.frozen {
		switch entry.Kind {
		case "cancel", "finish", "accept", "delta", "await-owner", "acknowledge", "settle", "settle-prepared", "release", "resolve-computer":
		default:
			return nil, Frozen
		}
	}
	if closing {
		h.closed = true
	}
	return s.begin(candidate, h, entry), nil
}

func (s *Service) begin(q *turn.Queue, h *Handle, entry repo.JournalEntry) *mutation {
	s.fence++ // available checks exhaustion before any candidate/IO
	m := &mutation{candidate: q, handle: h, fence: s.fence, entry: entry}
	s.pending = m
	return m
}

func (s *Service) available(ctx context.Context) error {
	if err := s.settlementAvailable(ctx); err != nil {
		return err
	}
	if s.frozen {
		return Frozen
	}
	return nil
}

func (s *Service) settlementAvailable(ctx context.Context) error {
	if ctx.Err() != nil {
		return Cancelled
	}
	if s.unknown || s.revision == math.MaxUint64 || s.fence == math.MaxUint64 {
		s.unknown = true
		return Unsettled
	}
	if s.pending != nil || s.retiring {
		return Busy
	}
	if s.retired != nil {
		return Frozen
	}
	return nil
}

// commit checks the same pending object, route, fence and revision BOTH before
// and after unlocked journal IO. A cancelled/late/mismatched reply never commits
// live positive state. A successful effect-intent commit stays pending until its
// separate effect settlement has also been durably acknowledged.
// Bare read withdrawal likewise retains its writer through the required ACK.
func (s *Service) commit(ctx context.Context, m *mutation, publish bool) error {
	s.deps.Gate.Lock()
	if err := s.current(ctx, m); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	if m.retained != nil {
		if (m.entry.Kind != "finish" && m.entry.Kind != "send-settled") || !m.entry.After.HasResult || m.entry.After.Result != m.retained.Result || m.entry.Binding != m.retained.Binding {
			s.unknown = true
			s.deps.Gate.Unlock()
			return Unsettled
		}
		m.entry.ResultPublication = m.retained.Publication
	}
	at := s.revision
	write := repo.JournalWrite{Scope: s.scope, PreviousRevision: at, Revision: at + 1, Entry: m.entry}
	if m.undoes {
		write.PreviousRevision, write.Revision = at-1, at
	}
	s.deps.Gate.Unlock()
	receipt, err := s.deps.Journal.Commit(ctx, write)
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if currentErr := s.current(ctx, m); currentErr != nil {
		return currentErr
	}
	if err != nil || receipt == nil || receipt.Write != write || s.revision != at {
		s.unknown = true
		return Unsettled
	}
	s.revision, s.queue = write.Revision, m.candidate
	if s.revision == math.MaxUint64 || s.fence == math.MaxUint64 {
		s.unknown = true
		return Unsettled
	}
	if publish {
		switch m.entry.Kind {
		case string(Enqueue):
			m.handle.unqueued = nil
		case "finish", "send-settled":
			if m.retained != nil {
				copy := *m.retained
				m.handle.retained = &copy
			}
		case "cancel":
			if m.readWithdrawal {
				return s.stageReadWithdrawalACK(m)
			}
			if m.undoes {
				// Nothing will start it, as if its queueing had been refused.
				m.handle.unqueued, m.handle.prompt = Unavailable, ""
			}
			if m.frames != nil {
				m.handle.prompt, m.handle.frames = "", m.frames
			}
			// A withdrawn promotion publishes its handle as the cancelled turn it is.
			if m.promotion != nil {
				m.publishPromotion()
			}
		case "promote-conversation":
			m.publishPromotion()
		case "admit":
			if c := m.handle.conversation; c != nil {
				// A latest turn that c does not follow was never queued.
				if c.previous != nil && c.root.latest != c.previous {
					c.root.latest.handle.replaced = true
				}
				c.root.latest = c
				if c.retained != nil && c.previous == nil {
					c.providerID = c.target.ConversationID
					s.providerOwners[c.providerID] = m.handle.fixed
				}
			}
		case "prepared", "accept":
			if c := m.handle.conversation; c != nil {
				if cid := m.entry.After.Binding.Document.ConversationID; cid != "" {
					c.providerID = cid
					s.providerOwners[cid] = m.handle.fixed
				}
			}
		case "request-computer":
			m.handle.unresolvedCallID = m.entry.CallID
		case "resolve-computer":
			m.handle.unresolvedCallID = ""
		case "acknowledge":
			if m.handle.ackRevision == 0 {
				m.handle.ackRevision = write.Revision
			}
		case "settle":
			if m.handle.settledRevision == 0 {
				m.handle.quiescence, m.handle.settledRevision = m.entry.Quiescence, write.Revision
			}
		case "settle-prepared":
			if m.handle.settledRevision == 0 {
				m.handle.disposal, m.handle.settledRevision = m.entry.Disposal, write.Revision
			}
		case "release":
			m.handle.releasedRevision = write.Revision
		}
		if s.handles[m.handle.fixed.OperationID] == nil {
			s.handles[m.handle.fixed.OperationID] = m.handle
		}
		s.pending = nil
	}
	return nil
}

func (s *Service) current(ctx context.Context, m *mutation) error {
	if ctx.Err() != nil {
		s.unknown = true
		return Cancelled
	}
	if s.unknown || s.pending != m || s.fence != m.fence || s.revision == math.MaxUint64 {
		s.unknown = true
		return Unsettled
	}
	return nil
}

func (s *Service) fail(m *mutation) error {
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if s.pending == m {
		s.unknown = true
	}
	return Unsettled
}

func identity(b turn.TurnBinding) turn.Identity {
	return turn.Identity{ProfileID: b.ProfileID, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TurnID: b.TurnID, OperationID: b.OperationID, Generation: b.TurnGeneration}
}

func validBinding(b turn.TurnBinding) bool {
	for _, value := range []string{b.ProfileID, b.BackendGeneration, b.OwnerID, b.SessionID, b.TaskID, b.ParticipantID, b.TurnID, b.OperationID} {
		if !opaque.Valid(value) {
			return false
		}
	}
	return b.TurnGeneration > 0
}
