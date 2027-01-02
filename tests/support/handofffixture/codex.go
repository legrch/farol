// Package handofffixture supplies what the tests of the handoff's capabilities and
// service share. The journal, the profile lifetime, the Task service and the
// capabilities are the real ones. The Codex client, the publication and the
// revision reader are scripted, so nothing here says anything about a real Codex.
package handofffixture

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// NewCodex is a server with no turn yet.
func NewCodex() *Codex {
	return &Codex{
		turns:    map[string]clientport.Observation{},
		messages: map[string]string{},
		sinks:    map[string]func(task.ExecutionEvent) error{},
	}
}

// Codex is one server that outlives the clients and the engine.
type Codex struct {
	mu         sync.Mutex
	Dispatched []task.Intent
	turns      map[string]clientport.Observation
	// Order has the turns as they started, and messages the ID each opens with.
	Order    []string
	messages map[string]string
	// steered has the IDs of the messages each turn took. Unnamed is a Codex that
	// keeps none, and Unread one whose turn's items cannot be read.
	steered map[string][]string
	Unnamed bool
	Unread  bool
	// sinks take what a running turn reports after its dispatch has answered.
	sinks map[string]func(task.ExecutionEvent) error
	// Lost is where the answer to a write goes missing, empty for nowhere: "start"
	// before the thread is known, "thread" after it was recorded, "turn" once the
	// turn runs or the control was taken, "recorded" after that was recorded too.
	Lost string
	// Stale names a prior turn acknowledged in place of an unidentifiable launch.
	Stale string
	// Down answers no read, and costs a client that asks its one connection.
	Down         bool
	ObserveFails bool
	// Hang holds a read of a turn until its context ends, when set.
	Hang chan struct{}
	// Seen runs once a turn was read, before anything of it is stored.
	Seen func()
	// Taken runs once Codex has acknowledged a stop, before its receipt is stored.
	Taken func()
	// Threaded runs once the thread of a start is recorded, before its turn.
	Threaded func()
	// Began runs once Codex runs a turn, before Farol records it.
	Began func()
	// Reported is what an ended turn says it did, nil when it cannot be read, and
	// Asked has the turns that were asked for it. Reading runs during such a read.
	Reported *task.TurnEvidence
	Asked    []task.Reference
	Reading  func()
}

type CodexClient struct {
	*Codex
	binding  task.Binding
	dispatch func(context.Context, task.Intent) error
	Closed   atomic.Bool
	// Blocked is what the real client becomes after an unknown outcome.
	Blocked atomic.Bool
	// Severed is a client that lost its one connection.
	Severed atomic.Bool
}

func (c *CodexClient) Ended() task.Reference       { return task.Reference{} }
func (c *CodexClient) Close(context.Context) error { c.Closed.Store(true); return nil }
func (c *CodexClient) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	if c.Blocked.Load() || c.Closed.Load() {
		return task.Capabilities{}, domain.ErrUnknown
	}
	return task.Capabilities{
		Create:   true,
		Continue: true,
		Message:  true,
		Cancel:   true,
	}, nil
}

// Dispatch records a thread before it starts a turn in it, and a control only
// once it was taken, as the real one does. It asks before each write, and one that
// it kept back is a refusal.
func (c *CodexClient) Dispatch(ctx context.Context, d clientport.Dispatch, record func(task.Reference) error) (task.Receipt, error) {
	kept := func() (task.Receipt, error) {
		c.Blocked.Store(true)
		return task.Receipt{
			State: task.Rejected,
			Code:  task.NotSent,
		}, nil
	}
	if c.dispatch(ctx, d.Intent) != nil {
		return kept()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	i, at := d.Intent, d.Intent.Expected
	if i.Action == task.Cancel && c.turns[at.TurnID].Lifecycle != task.Running {
		return task.Receipt{
			State: task.Rejected,
			Code:  "CODEX_ACTIVE_TURN_REQUIRED",
		}, nil
	}
	c.Dispatched = append(c.Dispatched, i)
	unknown := task.Receipt{State: task.Uncertain}
	c.Blocked.Store(c.Lost != "")
	if c.Lost == "start" {
		return unknown, nil
	}
	if i.Action == task.Message {
		if c.steered == nil {
			c.steered = map[string][]string{}
		}
		c.steered[at.TurnID] = append(c.steered[at.TurnID], i.OperationID)
	}
	if i.Action == task.Create {
		at.ThreadID = "thread-" + i.TaskID
		if err := record(at); err != nil {
			return unknown, err
		}
		if c.Threaded != nil {
			c.Threaded()
		}
	}
	if c.Lost == "thread" {
		return unknown, nil
	}
	if i.Action == task.Create {
		if c.dispatch(ctx, i) != nil {
			return kept()
		}
	}
	if i.Action == task.Create || i.Action == task.Continue {
		at.TurnID = "turn-" + i.OperationID
		if c.Stale != "" {
			c.Starts(at, "")
			at.TurnID = c.Stale
		} else {
			c.Starts(at, i.OperationID)
		}
		if c.Began != nil {
			c.Began()
		}
	}
	if c.Lost == "turn" {
		return unknown, nil
	}
	if err := record(at); err != nil || c.Lost == "recorded" {
		return unknown, err
	}
	return task.Receipt{
		State:           task.Known,
		Reference:       at,
		Lifecycle:       task.Running,
		CancelRequested: i.Action == task.Cancel,
	}, nil
}

// Starts adds a running turn. The caller holds the lock.
func (c *Codex) Starts(at task.Reference, messageID string) {
	c.messages[at.TurnID] = messageID
	c.turns[at.TurnID], c.Order = clientport.Observation{
		Reference: at,
		Lifecycle: task.Running,
	}, append(c.Order, at.TurnID)
}

// DispatchObserved is what the Task service calls on the real client too. A turn
// that cannot deliver its events costs the client its connection.
func (c *CodexClient) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	d, record, event := input.Dispatch, input.Progress, input.Record

	receipt, err := c.Dispatch(ctx, d, record)
	if err != nil || receipt.State != task.Known {
		return receipt, err
	}
	if i := d.Intent; i.Action == task.Create || i.Action == task.Continue {
		sequence := uint64(0)
		c.mu.Lock()
		c.sinks[i.OperationID] = func(e task.ExecutionEvent) error {
			if c.Closed.Load() {
				return nil
			}
			sequence++
			e.RunID, e.DispatchID, e.StreamID, e.Generation, e.SourceSequence, e.TimestampMillis = i.TaskID, i.OperationID, "stream", 1, sequence, 1
			e.Source, e.Reference = task.RuntimeEvidence, receipt.Reference
			err := event(context.Background(), e)
			if err != nil {
				c.Closed.Store(true)
			}
			return err
		}
		c.mu.Unlock()
	} else if i.Action == task.Cancel && c.Taken != nil {
		c.Taken()
	}
	return receipt, nil
}
func (c *CodexClient) Observe(ctx context.Context, input clientport.ObserveParams) (clientport.Observation, error) {
	binding, at := input.Binding, input.At

	c.mu.Lock()
	defer c.mu.Unlock()
	if binding != c.binding || !at.Complete(task.Codex) {
		return clientport.Observation{}, domain.ErrIdentity
	}
	if c.Hang != nil {
		c.Hang <- struct{}{}
		<-ctx.Done()
	}
	if c.ObserveFails || !c.connected(ctx) {
		return clientport.Observation{}, domain.ErrUnknown
	}
	if c.Seen != nil {
		c.Seen()
	}
	return c.turns[at.TurnID], nil
}

