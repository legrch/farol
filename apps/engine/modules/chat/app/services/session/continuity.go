package session

// Continuity of a ChatGPT conversation behind a Codex host: the host asks to
// compact, is handed a replacement, and later turns carry or lack the marker
// that proves it took it. Calls about one task run one at a time; tasks do not
// wait for each other. Which checkpoints reached a conversation, and what the
// host confirmed, is kept in memory only: after a restart the first turn
// repeats the context once, which is harmless, while losing it would not be.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	OptionsInvalid       Code = "CODEX_CONTEXT_CONTINUITY_OPTIONS_INVALID"
	RequestInvalid       Code = "HOST_COMPACTION_REQUEST_INVALID"
	SourceChanged        Code = "HOST_COMPACTION_SOURCE_MISMATCH"
	ForeignBinding       Code = "HOST_COMPACTION_BINDING_MISMATCH"
	CheckpointInvalid    Code = "HOST_CHECKPOINT_INVALID"
	CheckpointNotFound   Code = "HOST_CHECKPOINT_NOT_FOUND"
	SourceStoreFailed    Code = "FAROL_COMPACTION_SOURCE_STORE_FAILED"
	StateFailed          Code = "FAROL_COMPACTION_STATE_FAILED"
	ReconciliationFailed Code = "FAROL_COMPACTION_RECONCILIATION_FAILED"
	SummaryBlocked       Code = "FAROL_COMPACTION_SUMMARY_BLOCKED"
	SummaryUnknown       Code = "FAROL_COMPACTION_SUMMARY_OUTCOME_UNKNOWN"
	BudgetExceeded       Code = "COMPACTION_BUDGET_EXCEEDED"
)

const (
	// promptCharacters is the whole prompt a turn may carry; turnReserve of it
	// is kept for the new message and the host's relay instruction.
	promptCharacters = 128 * 1024
	turnReserve      = 16 * 1024
	// contentBytes bounds a checkpoint's content.
	contentBytes = 256 * 1024
	nameLimit    = 160
)

// handoffLimits are conservative ceilings of the encoded replacement, not token
// estimates.
func handoffLimits() session.HandoffLimits {
	return session.HandoffLimits{
		Content: contentBytes, RetainedTail: 64 * 1024, Handoff: 128 * 1024, NextPrompt: promptCharacters - turnReserve,
	}
}

// LimitsQuery asks what the desktop's codec must hold a replacement to.
type LimitsQuery struct{}

// LimitsResult is what every replacement of this owner is held to.
type LimitsResult struct{ Limits session.HandoffLimits }

// Limits answers the ceilings of a handoff, which the desktop applies where it
// writes the host's wire shapes.
func (c *Continuity) Limits(context.Context, LimitsQuery) (*LimitsResult, error) {
	return &LimitsResult{Limits: handoffLimits()}, nil
}

// ContinuityDependencies are what continuity needs of the outside.
type ContinuityDependencies struct {
	Owner, Profile string
	// Live says whether a task is live in the product. A thread that is not
	// has no epoch to continue: what the store still holds under its binding is
	// left of a closed task and never goes into a turn. Nil means every one is.
	Live  func(taskID string) bool
	Store repo.ContextStore
	// Tasks and Fences serve a start and the close of a task.
	Tasks  repo.ContextTasks
	Fences client.ContextFences
	Engine client.ContextEngine
	Codec  client.ContextCodec
	Clock  client.ContextClock
	IDs    client.ContextIDs
	// Gate is this continuity's own: nothing outside the process is called
	// under it.
	Gate owner.Gate
	// Persisted, when set, hears of each durable state.
	Persisted func(session.Session)
	// Records, when set, keeps what a start concluded.
	Records repo.ContextRecoveries
}

// Continuity owns the compactions of one provider profile.
type Continuity struct {
	deps       ContinuityDependencies
	compaction *Compaction

	turns map[string]chan struct{}
	// The maps below live as long as the process.
	confirmations map[string]string
	delivered     map[string]bool
	requests      map[string]session.HostCompaction
	preflights    map[string]built
}

