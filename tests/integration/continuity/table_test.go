//go:build darwin || linux

package continuity_test

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	chat "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// The table of the reference page: what a thread gets for each event after its
// compaction was left somewhere, by a process that ended or a step that failed.

type event string

const (
	onTurn    event = "a turn without a marker"
	onEarlier event = "a turn with the earlier marker"
	onMarker  event = "a turn with its marker"
	onNew     event = "a new compaction"
	onNamed   event = "a new compaction naming it"
	onAgain   event = "the same request"
	onClose   event = "the task closed"
	onSweep   event = "a start after the close"
)

var second = later("turn-3", "message-3")

// left is one way a compaction is left.
type left struct {
	name    string
	arrange func(*testing.T, *flaky, *chat.Continuity)
	phase   session.Phase
	// offered: the host was given the checkpoint and may carry its marker.
	// confirmed: its history then holds no earlier one.
	offered, confirmed bool
	// started is the phase a start leaves.
	started session.Phase
	refused []event
	// resends: the same request is the first to type the summary.
	resends bool
	// unresolved counts the fences a start leaves up.
	unresolved int
	// restarts limits the runs: by default an event meets both the process that
	// left the compaction and a later one.
	restarts []bool
}

func asks(c *flaky, continuity *chat.Continuity) {
	_ = replace(continuity, second)
}

func confirming(fail func(*flaky)) func(*testing.T, *flaky, *chat.Continuity) {
	return func(t *testing.T, c *flaky, continuity *chat.Continuity) {
		if err := replace(continuity, second); err != nil {
			t.Fatal(err)
		}
		fail(c)
		_ = c.shows(t, continuity, "checkpoint-2")
	}
}

func active(s session.Session) bool { return s.Phase == session.Active && s.Operation == nil }

func observed(s session.Session) bool {
	return s.Phase == session.CheckpointRequested && s.Operation.SummaryDispatch == session.Observed
}

func lost() (client.PageAnswer, error) { return client.PageAnswer{}, client.ErrAskLost }

func unpressed() (client.PageAnswer, error) {
	return client.PageAnswer{State: client.PageNotSubmitted}, nil
}

// unresolved is what stays refused: a summary that may have left and was not
// seen to end, which nothing may send again.
var unresolved = []event{onTurn, onEarlier, onNew, onAgain, onClose, onSweep}

var table = []left{
	{name: "quiescing", phase: session.Quiescing, started: session.Active, resends: true,
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.save = phase(session.CheckpointRequested)
			asks(c, continuity)
		}},
	{name: "requested, nothing asked", phase: session.CheckpointRequested, started: session.Active,
		// The request that asks again is told it was not submitted, and its
		// retry sends.
		refused: []event{onAgain},
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.open, c.save = true, active
			asks(c, continuity)
		}},
	{name: "requested, summary kept", phase: session.CheckpointRequested, started: session.DurablyStored,
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.save = observed
			asks(c, continuity)
		}},
	{name: "observed, summary kept", phase: session.CheckpointRequested, started: session.DurablyStored,
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.save = phase(session.Validated)
			asks(c, continuity)
		}},
	{name: "requested, summary and its send kept", phase: session.CheckpointRequested,
		started: session.DurablyStored,
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.attempt, c.save = true, observed
			asks(c, continuity)
		}},
	// The refusal of a check, and the failure of a send before its note, are
	// recorded in two writes: the second one is lost.
	{name: "refused by the check, block not stored", phase: session.CheckpointRequested, started: session.Active,
		refused: []event{onAgain},
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.refuses, c.save = true, phase(session.Blocked)
			asks(c, continuity)
		}},
	{name: "send failed unnoted, unknown not stored", phase: session.CheckpointRequested, started: session.Active,
		refused: []event{onAgain},
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.breaks, c.save = true, phase(session.OutcomeUnknown)
			asks(c, continuity)
		}},
	{name: "validated", phase: session.Validated, started: session.Validated,
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.unwritten = true
			asks(c, continuity)
		}},
	{name: "durably stored", phase: session.DurablyStored, started: session.DurablyStored,
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.unbuilt = true
			asks(c, continuity)
		}},
	{name: "offered", phase: session.HandoffOffered, started: session.HandoffOffered, offered: true,
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) { asks(c, continuity) }},
	{name: "offered, send kept", phase: session.HandoffOffered, started: session.HandoffOffered, offered: true,
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.attempt = true
			asks(c, continuity)
		}},
	{name: "confirmed", phase: session.HostContextConfirmed, started: session.HostContextConfirmed,
		offered: true, confirmed: true,
		arrange: confirming(func(c *flaky) { c.save = phase(session.OldEpochRetired) })},
	{name: "retirement failed", phase: session.OutcomeUnknown, started: session.OutcomeUnknown,
		offered: true, confirmed: true,
		arrange: confirming(func(c *flaky) { c.unreset = true })},
	{name: "retired", phase: session.OldEpochRetired, started: session.OldEpochRetired,
		offered: true, confirmed: true,
		arrange: confirming(func(c *flaky) { c.save = active })},
	// The page said nothing was pressed, and the record of the send could not
	// be removed. Only the process that heard it knows.
	{name: "unsent, attempt kept", phase: session.CheckpointRequested, started: session.Active,
		refused: []event{onAgain}, restarts: []bool{false},
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.ends, c.attempt = unpressed, true
			asks(c, continuity)
		}},
	{name: "unsent, attempt kept, after a restart", phase: session.CheckpointRequested,
		started: session.CheckpointRequested, refused: unresolved, restarts: []bool{true}, unresolved: 1,
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.ends, c.attempt = unpressed, true
			asks(c, continuity)
		}},
	{name: "may have left", phase: session.CheckpointRequested, started: session.CheckpointRequested,
		refused: unresolved, unresolved: 1,
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.ends, c.save = lost, observed
			asks(c, continuity)
		}},
	{name: "outcome unknown", phase: session.OutcomeUnknown, started: session.OutcomeUnknown,
		refused: unresolved, unresolved: 1,
		arrange: func(_ *testing.T, c *flaky, continuity *chat.Continuity) {
			c.ends = lost
			asks(c, continuity)
		}},
}

