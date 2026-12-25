//go:build darwin || linux

package continuity_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	chat "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// signedOut is a page that answers its first submit with a sign-in wall.
type signedOut struct {
	*chatgpt
	refused bool
}

func (c *signedOut) Send(ctx context.Context, ref client.PageRef, original session.Original, note func(client.PageTurn) error) (client.PageAnswer, error) {
	if !c.refused {
		c.refused = true
		return client.PageAnswer{State: client.PageSignedOut}, nil
	}
	return c.chatgpt.Send(ctx, ref, original, note)
}

// A compaction whose summary never left holds nothing: the host's next one, a
// new turn with its own boundary, runs, and the closed task can be deleted.
func TestACompactionThatNeverLeftDoesNotBlockTheThread(t *testing.T) {
	for _, later := range []string{"compacts again", "is deleted"} {
		t.Run(later, func(t *testing.T) {
			p, _ := open(t, t.TempDir(), 0)
			c := &chatgpt{product: p, output: string(session.Encode(summary().Content))}
			page := &signedOut{chatgpt: c}
			turns := chat.NewSummaryTurns(chat.SummaryDependencies{Traces: c, Checkpoints: c, Pages: page, Fence: c, Gate: &sync.Mutex{}})
			continuity, err := chat.NewContinuity(chat.ContinuityDependencies{
				Owner: "owner-1", Profile: "profile-1", Store: c, Tasks: p.Store, Fences: fences{c}, Engine: turns, Codec: p, Clock: p,
				IDs: names{}, Gate: &sync.Mutex{},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := continuity.Replace(ctx, chat.ReplaceCommand{Compaction: compaction}); err == nil {
				t.Fatal("compacted without a sign-in")
			}
			if later == "compacts again" {
				asked := compaction
				asked.TurnID, asked.SourceBoundary = "turn-2", "message-2"
				if _, err := continuity.Replace(ctx, chat.ReplaceCommand{Compaction: asked}); err != nil {
					t.Fatal(err)
				}
				// The host takes it, and nothing of the first one is left to
				// hold the task.
				marked(t, p, continuity)
			}
			if _, err := continuity.Delete(ctx, chat.DeleteCommand{TaskID: binding.TaskID, ModelID: binding.ModelID}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// absent is a page that cannot be made at first, and a store that cannot keep
// the attempt at first.
type absent struct {
	*chatgpt
	page, record bool
}

func (c *absent) Open(ctx context.Context, ref client.PageRef) (client.PageView, bool, error) {
	if c.page && ref.OperationID != "" {
		c.page = false
		return client.PageView{}, false, nil
	}
	return c.chatgpt.Open(ctx, ref)
}

func (c *absent) PutAttempt(ctx context.Context, attempt session.Attempt) error {
	if c.record {
		c.record = false
		return errors.New("no space left on device")
	}
	return c.chatgpt.PutAttempt(ctx, attempt)
}

// What fails before the prompt is typed leaves the thread as it was: it takes
// turns, and its next compaction runs.
func TestAFailureBeforeTheSendDoesNotBlockTheThread(t *testing.T) {
	for name, fail := range map[string]func(*absent){
		"no page":   func(c *absent) { c.page = true },
		"no record": func(c *absent) { c.record = true },
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := open(t, t.TempDir(), 0)
			c := &absent{chatgpt: &chatgpt{product: p, output: string(session.Encode(summary().Content))}}
			fail(c)
			turns := chat.NewSummaryTurns(chat.SummaryDependencies{Traces: c, Checkpoints: c, Pages: c, Fence: c, Gate: &sync.Mutex{}})
			continuity, err := chat.NewContinuity(chat.ContinuityDependencies{
				Owner: "owner-1", Profile: "profile-1", Store: c, Tasks: p.Store, Fences: fences{c.chatgpt}, Engine: turns, Codec: p, Clock: p,
				IDs: names{}, Gate: &sync.Mutex{},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := continuity.Replace(ctx, chat.ReplaceCommand{Compaction: compaction}); err == nil {
				t.Fatal("compacted")
			}
			if _, err := continuity.Prepare(ctx, chat.PrepareCommand{
				ThreadID: "thread-1", TurnID: "turn-2", ModelID: binding.ModelID,
				Replay: session.Replay{Code: string(chat.CheckpointNotFound)},
			}); err != nil {
				t.Fatal(err)
			}
			asked := compaction
			asked.TurnID, asked.SourceBoundary = "turn-3", "message-3"
			if _, err := continuity.Replace(ctx, chat.ReplaceCommand{Compaction: asked}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// full is a disk that cannot keep the step back to active, once.
type full struct {
	*chatgpt
	refused bool
}

func (c *full) Open(ctx context.Context, ref client.PageRef) (client.PageView, bool, error) {
	if !c.refused && ref.OperationID != "" {
		return client.PageView{}, false, errors.New("the desktop is gone")
	}
	return c.chatgpt.Open(ctx, ref)
}

func (c *full) Save(ctx context.Context, next session.Session, grant *session.Grant) error {
	if !c.refused && next.Phase == session.Active && next.Operation == nil {
		c.refused = true
		return errors.New("no space left on device")
	}
	return c.chatgpt.Save(ctx, next, grant)
}

// A compaction left requested with nothing recorded of a send was never typed.
// The same turn asking again runs it, and after a restart, when that turn is
// gone, the thread takes turns and its next compaction runs.
func TestAnInterruptedCompactionThatSentNothingDoesNotBlockTheThread(t *testing.T) {
	for _, later := range []string{"the same turn", "after a restart"} {
		t.Run(later, func(t *testing.T) {
			p, _ := open(t, t.TempDir(), 0)
			c := &full{chatgpt: &chatgpt{product: p, output: string(session.Encode(summary().Content))}}
			started := func() *chat.Continuity {
				turns := chat.NewSummaryTurns(chat.SummaryDependencies{Traces: c, Checkpoints: c, Pages: c, Fence: c, Gate: &sync.Mutex{}})
				continuity, err := chat.NewContinuity(chat.ContinuityDependencies{
					Owner: "owner-1", Profile: "profile-1", Store: c, Tasks: p.Store, Fences: fences{c.chatgpt}, Engine: turns,
					Codec: p, Clock: p, IDs: names{}, Gate: &sync.Mutex{},
				})
				if err != nil {
					t.Fatal(err)
				}
				return continuity
			}
			continuity := started()
			if _, err := continuity.Replace(ctx, chat.ReplaceCommand{Compaction: compaction}); err == nil {
				t.Fatal("compacted")
			}
			asked := compaction
			if later == "after a restart" {
				continuity = started()
				restored, err := continuity.Restore(ctx, chat.RestoreCommand{Tasks: []string{"thread-1"}, Loaded: true, ModelID: binding.ModelID})
				if err != nil || len(restored.Views) != 1 || restored.Views[0].View.Phase != session.Active {
					t.Fatalf("%+v %v", restored, err)
				}
				if _, err := continuity.Prepare(ctx, chat.PrepareCommand{
					ThreadID: "thread-1", TurnID: "turn-2", ModelID: binding.ModelID,
					Replay: session.Replay{Code: string(chat.CheckpointNotFound)},
				}); err != nil {
					t.Fatal(err)
				}
				asked.TurnID, asked.SourceBoundary = "turn-3", "message-3"
			}
			_, err := continuity.Replace(ctx, chat.ReplaceCommand{Compaction: asked})
			// The first ask after an interrupted one observes that nothing left.
			if errors.Is(err, chat.CheckpointNotFound) {
				_, err = continuity.Replace(ctx, chat.ReplaceCommand{Compaction: asked})
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