type built struct {
	replacement any
	refusal     string
	// unheard: the codec could not say, so refusal is no verdict.
	unheard bool
}

func NewContinuity(deps ContinuityDependencies) (*Continuity, error) {
	if !session.Named(deps.Owner) || !session.Named(deps.Profile) {
		return nil, OptionsInvalid
	}
	c := &Continuity{
		deps: deps, turns: map[string]chan struct{}{}, confirmations: map[string]string{},
		delivered: map[string]bool{}, requests: map[string]session.HostCompaction{}, preflights: map[string]built{},
	}
	port := adapter{c}
	c.compaction = NewCompaction(CompactionDependencies{
		Store: deps.Store, Summarizer: port, Host: port, Retirement: port, Clock: deps.Clock, IDs: deps.IDs,
		Gate: deps.Gate, MaximumContent: contentBytes, Persisted: deps.Persisted,
	})
	return c, nil
}

// lane holds one call about a task at a time.
func (c *Continuity) lane(task string) chan struct{} {
	c.deps.Gate.Lock()
	defer c.deps.Gate.Unlock()
	held := c.turns[task]
	if held == nil {
		held = make(chan struct{}, 1)
		c.turns[task] = held
	}
	return held
}

// idle is the end of a call that runs only when no other call about the task
// does, or false.
func (c *Continuity) idle(task string) (func(), bool) {
	held := c.lane(task)
	select {
	case held <- struct{}{}:
		return func() { <-held }, true
	default:
		return nil, false
	}
}

