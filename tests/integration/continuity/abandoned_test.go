//go:build darwin || linux

package continuity_test

import (
	"context"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/client"
	chat "github.com/legrch/farol/modules/chat/app/services/session"
	"github.com/legrch/farol/modules/chat/domain/session"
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
