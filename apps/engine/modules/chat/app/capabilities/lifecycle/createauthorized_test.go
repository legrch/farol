package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestConversationsKeepTheGuardOfAnAuthorizedOne(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, ctx := s, context.Background()
	refused, asked := errors.New("not now"), 0
	live, err := c.CreateAuthorized(ctx, capabilityport.CreateAuthorizedParams{
		Input:         input("1"),
		Authorization: func(context.Context, capabilityport.SendCurrent) error { asked++; return refused },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PrepareNext(ctx, 100); err != nil {
		t.Fatal(err)
	}
	// The refusal ends the turn unsent, which is no failure of Send.
	if err := live.Send(ctx, 100); err != nil || asked != 1 || len(b.sent) != 0 {
		t.Fatal(err, asked, b.sent)
	}
}

func TestCreateAuthorizationNilRefusedBeforeAdmission(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	writes := j.count()
	c, err := createAuthorized(s, context.Background(), input("1"), nil)
	if c != nil || err != domain.ErrLifecycleInvalid || j.count() != writes || len(s.handles) != 0 || len(b.prepares) != 0 || len(b.verifies) != 0 || len(b.sent) != 0 {
		t.Fatal("nil guard admitted or made effects", c, err)
	}
}

func TestAuthorizationTypedNilRefusedBeforeAdmission(t *testing.T) {
	for _, direct := range []bool{false, true} {
		for name, a := range map[string]capabilityport.SendAuthorization{"function": sendAuthorizationFunc(nil)} {
			t.Run(fmt.Sprintf("direct=%t/%s", direct, name), func(t *testing.T) {
				s, b, j, _ := conversationOwner(t)
				ctx, i := context.Background(), input("1")
				var h *handle
				if !direct {
					h = admit(t, s, "1")
				}
				writes, handles := j.count(), len(s.handles)
				var c *liveConversation
				var err error
				if direct {
					c, err = createAuthorized(s, ctx, i, a)
				} else {
					c, err = stageConversation(ctx, s, h, i, a)
				}
				if c != nil || err != domain.ErrLifecycleInvalid || j.count() != writes || len(s.handles) != handles || len(b.prepares) != 0 || len(b.sent) != 0 {
					t.Fatal("typed nil guard admitted or made effects", c, err)
				}
			})
		}
	}
}

func TestCreateAuthorizationReplayKeepsOriginalGuardBeforeAdmission(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	ctx, i := context.Background(), input("1")
	calls, replacements := 0, 0
	original := sendAuthorizationFunc(func(ctx context.Context, current capabilityport.SendCurrent) error {
		calls++
		return current.WithCurrent(ctx, func(binding turn.TurnBinding) error {
			if binding != i.Binding {
				t.Fatal("crossed binding")
			}
			return nil
		})
	})
	j.hook = func(w repoport.JournalWrite) {
		if w.Entry.Kind == "admit" {
			h := s.pending.handle
			if h.sendAuthorization == nil || h.conversation == nil || h.conversation.sendAuthorization == nil {
				t.Fatal("guard absent before admission commit")
			}
		}
	}
	c, err := createAuthorized(s, ctx, i, original)
	if err != nil {
		t.Fatal(err)
	}
	writes := j.count()
	replacement := sendAuthorizationFunc(func(context.Context, capabilityport.SendCurrent) error {
		replacements++
		return domain.ErrLifecycleUnavailable
	})
	replay, err := createAuthorized(s, ctx, i, replacement)
	if err != nil || replay != c || j.count() != writes || calls != 0 || replacements != 0 {
		t.Fatal("replay changed admission or invoked authority", err)
	}
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := replay.Send(ctx, 100); err != nil || calls != 1 || replacements != 0 || len(b.sent) != 1 {
		t.Fatal("replay replaced guard", err)
	}
	writes = j.count()
	if replay, err := createAuthorized(s, ctx, i, replacement); err != nil || replay != c || j.count() != writes || calls != 1 || replacements != 0 || len(b.sent) != 1 {
		t.Fatal("post-send replay replaced guard or dispatched", err)
	}
}

func TestCreateAuthorizationGuardedUnguardedReplayConflicts(t *testing.T) {
	for _, guarded := range []bool{false, true} {
		t.Run(map[bool]string{
			false: "unguarded-first",
			true:  "guarded-first",
		}[guarded], func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			ctx, i := context.Background(), input("1")
			a := sendAuthorizationFunc(func(context.Context, capabilityport.SendCurrent) error { return domain.ErrLifecycleUnavailable })
			create := func(guard bool, in conversation.Input) (*liveConversation, error) {
				if guard {
					return createAuthorized(s, ctx, in, a)
				}
				return createOn(s, ctx, in)
			}
			c, err := create(guarded, i)
			if err != nil {
				t.Fatal(err)
			}
			writes := j.count()
			if conflict, err := create(!guarded, i); conflict != nil || err != domain.ErrTurnConflict || j.count() != writes {
				t.Fatal("guard mode conflict admitted", err)
			}
			changed := i
			changed.Prompt += " changed"
			if conflict, err := create(guarded, changed); conflict != nil || err != domain.ErrTurnConflict || j.count() != writes {
				t.Fatal("changed intent admitted", err)
			}
			if replay, err := create(guarded, i); err != nil || replay != c || j.count() != writes || (c.handle.sendAuthorization != nil) != guarded {
				t.Fatal("conflict changed original admission", err)
			}
			if len(b.prepares) != 0 || len(b.verifies) != 0 || len(b.sent) != 0 {
				t.Fatal("replay conflict made effects")
			}
		})
	}
}
