//go:build darwin || linux

package continuity_test

import (
	"encoding/base64"
	"testing"

	chat "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// shows sends a turn that carries the marker of a checkpoint.
func (c *flaky) shows(t *testing.T, continuity *chat.Continuity, id string) error {
	t.Helper()
	checkpoint, found, err := c.Checkpoint(ctx, binding, id)
	if err != nil || !found {
		t.Fatal(found, err)
	}
	_, err = continuity.Prepare(ctx, chat.PrepareCommand{
		ThreadID: "thread-1", TurnID: "turn-9", ModelID: binding.ModelID,
		Replay: session.Replay{Origin: session.CompactionItem, Checkpoint: checkpoint},
	})
	return err
}

// takes sends the turn by which a host shows that it took a checkpoint.
func (c *flaky) takes(t *testing.T, continuity *chat.Continuity, id string) {
	t.Helper()
	if err := c.shows(t, continuity, id); err != nil {
		t.Fatal(err)
	}
}

// naming is a compaction whose history carries the marker of a checkpoint.
func naming(asked session.HostCompaction, id string) session.HostCompaction {
	marker := "farol-checkpoint-v1:" + base64.RawURLEncoding.EncodeToString(
		session.Encode(session.Object{{Name: "checkpointId", Value: id}}))
	asked.History = []any{session.Object{{Name: "type", Value: "compaction"}, {Name: "encrypted_content", Value: marker}}}
	return asked
}

func (c *flaky) stands(t *testing.T, phase session.Phase, epoch int64) {
	t.Helper()
	current, _, err := c.Load(ctx, binding)
	if err != nil || current.Phase != phase || current.Epoch != epoch {
		t.Fatalf("session %s %d %v, want %s %d", current.Phase, current.Epoch, err, phase, epoch)
	}
}

// A checkpoint the host was never heard to take does not stop the thread: turns
// go on as before, and the next compaction gives it up and runs.
func TestACompactionTheHostNeverTookGivesWay(t *testing.T) {
	for name, left := range map[string]struct {
		arrange func(*flaky)
		phase   session.Phase
	}{
		"the codec did not answer":       {func(c *flaky) { c.unbuilt = true }, session.DurablyStored},
		"the checkpoint was not written": {func(c *flaky) { c.unwritten = true }, session.Validated},
		"the offer was not taken":        {func(*flaky) {}, session.HandoffOffered},
	} {
		t.Run(name, func(t *testing.T) {
			c := faulty(t)
			continuity := begun(t, c)
			left.arrange(c)
			// Only the last of these answers its request.
			_ = replace(continuity, compaction)
			c.stands(t, left.phase, 1)
			if err := ordinary(continuity); err != nil {
				t.Fatal(err)
			}
			if err := replace(continuity, later("turn-3", "message-3")); err != nil || c.sends() != 2 {
				t.Fatal(err, c.effects())
			}
			if _, found, err := c.Checkpoint(ctx, binding, "checkpoint-1"); found || err != nil {
				t.Fatal("the checkpoint given up is still there", err)
			}
			c.takes(t, continuity, "checkpoint-2")
			c.stands(t, session.Active, 2)
			if _, err := continuity.Delete(ctx, chat.DeleteCommand{TaskID: binding.TaskID, ModelID: binding.ModelID}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A history that names the offered checkpoint shows that the host took it: that
// compaction is finished before the next one, so each epoch has one checkpoint.
func TestACompactionTheHostTookIsFinishedByTheNextOne(t *testing.T) {
	c := faulty(t)
	continuity := begun(t, c)
	if err := replace(continuity, compaction); err != nil {
		t.Fatal(err)
	}
	asked := naming(later("turn-3", "message-3"), "checkpoint-1")
	if err := replace(continuity, asked); err != nil || c.sends() != 2 {
		t.Fatal(err, c.effects())
	}
	c.stands(t, session.HandoffOffered, 2)
	next, found, err := c.Checkpoint(ctx, binding, "checkpoint-2")
	if err != nil || !found || next.Epoch != 2 || next.ParentCheckpointID == nil || *next.ParentCheckpointID != "checkpoint-1" {
		t.Fatalf("%+v %v %v", next, found, err)
	}
	c.takes(t, continuity, "checkpoint-2")
	c.stands(t, session.Active, 3)
}

// The finish a new compaction makes can fail after the host's confirmation is
// stored: the next one goes on from there, and nothing is asked twice.
func TestAFinishThatFailsInANewCompactionIsGoneOnWith(t *testing.T) {
	for name, fail := range map[string]func(*flaky){
		"the retirement":                  func(c *flaky) { c.unreset = true },
		"the save after the confirmation": func(c *flaky) { c.save = phase(session.OldEpochRetired) },
	} {
		t.Run(name, func(t *testing.T) {
			c := faulty(t)
			continuity := begun(t, c)
			if err := replace(continuity, compaction); err != nil {
				t.Fatal(err)
			}
			fail(c)
			if replace(continuity, naming(later("turn-3", "message-3"), "checkpoint-1")) == nil || c.sends() != 1 {
				t.Fatal("compacted", c.effects())
			}
			if err := replace(continuity, naming(later("turn-4", "message-4"), "checkpoint-1")); err != nil || c.sends() != 2 {
				t.Fatal(err, c.effects())
			}
			c.stands(t, session.HandoffOffered, 2)
		})
	}
}

// A kept summary ends its send: a start removes what is left of it, also when
// it cannot yet store the summary as its checkpoint.
func TestAStartRemovesTheSendOfAKeptSummary(t *testing.T) {
	c := faulty(t)
	c.attempt, c.save = true, observed
	if replace(begun(t, c), compaction) == nil {
		t.Fatal("compacted")
	}
	c.save = phase(session.Validated)
	result, err := begun(t, c).Restore(ctx, chat.RestoreCommand{Tasks: []string{"thread-1"}, Loaded: true, ModelID: binding.ModelID})
	if err != nil || result.Fence.Unresolved != 0 {
		t.Fatal(result, err)
	}
	c.stands(t, session.CheckpointRequested, 1)
}

// A closed task takes the page made for its summary, also one that the
// retirement could not dispose of.
func TestAClosedTaskDisposesOfTheSummaryPage(t *testing.T) {
	c := faulty(t)
	c.canonical = true
	continuity := begun(t, c)
	if err := replace(continuity, compaction); err != nil {
		t.Fatal(err)
	}
	c.undisposed = true
	_ = c.shows(t, continuity, "checkpoint-1")
	c.stands(t, session.OutcomeUnknown, 1)
	if _, err := continuity.Delete(ctx, chat.DeleteCommand{TaskID: binding.TaskID, ModelID: binding.ModelID}); err != nil {
		t.Fatal(err)
	}
	if c.disposed != 1 || !c.closed(t) {
		t.Fatal("disposed", c.disposed)
	}
}

// Closing a task ends a compaction the host was never heard to confirm: its
// context goes, so the next turn of the thread starts from nothing.
func TestAClosedTaskTakesItsUnconfirmedCompaction(t *testing.T) {
	for name, arrange := range map[string]func(*flaky){
		"the codec did not answer":       func(c *flaky) { c.unbuilt = true },
		"the checkpoint was not written": func(c *flaky) { c.unwritten = true },
		"the host has not sent it back":  func(*flaky) {},
	} {
		t.Run(name, func(t *testing.T) {
			c := faulty(t)
			continuity := begun(t, c)
			arrange(c)
			_ = replace(continuity, compaction)
			if _, err := continuity.Delete(ctx, chat.DeleteCommand{TaskID: binding.TaskID, ModelID: binding.ModelID}); err != nil {
				t.Fatal(err)
			}
			if _, found, err := c.Load(ctx, binding); found || err != nil {
				t.Fatal("the context is still there", err)
			}
		})
	}
}
