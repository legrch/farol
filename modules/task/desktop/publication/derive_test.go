package publication

import (
	"context"
	"errors"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	sourcect "github.com/legrch/farol/modules/task/contracts/currentsource"
	"github.com/legrch/farol/modules/task/domain/task"
)

type resolverFunc func(context.Context, sourcect.Request) (*sourcect.Response, error)

func (f resolverFunc) Resolve(ctx context.Context, in sourcect.Request) (*sourcect.Response, error) {
	return f(ctx, in)
}

func TestDeriveTransportsCanonicalFactsAndMapsTheAnswer(t *testing.T) {
	effort := "effort"
	answer := &sourcect.Response{Status: "available", Source: &sourcect.CodexSource{
		ProjectID: "project", Writer: sourcect.Root{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/git"},
		Effort: &effort, Followup: &sourcect.Followup{Kind: "kind", Protocol: "p", BaseSchemaSHA256: "base", SchemaSHA256: "schema"},
	}, Read: &sourcect.ReadReference{ThreadID: "thread", TurnID: "turn"}}
	var asked sourcect.Request
	resolver := resolverFunc(func(_ context.Context, in sourcect.Request) (*sourcect.Response, error) {
		asked = in
		return answer, nil
	})
	source, read, err := Derive(context.Background(), resolver, &wire.TaskCurrentSourceFacts{Snapshot: "snapshot", NowMillis: "9007199254740991"})
	if err != nil || string(asked.Settings) != "snapshot" || asked.NowMillis != 9007199254740991 {
		t.Fatal(asked, err)
	}
	if source.ProjectId != "project" || source.Writer != (wire.TaskSourceRoot{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/git"}) ||
		*source.Effort != "effort" || source.Effort == answer.Source.Effort ||
		*source.Followup != (wire.TaskSourceFollowup{Kind: "kind", Protocol: "p", BaseSchemaSha256: "base", SchemaSha256: "schema"}) ||
		*read != (wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}) {
		t.Fatalf("source %+v read %+v", source, read)
	}
}

func TestDeriveRefusesBeforeAndAfterTheOwner(t *testing.T) {
	facts := &wire.TaskCurrentSourceFacts{Snapshot: "{}", NowMillis: "0"}
	calls := 0
	absent := resolverFunc(func(context.Context, sourcect.Request) (*sourcect.Response, error) {
		calls++
		return &sourcect.Response{Status: "absent"}, nil
	})
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, millis := range []string{"", "01", "-0", "1.0", "9007199254740992", "-9007199254740992"} {
		if _, _, err := Derive(context.Background(), absent, &wire.TaskCurrentSourceFacts{NowMillis: millis}); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal(millis, err)
		}
	}
	for name, ctx := range map[string]context.Context{"nil": nil, "canceled": canceled} {
		if _, _, err := Derive(ctx, absent, facts); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal(name, err)
		}
	}
	if _, _, err := Derive(context.Background(), nil, facts); !errors.Is(err, task.ErrUnavailable) || calls != 0 {
		t.Fatal("owner was asked for refused facts", calls, err)
	}
	if source, read, err := Derive(canceled, nil, nil); source != nil || read != nil || err != nil {
		t.Fatal("omitted facts needed an owner", err)
	}
	if source, read, err := Derive(context.Background(), absent, facts); source != nil || read != nil || err != nil {
		t.Fatal("absence was not empty", err)
	}
	found := &sourcect.CodexSource{}
	for name, answer := range map[string]*sourcect.Response{
		"nil": nil, "absent source": {Status: "absent", Source: found}, "absent read": {Status: "absent", Read: &sourcect.ReadReference{}},
		"available bare": {Status: "available"}, "unknown": {Status: "other", Source: found},
	} {
		resolver := resolverFunc(func(context.Context, sourcect.Request) (*sourcect.Response, error) { return answer, nil })
		if source, read, err := Derive(context.Background(), resolver, facts); !errors.Is(err, task.ErrUnavailable) || source != nil || read != nil {
			t.Fatal(name, source, read, err)
		}
	}
	for name, answer := range map[string]func(context.CancelFunc) (*sourcect.Response, error){
		"owner error": func(context.CancelFunc) (*sourcect.Response, error) {
			return &sourcect.Response{Status: "absent"}, errors.New("owner")
		},
		"canceled during": func(stop context.CancelFunc) (*sourcect.Response, error) {
			stop()
			return &sourcect.Response{Status: "absent"}, nil
		},
	} {
		ctx, stop := context.WithCancel(context.Background())
		asked := 0
		resolver := resolverFunc(func(context.Context, sourcect.Request) (*sourcect.Response, error) { asked++; return answer(stop) })
		if _, _, err := Derive(ctx, resolver, facts); !errors.Is(err, task.ErrUnavailable) || asked != 1 {
			t.Fatal(name, asked, err)
		}
		stop()
	}
}