// turn waits until no other call about the task runs, and returns its end.
func (c *Continuity) turn(ctx context.Context, task string) (func(), error) {
	held := c.lane(task)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case held <- struct{}{}:
		return func() { <-held }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// bounded reports whether each is a name the records can hold.
func bounded(names ...string) bool {
	for _, name := range names {
		if _, ok := session.Text(name, nameLimit); !ok {
			return false
		}
	}
	return true
}

// binding is the context of one thread: the thread is the task and the session.
func (c *Continuity) binding(threadID, modelID string) session.Binding {
	mode := modelID[strings.LastIndexByte(modelID, '/')+1:]
	if !session.Named(mode) {
		mode = "default"
	}
	return session.Binding{
		OwnerID: c.deps.Owner, TaskID: threadID, HostThreadID: threadID, SessionID: threadID,
		ProviderProfileID: c.deps.Profile, ModelID: modelID, Mode: mode,
	}
}

// digest names a value by the first 40 digits of its JSON spelling's SHA-256.
func digest(values ...any) string {
	sum := sha256.Sum256(session.Encode(values))
	return hex.EncodeToString(sum[:])[:40]
}

func operationID(threadID, turnID, boundary string) string {
	return "compact-" + digest(threadID, turnID, boundary)
}

// classified is the code of a session that cannot go on, or empty.
func classified(s session.Session) Code {
	switch s.Phase {
	case session.Blocked:
		if s.BlockedCode != nil && *s.BlockedCode == string(BudgetExceeded) {
			return BudgetExceeded
		}
		return SummaryBlocked
	case session.OutcomeUnknown:
		return SummaryUnknown
	}
	return ""
}

func spelled(value any) string { return string(session.Encode(value)) }

// ReplaceCommand is one compaction request of the host.
type ReplaceCommand struct{ Compaction session.HostCompaction }

// ReplaceResult is the replacement the host takes, as the codec built it.
type ReplaceResult struct{ Replacement any }

// Replace compacts a thread for the host and answers the replacement of its
// history. A repeated request answers from what is stored, or takes the
// compaction up where it stands without sending its summary again.
func (c *Continuity) Replace(ctx context.Context, cmd ReplaceCommand) (*ReplaceResult, error) {
	request := cmd.Compaction
	if !bounded(request.ThreadID, request.TurnID, request.ModelID, request.SourceBoundary) {
		return nil, RequestInvalid
	}
	end, err := c.turn(ctx, request.ThreadID)
	if err != nil {
		return nil, err
	}
	defer end()
	binding := c.binding(request.ThreadID, request.ModelID)
	operation := operationID(request.ThreadID, request.TurnID, request.SourceBoundary)
	if result, done, err := c.replay(ctx, binding, operation, request); done {
		return result, err
	}
	if err := c.overtake(ctx, binding, operation, request); err != nil {
		return nil, err
	}
	source, err := c.source(ctx, binding, operation, request)
	if err != nil {
		return nil, SourceStoreFailed
	}
	if source.SourceBoundary != request.SourceBoundary || source.Variant != request.Variant ||
		spelled(source.History) != spelled(request.History) {
		return nil, SourceChanged
	}

	c.deps.Gate.Lock()
	c.requests[operation] = request
	delete(c.preflights, operation)
	c.deps.Gate.Unlock()
	compacted, err := c.compaction.Compact(ctx, CompactCommand{
		Binding: binding,
		Request: session.Request{OperationID: operation, Source: source.Source, SourceBoundary: source.SourceBoundary},
	})
	c.deps.Gate.Lock()
	preflight, checked := c.preflights[operation]
	delete(c.requests, operation)
	delete(c.preflights, operation)
	c.deps.Gate.Unlock()
	if err != nil {
		if checked && preflight.unheard {
			return nil, Code(preflight.refusal)
		}
		return nil, StateFailed
	}
	if code := classified(compacted.Session); code != "" {
		if checked && preflight.refusal != "" {
			return nil, Code(preflight.refusal)
		}
		return nil, code
	}
	if compacted.Checkpoint == nil {
		return nil, CheckpointNotFound
	}
	if !checked {
		preflight = c.build(request, *compacted.Checkpoint)
	}
	return preflight.result()
}

func (c *Continuity) build(request session.HostCompaction, checkpoint session.Envelope) built {
	replacement, refusal, err := c.deps.Codec.Build(request, checkpoint, handoffLimits())
	if err != nil {
		return built{refusal: preflightFailed, unheard: true}
	}
	return built{replacement: replacement, refusal: refusal}
}

func (b built) result() (*ReplaceResult, error) {
	if b.refusal != "" {
		return nil, Code(b.refusal)
	}
	return &ReplaceResult{Replacement: b.replacement}, nil
}

// replay answers a request whose compaction is the last one completed.
func (c *Continuity) replay(ctx context.Context, binding session.Binding, operation string, request session.HostCompaction) (*ReplaceResult, bool, error) {
	current, found, err := c.deps.Store.Load(ctx, binding)
	if err != nil {
		return nil, true, SourceStoreFailed
	}
	completed := current.LastCompletedRequest
	if !found || current.Phase != session.Active || completed == nil || completed.OperationID != operation {
		return nil, false, nil
	}
	if completed.SourceBoundary != request.SourceBoundary {
		return nil, true, SourceChanged
	}
	var checkpoint session.Envelope
	if id := current.LastCheckpointID; id != nil {
		if checkpoint, found, err = c.deps.Store.Checkpoint(ctx, binding, *id); err != nil {
			return nil, true, SourceStoreFailed
		}
	} else {
		found = false
	}
	if !found || checkpoint.Binding != binding || !answers(checkpoint, *completed) {
		return nil, true, CheckpointInvalid
	}
	result, err := c.build(request, checkpoint).result()
	return result, true, err
}

// answers reports whether a checkpoint is the one of a request.
func answers(c session.Envelope, r session.Request) bool {
	return c.OperationID == r.OperationID && c.Source == r.Source && c.SourceBoundary == r.SourceBoundary
}

// settle settles the compaction a thread is left in, if it can be, so that
// what comes next meets a phase with a rule of its own.
func (c *Continuity) settle(ctx context.Context, binding session.Binding) {
	current, found, err := c.deps.Store.Load(ctx, binding)
	if err == nil && found && current.Binding == binding && current.Operation != nil {
		c.compaction.Settle(ctx, CompactCommand{Binding: binding, Request: current.Operation.Request})
	}
}

// confirmedByHost reports a compaction past its offer: the host holds it.
func confirmedByHost(s session.Session) bool {
	return s.Operation != nil && s.Phase != session.HandoffOffered && finishable(s)
}

// finish takes an offered compaction the host took to its next epoch. It asks
// for no summary and offers nothing: what is left is to retire the source.
func (c *Continuity) finish(ctx context.Context, current session.Session, reference string) error {
	earlier := CompactCommand{Binding: current.Binding, Request: current.Operation.Request}
	id := current.Operation.CheckpointID
	if current.Phase == session.HandoffOffered && id != nil {
		c.confirmed(*id, reference)
	}
	compacted, err := c.compaction.Compact(ctx, earlier)
	if err != nil || compacted.Session.Phase != session.Active {
		return StateFailed
	}
	c.forget(ctx, earlier, id)
	return nil
}

// forget drops what this process and the store keep beside a compaction that is
// over. An original that stays is removed with its task.
func (c *Continuity) forget(ctx context.Context, over CompactCommand, checkpointID *string) {
	_ = c.deps.Store.DeleteSource(context.WithoutCancel(ctx), over.Binding, over.Request.OperationID)
	if checkpointID != nil {
		c.deps.Gate.Lock()
		defer c.deps.Gate.Unlock()
		delete(c.confirmations, *checkpointID)
	}
}

// overtake ends an earlier compaction of the thread before the next one is
// begun. One the host confirmed, or names in its history, is finished; a
// history without its checkpoint shows that the host never will, so it is given
// up, and no host sees two checkpoints of one epoch.
func (c *Continuity) overtake(ctx context.Context, binding session.Binding, operation string, request session.HostCompaction) error {
	var current session.Session
	other := func() (bool, error) {
		stored, found, err := c.deps.Store.Load(ctx, binding)
		if err != nil {
			return false, SourceStoreFailed
		}
		current = stored
		return found && current.Binding == binding && current.Operation != nil &&
			current.Operation.OperationID != operation, nil
	}
	if earlier, err := other(); !earlier {
		return err
	}
	c.settle(ctx, binding)
	if earlier, err := other(); !earlier {
		return err
	}
	id := current.Operation.CheckpointID
	named := id != nil && slices.Contains(session.Checkpoints(request.History), *id)
	switch {
	case confirmedByHost(current) || (current.Phase == session.HandoffOffered && named):
		reference := ""
		if id != nil {
			reference = "host-" + digest(request.ThreadID, request.TurnID, *id)
		}
		return c.finish(ctx, current, reference)
	case current.Unconfirmed():
		given := CompactCommand{Binding: binding, Request: current.Operation.Request}
		if c.compaction.GiveUp(ctx, given) != nil {
			return StateFailed
		}
		c.forget(ctx, given, id)
	}
	return nil
}

// source is the kept original of an operation, kept now when there is none: it
// is durable before any summary of it is asked for.
func (c *Continuity) source(ctx context.Context, binding session.Binding, operation string, request session.HostCompaction) (session.Original, error) {
	original, found, err := c.deps.Store.Source(ctx, binding, operation)
	if err != nil || found {
		return original, err
	}
	selected, err := c.deps.Engine.Select(ctx, binding, request.Variant, session.Copy(request.History).([]any))
	if err != nil {
		return session.Original{}, err
	}
	original = session.Original{
		OperationID: operation, Binding: binding, Source: selected, SourceBoundary: request.SourceBoundary,
		Variant: request.Variant, History: request.History,
	}
	return original, c.deps.Store.PutSource(ctx, original)
}
