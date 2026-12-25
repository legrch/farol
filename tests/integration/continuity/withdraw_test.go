//go:build darwin || linux

package continuity_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	chat "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

var errDisk = errors.New("input/output error")

// flaky is a page and a disk that fail, or are overtaken by another start,
// once.
type flaky struct {
	*chatgpt
	// save says which write of the session fails.
	save func(session.Session) bool
	// open and attempt: the next page made, and the next attempt removed, fails.
	open, attempt bool
	// unread counts down to the read of a kept original that fails.
	unread int
	// overtaken runs before the next admission.
	overtaken func()
	// unwritten and unbuilt: the next checkpoint is not written, and the codec
	// does not answer for the next replacement.
	unwritten, unbuilt bool
	// unreset: the next reset of a page fails.
	unreset bool
	// refuses: the next check of an original refuses it. breaks: the next send
	// fails before its note.
	refuses, breaks bool
	// canonical: the thread has no conversation of its own, so a summary gets a
	// page that is disposed of. undisposed: the next disposal fails.
	canonical, undisposed bool
	disposed              int
	// ends, when set, is how the next send ends once its note is granted.
	ends func() (client.PageAnswer, error)
	// during runs once, when the running compaction reaches the point it names.
	at     string
	during func()
	ids    counted
}

func (c *flaky) reached(point string) {
	if during := c.during; during != nil && c.at == point {
		c.during = nil
		during()
	}
}

func (c *flaky) PutAttempt(ctx context.Context, attempt session.Attempt) error {
	err := c.chatgpt.PutAttempt(ctx, attempt)
	if err == nil && attempt.Phase == session.Prepared {
		c.reached("attempt stored")
	}
	return err
}

func (c *flaky) Send(ctx context.Context, ref client.PageRef, original session.Original, note func(client.PageTurn) error) (client.PageAnswer, error) {
	if c.breaks {
		c.breaks = false
		return client.PageAnswer{}, errDisk
	}
	ends := c.ends
	if ends == nil {
		c.reached("before the press")
		return c.chatgpt.Send(ctx, ref, original, func(turn client.PageTurn) error {
			err := note(turn)
			c.reached("the press granted")
			return err
		})
	}
	c.ends = nil
	if err := note(client.PageTurn{URL: c.shown()}); err != nil {
		return client.PageAnswer{}, err
	}
	return ends()
}

func (c *flaky) Reset(ctx context.Context, ref client.PageRef) (bool, error) {
	if c.unreset {
		c.unreset = false
		return false, errDisk
	}
	return c.chatgpt.Reset(ctx, ref)
}

// counted names each checkpoint after the last.
type counted struct{ last int }

func (c *counted) Checkpoint() (string, error) {
	c.last++
	return "checkpoint-" + strconv.Itoa(c.last), nil
}

func (c *flaky) PutCheckpoint(ctx context.Context, checkpoint session.Envelope) error {
	if c.unwritten {
		c.unwritten = false
		return errDisk
	}
	return c.chatgpt.PutCheckpoint(ctx, checkpoint)
}

func (c *flaky) Build(asked session.HostCompaction, checkpoint session.Envelope, limits session.HandoffLimits) (any, string, error) {
	if c.unbuilt {
		c.unbuilt = false
		return nil, "", errDisk
	}
	return c.chatgpt.Build(asked, checkpoint, limits)
}

func (c *flaky) Save(ctx context.Context, next session.Session, grant *session.Grant) error {
	if c.save != nil && c.save(next) {
		c.save = nil
		return errDisk
	}
	err := c.chatgpt.Save(ctx, next, grant)
	if err == nil && next.Phase == session.CheckpointRequested && next.Operation.SummaryDispatch == session.NotObserved {
		c.reached("request stored")
	}
	return err
}

func (c *flaky) Check(ctx context.Context, original session.Original) (string, error) {
	if c.refuses {
		c.refuses = false
		return "COMPACTION_BUDGET_EXCEEDED", nil
	}
	return c.chatgpt.Check(ctx, original)
}

func (c *flaky) Dispose(ctx context.Context, ref client.PageRef) error {
	if c.undisposed {
		c.undisposed = false
		return errDisk
	}
	c.disposed++
	return c.chatgpt.Dispose(ctx, ref)
}

func (c *flaky) Open(ctx context.Context, ref client.PageRef) (client.PageView, bool, error) {
	if c.canonical && ref.OperationID == "" {
		return client.PageView{}, false, nil
	}
	if c.open && ref.OperationID != "" {
		c.open = false
		return client.PageView{}, false, errDisk
	}
	return c.chatgpt.Open(ctx, ref)
}