// connected is false for good once a read has failed. The caller holds the lock.
func (c *CodexClient) connected(ctx context.Context) bool {
	if c.Down || ctx.Err() != nil {
		c.Severed.Store(true)
	}
	return !c.Severed.Load() && !c.Closed.Load()
}

func (c *CodexClient) FindSteering(ctx context.Context, input clientport.FindSteeringParams) (*string, error) {
	binding, at, messageID := input.Binding, input.Turn, input.MessageID

	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case binding != c.binding || !at.Complete(task.Codex):
		return nil, domain.ErrIdentity
	case c.Unnamed:
		return nil, domain.ErrUnsupported
	case c.Unread || !c.connected(ctx):
		return nil, domain.ErrUnknown
	}
	if slices.Contains(c.steered[at.TurnID], messageID) {
		return &messageID, nil
	}
	return nil, nil
}

func (c *CodexClient) Lifecycle(ctx context.Context, input clientport.LifecycleParams) (task.Lifecycle, error) {
	binding, at := input.Binding, input.Turn

	seen, err := c.Observe(ctx, clientport.ObserveParams{
		Binding: binding,
		At:      at,
	})
	return seen.Lifecycle, err
}

// FindNewTurn finds the one turn after the known one, if that opens with the message.
func (c *CodexClient) FindNewTurn(ctx context.Context, input clientport.FindNewTurnParams) (*string, error) {
	binding, known, messageID := input.Binding, input.Known, input.MessageID

	c.mu.Lock()
	defer c.mu.Unlock()
	if binding != c.binding || known.ThreadID == "" {
		return nil, domain.ErrIdentity
	}
	if !c.connected(ctx) {
		return nil, domain.ErrUnknown
	}
	found, passed := []string{}, known.TurnID == ""
	for _, id := range c.Order {
		if passed && c.turns[id].Reference.ThreadID == known.ThreadID {
			found = append(found, id)
		}
		passed = passed || id == known.TurnID
	}
	if len(found) != 1 || c.messages[found[0]] != messageID {
		return nil, nil
	}
	return &found[0], nil
}
func (c *Codex) Sent() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.Dispatched) }

// Report delivers one more event of a turn, if somebody listens to it.
func (c *Codex) Report(operation string, event task.ExecutionEvent) error {
	c.mu.Lock()
	sink := c.sinks[operation]
	c.mu.Unlock()
	if sink == nil {
		return nil
	}
	return sink(event)
}
func (c *Codex) End(operation string, as task.Lifecycle, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	turn := c.turns["turn-"+operation]
	turn.Lifecycle, turn.Result = as, text
	c.turns["turn-"+operation] = turn
}

func (c *CodexClient) Evidence(_ context.Context, input clientport.EvidenceParams) (task.TurnEvidence, error) {
	at := input.At

	c.mu.Lock()
	defer c.mu.Unlock()
	c.Asked = append(c.Asked, at)
	if c.Reading != nil {
		c.Reading()
	}
	if c.Reported == nil {
		return task.TurnEvidence{}, domain.ErrUnknown
	}
	return *c.Reported, nil
}
