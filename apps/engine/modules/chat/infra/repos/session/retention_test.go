//go:build darwin || linux

package session

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

func TestExpiredKeepsTheProtectedAndTheNewest(t *testing.T) {
	at := func(id string, created float64) storedCheckpoint {
		return storedCheckpoint{envelope: session.Envelope{
			CheckpointID: id,
			CreatedAt:    created,
		}}
	}
	stored := []storedCheckpoint{at("a", 1), at("b", 2), at("c", 2), at("d", 3)}
	for _, c := range []struct {
		protected []string
		maximum   int
		want      []string
	}{
		{nil, 8, nil},
		{nil, 2, []string{"b", "a"}},
		{nil, 3, []string{"a"}},
		{[]string{"a"}, 2, []string{"c", "b"}},
		{[]string{"a", "b"}, 1, []string{"d", "c"}},
	} {
		protected := map[string]bool{}
		for _, id := range c.protected {
			protected[id] = true
		}
		var got []string
		for _, checkpoint := range expired(stored, protected, c.maximum) {
			got = append(got, checkpoint.envelope.CheckpointID)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%v %d: %v want %v", c.protected, c.maximum, got, c.want)
		}
	}
}

func holds(t *testing.T, s *Repo, b session.Binding, id string, want bool) {
	t.Helper()
	_, found, err := s.checkpoint(b, id)
	check(t, err)
	if found != want {
		t.Errorf("%s: %v", id, found)
	}
}

func TestPinsTheLastGoodAndTheNewlyWrittenAcrossClockRollback(t *testing.T) {
	s := opened(t, root(t), func(l *Limits) { l.Retention = 2 })
	head, request := "checkpoint-1", session.Request{
		OperationID:    "operation-checkpoint-1",
		Source:         session.RetainedAgent,
		SourceBoundary: "message-checkpoint-1",
	}
	current := retained.Stored(session.New(binding), codec.Member{
		Name:  "epoch",
		Value: 2.0,
	}, codec.Member{
		Name:  "lastCheckpointId",
		Value: head,
	},
		codec.Member{
			Name:  "lastCompletedRequest",
			Value: request.Value(),
		}, codec.Member{
			Name:  "lastCompletedOperationId",
			Value: request.OperationID,
		})
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  current,
		Grant: nil,
	}))
	for i, id := range []string{"checkpoint-1", "checkpoint-2", "checkpoint-3"} {
		check(t, s.PutCheckpoint(ctx, loose(t, binding, id, float64(3000-i*1000))))
	}
	holds(t, s, binding, "checkpoint-1", true)
	holds(t, s, binding, "checkpoint-3", true)
	holds(t, s, binding, "checkpoint-2", false)
}