func (c *flaky) DeleteAttempt(ctx context.Context, b session.Binding, operation string) error {
	if c.attempt {
		c.attempt = false
		return errDisk
	}
	return c.chatgpt.DeleteAttempt(ctx, b, operation)
}

func (c *flaky) Source(ctx context.Context, b session.Binding, operation string) (session.Original, bool, error) {
	if c.unread > 0 {
		if c.unread--; c.unread == 0 {
			return session.Original{}, false, errDisk
		}
	}
	return c.chatgpt.Source(ctx, b, operation)
}

func (c *flaky) Admit(ctx context.Context, b session.Binding, epoch int64, r session.Request) (session.Admitted, error) {
	if before := c.overtaken; before != nil {
		c.overtaken = nil
		before()
	}
	return c.chatgpt.Admit(ctx, b, epoch, r)
}

func faulty(t *testing.T) *flaky {
	t.Helper()
	p, _ := open(t, t.TempDir(), 0)
	return &flaky{chatgpt: &chatgpt{product: p, output: string(session.Encode(summary().Content))}}
}

// begun is one process of the product over a page and a disk.
func begun(t *testing.T, c *flaky) *chat.Continuity {
	t.Helper()
	turns := chat.NewSummaryTurns(chat.SummaryDependencies{Traces: c, Checkpoints: c, Pages: c, Fence: c, Gate: &sync.Mutex{}})
	continuity, err := chat.NewContinuity(chat.ContinuityDependencies{
		Owner: "owner-1", Profile: "profile-1", Store: c, Tasks: c.product.Store, Fences: fences{c.chatgpt}, Engine: turns,
		Codec: c, Clock: c, IDs: &c.ids, Gate: &sync.Mutex{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return continuity
}

func replace(continuity *chat.Continuity, asked session.HostCompaction) error {
	_, err := continuity.Replace(ctx, chat.ReplaceCommand{Compaction: asked})
	return err
}

func later(turn, boundary string) session.HostCompaction {
	asked := compaction
	asked.TurnID, asked.SourceBoundary = turn, boundary
	return asked
}

func ordinary(continuity *chat.Continuity) error {
	_, err := continuity.Prepare(ctx, chat.PrepareCommand{
		ThreadID: "thread-1", TurnID: "turn-2", ModelID: binding.ModelID,
		Replay: session.Replay{Code: string(chat.CheckpointNotFound)},
	})
	return err
}

func (c *flaky) restore(t *testing.T, continuity *chat.Continuity) session.Phase {
	t.Helper()
	if _, err := continuity.Restore(ctx, chat.RestoreCommand{Tasks: []string{"thread-1"}, Loaded: true, ModelID: binding.ModelID}); err != nil {
		t.Fatal(err)
	}
	current, _, err := c.Load(ctx, binding)
	if err != nil {
		t.Fatal(err)
	}
	return current.Phase
}

func (c *flaky) sends() int {
	n := 0
	for _, effect := range c.effects() {
		if effect == "send" {
			n++
		}
	}
	return n
}

func phase(want session.Phase) func(session.Session) bool {
	return func(s session.Session) bool { return s.Phase == want }
}

// interrupted leaves a compaction requested of which nothing was typed: its
// page cannot be made and the step back to active is not written.
func interrupted(t *testing.T, c *flaky) {
	t.Helper()
	c.open = true
	c.save = func(s session.Session) bool { return s.Phase == session.Active && s.Operation == nil }
	if replace(begun(t, c), compaction) == nil {
		t.Fatal("compacted")
	}
}

// A summary that was stored before the session moved is stored as its checkpoint
// by a start, and offered to the request that asks again.
func TestAStartStoresAKeptSummary(t *testing.T) {
	c := faulty(t)
	c.save = func(s session.Session) bool {
		return s.Phase == session.CheckpointRequested && s.Operation.SummaryDispatch == session.Observed
	}
	if replace(begun(t, c), compaction) == nil {
		t.Fatal("compacted")
	}
	continuity := begun(t, c)
	if got := c.restore(t, continuity); got != session.DurablyStored {
		t.Fatal(got)
	}
	if err := replace(continuity, compaction); err != nil || c.sends() != 1 {
		t.Fatal(err, c.effects())
	}
}

// A start never sends: also not when another start returned the session to
// active after this one first read it.
func TestAStartSendsNothing(t *testing.T) {
	c := faulty(t)
	interrupted(t, c)
	c.overtaken = func() {
		current, _, err := c.Load(ctx, binding)
		if err != nil {
			t.Fatal(err)
		}
		next, err := current.RestoreActiveBeforeSummaryDispatch()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.product.Store.Save(ctx, next, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := c.restore(t, begun(t, c)); got != session.Active || c.sends() != 0 || c.overtaken != nil {
		t.Fatal(got, c.effects())
	}
}

// A first compaction that ended before its session was ever stored leaves only
// its admission: nothing was asked, so the next one runs and the task can go.
func TestAFirstCompactionThatWasNeverStoredBlocksNothing(t *testing.T) {
	for _, then := range []string{"compacts again", "is deleted"} {
		t.Run(then, func(t *testing.T) {
			c := faulty(t)
			c.save = phase(session.Quiescing)
			continuity := begun(t, c)
			if replace(continuity, compaction) == nil {
				t.Fatal("compacted")
			}
			if then == "compacts again" {
				if err := replace(continuity, later("turn-2", "message-2")); err != nil {
					t.Fatal(err)
				}
				marked(t, c.product, continuity)
			}
			if _, err := continuity.Delete(ctx, chat.DeleteCommand{TaskID: binding.TaskID, ModelID: binding.ModelID}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Quiescing comes before the ask is recorded: a start takes it back.
func TestAStartTakesBackAQuiescingCompaction(t *testing.T) {
	c := faulty(t)
	c.save = phase(session.CheckpointRequested)
	if replace(begun(t, c), compaction) == nil {
		t.Fatal("compacted")
	}
	continuity := begun(t, c)
	if got := c.restore(t, continuity); got != session.Active || c.sends() != 0 {
		t.Fatal(got, c.effects())
	}
	if err := ordinary(continuity); err != nil {
		t.Fatal(err)
	}
	if err := replace(continuity, later("turn-3", "message-3")); err != nil {
		t.Fatal(err)
	}
}

// A local record that cannot be read or removed is no refusal: the same ask
// goes on once the disk answers.
func TestAnUnreadableRecordIsNoBlock(t *testing.T) {
	// The first ask that finds nothing left answers that there is no
	// checkpoint, and the one after it sends.
	through := func(t *testing.T, continuity *chat.Continuity) {
		t.Helper()
		err := replace(continuity, compaction)
		if errors.Is(err, chat.CheckpointNotFound) {
			err = replace(continuity, compaction)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Run("the original before the send", func(t *testing.T) {
		c := faulty(t)
		// The second read is the one the summary is asked from.
		c.unread = 2
		continuity := begun(t, c)
		if replace(continuity, compaction) == nil || c.sends() != 0 {
			t.Fatal(c.effects())
		}
		through(t, continuity)
	})
	t.Run("the original of a requested summary", func(t *testing.T) {
		c := faulty(t)
		interrupted(t, c)
		c.unread = 2
		continuity := begun(t, c)
		if replace(continuity, compaction) == nil {
			t.Fatal("compacted")
		}
		through(t, continuity)
	})
	t.Run("an attempt that cannot be removed", func(t *testing.T) {
		c := faulty(t)
		c.attempt = true
		page := &signedOut{chatgpt: c.chatgpt}
		turns := chat.NewSummaryTurns(chat.SummaryDependencies{Traces: c, Checkpoints: c, Pages: page, Fence: c, Gate: &sync.Mutex{}})
		continuity, err := chat.NewContinuity(chat.ContinuityDependencies{
			Owner: "owner-1", Profile: "profile-1", Store: c, Tasks: c.product.Store, Fences: fences{c.chatgpt},
			Engine: turns, Codec: c, Clock: c, IDs: names{}, Gate: &sync.Mutex{},
		})
		if err != nil {
			t.Fatal(err)
		}
		if replace(continuity, compaction) == nil {
			t.Fatal("compacted without a sign-in")
		}
		through(t, continuity)
	})
	t.Run("the original at the retirement", func(t *testing.T) {
		c := faulty(t)
		continuity := begun(t, c)
		if err := replace(continuity, compaction); err != nil {
			t.Fatal(err)
		}
		checkpoint, found, err := c.Checkpoint(ctx, binding, "checkpoint-1")
		if err != nil || !found {
			t.Fatal(found, err)
		}
		carried := func() error {
			_, err := continuity.Prepare(ctx, chat.PrepareCommand{
				ThreadID: "thread-1", TurnID: "turn-2", ModelID: binding.ModelID,
				Replay: session.Replay{Origin: session.CompactionItem, Checkpoint: checkpoint},
			})
			return err
		}
		// The turn reads the original once to prove the offer, and the
		// retirement reads it again.
		c.unread = 2
		if carried() == nil {
			t.Fatal("retired from an unread original")
		}
		if err := carried(); err != nil {
			t.Fatal(err)
		}
	})
}
