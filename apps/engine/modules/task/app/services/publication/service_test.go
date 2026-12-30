package publication

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// sourcesFunc answers as the owner of the saved source.
type sourcesFunc func(context.Context, []byte, int64) (*publication.Source, *publication.Read, error)

func (f sourcesFunc) Source(ctx context.Context, snapshot []byte, now int64, _ bool) (*publication.Source, *publication.Read, error) {
	return f(ctx, snapshot, now)
}

// answering is an owner that always gives this source and read.
func answering(source *publication.Source, read *publication.Read) sourcesFunc {
	return func(context.Context, []byte, int64) (*publication.Source, *publication.Read, error) {
		return source, read, nil
	}
}

func TestDeriveAsksWithTheFactsAndJoinsTheAnswer(t *testing.T) {
	in := formed()
	var asked string
	var at int64
	owner := sourcesFunc(func(_ context.Context, snapshot []byte, now int64) (*publication.Source, *publication.Read, error) {
		asked, at = string(snapshot), now
		return in.Source, in.Read, nil
	})
	for _, now := range []int64{9007199254740991, -9007199254740991, 0} {
		got, read, err := derive(t.Context(), owner, &publication.Facts{Snapshot: []byte("snapshot"), NowMillis: now}, in.Grant)
		if err != nil || asked != "snapshot" || at != now {
			t.Fatal(asked, at, err)
		}
		if got.Binding.ProfileID != "profile" || got.Binding.ProjectID != "project" || got.Binding.Effort != "high" || *got.Followup != *in.Source.Followup ||
			*read != (publication.Read{ThreadID: "thread", TurnID: "turn"}) {
			t.Fatalf("%+v %+v", got, read)
		}
	}
	crossed := in.Grant
	crossed.Generation = 8
	if got, read, err := derive(t.Context(), owner, &publication.Facts{}, crossed); err != task.ErrUnavailable || got != nil || read != nil {
		t.Fatal("crossed grant joined", got, read, err)
	}
}