// arranged is a thread that stands on the checkpoint of a first compaction, with
// its second one left as the row says, met by that process or a later one.
func arranged(t *testing.T, row left, restarted bool) (*flaky, *chat.Continuity) {
	t.Helper()
	c := faulty(t)
	continuity := begun(t, c)
	if err := replace(continuity, compaction); err != nil {
		t.Fatal(err)
	}
	c.takes(t, continuity, "checkpoint-1")
	row.arrange(t, c, continuity)
	c.stands(t, row.phase, 2)
	if restarted {
		continuity = begun(t, c)
	}
	return c, continuity
}

func (c *flaky) closed(t *testing.T) bool {
	t.Helper()
	_, found, err := c.Load(ctx, binding)
	if err != nil {
		t.Fatal(err)
	}
	return !found
}

func TestEveryLeftCompactionMeetsEveryEvent(t *testing.T) {
	restored := func(t *testing.T, continuity *chat.Continuity, tasks ...string) *chat.RestoreResult {
		t.Helper()
		result, err := continuity.Restore(ctx, chat.RestoreCommand{Tasks: tasks, Loaded: true, ModelID: binding.ModelID})
		if err != nil {
			t.Fatal(err)
		}
		if result.Fence.Status != chat.FenceReconciled {
			t.Fatal(result.Fence)
		}
		return result
	}
	for _, row := range table {
		events := []event{onTurn, onNew, onAgain, onClose, onSweep}
		if !row.confirmed {
			events = append(events, onEarlier)
		}
		if row.offered {
			events = append(events, onMarker, onNamed)
		}
		restarts := row.restarts
		if restarts == nil {
			restarts = []bool{false, true}
		}
		for _, restarted := range restarts {
			process := "the same process"
			if restarted {
				process = "after a restart"
			}
			for _, what := range events {
				t.Run(row.name+"/"+string(what)+"/"+process, func(t *testing.T) {
					c, continuity := arranged(t, row, restarted)
					sent := c.sends()
					var err error
					switch what {
					case onTurn:
						err = ordinary(continuity)
					case onEarlier:
						err = c.shows(t, continuity, "checkpoint-1")
					case onMarker:
						err = c.shows(t, continuity, "checkpoint-2")
					case onNew:
						err = replace(continuity, later("turn-4", "message-4"))
					case onNamed:
						err = replace(continuity, naming(later("turn-4", "message-4"), "checkpoint-2"))
					case onAgain:
						err = replace(continuity, second)
					case onClose:
						_, err = continuity.Delete(ctx, chat.DeleteCommand{TaskID: binding.TaskID, ModelID: binding.ModelID})
					case onSweep:
						restored(t, continuity)
					}
					refused := slices.Contains(row.refused, what)
					if what == onSweep {
						if gone := c.closed(t); gone == refused {
							t.Fatalf("context gone %v", gone)
						}
					} else if (err != nil) != refused {
						t.Fatalf("refused %v, want %v: %v %v", err != nil, refused, err, c.effects())
					}
					want := sent
					if !refused && (what == onNew || what == onNamed || (what == onAgain && row.resends)) {
						want++
					}
					if got := c.sends(); got != want {
						t.Fatalf("sent %d times, want %d: %v", got, want, c.effects())
					}
					if what == onClose && !refused && !c.closed(t) {
						t.Fatal("the context is still there")
					}
					if refused || what == onClose || what == onSweep {
						return
					}
					// The thread goes on: it takes a turn and compacts again.
					if err := ordinary(continuity); err != nil {
						t.Fatal(err)
					}
					if err := replace(continuity, later("turn-8", "message-8")); err != nil {
						t.Fatal(err, c.effects())
					}
				})
			}
			t.Run(row.name+"/a start/"+process, func(t *testing.T) {
				c, continuity := arranged(t, row, restarted)
				sent := c.sends()
				result := restored(t, continuity, binding.TaskID)
				current, _, err := c.Load(ctx, binding)
				if err != nil || current.Phase != row.started || c.sends() != sent {
					t.Fatal(current.Phase, err, c.effects())
				}
				if result.Fence.Unresolved != row.unresolved {
					t.Fatalf("%d fences up, want %d", result.Fence.Unresolved, row.unresolved)
				}
			})
		}
	}
}

// A first compaction that ended before its session was stored leaves no binding
// to read: a start still concludes the fence.
func TestAStartReconcilesPastAThreadThatWasNeverStored(t *testing.T) {
	c := faulty(t)
	c.save = phase(session.Quiescing)
	if replace(begun(t, c), compaction) == nil {
		t.Fatal("compacted")
	}
	result, err := begun(t, c).Restore(ctx, chat.RestoreCommand{Loaded: true, ModelID: binding.ModelID})
	if err != nil || result.Fence.Status != chat.FenceReconciled {
		t.Fatal(result, err)
	}
}
