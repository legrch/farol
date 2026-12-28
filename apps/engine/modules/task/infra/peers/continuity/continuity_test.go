package continuity

import (
	"context"
	"errors"
	"reflect"
	"testing"

	chat "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/continuity"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// kept is a labelled double of Chat's contract.
type kept struct {
	said []any
	err  error
}

func (k *kept) Recover(_ context.Context, request chat.RecoverRequest) (*chat.RecoverResponse, error) {
	k.said = append(k.said, request)
	return &chat.RecoverResponse{Restored: true, Code: "C", Views: []chat.View{
		{TaskID: "task", Epoch: 2, Phase: "blocked", Source: "retained_agent", Code: "D"},
		{TaskID: "odd", Epoch: -1, Phase: "active"},
	}}, k.err
}

func (k *kept) Delete(_ context.Context, request chat.DeleteRequest) (*chat.DeleteResponse, error) {
	k.said = append(k.said, request)
	return &chat.DeleteResponse{}, k.err
}

func TestThePeerMapsEveryCallAndKeepsItsError(t *testing.T) {
	ctx := context.Background()
	for _, failed := range []error{nil, errors.New("disk")} {
		double := &kept{err: failed}
		p := &Peer{chat: double}
		got, recovered := p.Recover(ctx, []string{"task"}, true)
		deleted := p.Delete(ctx, "task")
		if !errors.Is(recovered, failed) || !errors.Is(deleted, failed) || (failed == nil) != (deleted == nil) {
			t.Fatal(recovered, deleted)
		}
		want := []any{chat.RecoverRequest{Tasks: []string{"task"}, Loaded: true}, chat.DeleteRequest{TaskID: "task"}}
		if !reflect.DeepEqual(double.said, want) {
			t.Fatal(double.said)
		}
		shown := client.ContextRecovery{}
		if failed == nil {
			shown = client.ContextRecovery{Restored: true, Code: "C", Shown: map[string]registry.ContextSummary{
				"task": {Presence: registry.Reported, Epoch: 2, Phase: registry.ContextBlocked, Source: registry.SourceAgent, Code: "D"},
				"odd":  {Presence: registry.Reported, Phase: registry.ContextActive},
			}}
		}
		if !reflect.DeepEqual(got, shown) {
			t.Fatalf("%+v", got)
		}
	}
}
