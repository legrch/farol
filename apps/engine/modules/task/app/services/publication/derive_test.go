package publication

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// sourcesFunc answers as the owner of the saved source.
type sourcesFunc func(context.Context, []byte, int64) (*publication.Source, *publication.Read, error)

func (f sourcesFunc) Source(ctx context.Context, snapshot []byte, now int64) (*publication.Source, *publication.Read, error) {
	return f(ctx, snapshot, now)
}

// answering is an owner that always gives this source and read.
func answering(source *publication.Source, read *publication.Read) sourcesFunc {
	return func(context.Context, []byte, int64) (*publication.Source, *publication.Read, error) {
		return source, read, nil
	}
}

// formed is the query whose every value has the form Task publishes.
func formed() JoinQuery {
	q := query()
	q.Source.ConfigDigest, q.Source.ExecutableSHA256 = strings.Repeat("c", 64), strings.Repeat("a", 64)
	q.Source.BaseSchemaSHA256, q.Source.HandoffSchemaSHA256 = strings.Repeat("e", 64), strings.Repeat("b", 64)
	q.Source.Followup = &publication.Followup{Kind: "codex-followup-schema/v1", Protocol: "codex-app-server/v2", BaseSchemaSHA256: strings.Repeat("b", 64), SchemaSHA256: strings.Repeat("d", 64)}
	return q
}

func derive(ctx context.Context, sources sourcesFunc, facts *publication.Facts, grant publication.Grant) (*publication.Publication, *publication.Read, error) {
	return Profile{Publication: New(sources), ProfileID: "profile"}.Joined(ctx, facts, grant)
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

func TestDeriveRefusesBeforeAndAfterTheOwner(t *testing.T) {
	facts := &publication.Facts{Snapshot: []byte("{}")}
	calls := 0
	absent := sourcesFunc(func(context.Context, []byte, int64) (*publication.Source, *publication.Read, error) {
		calls++
		return nil, nil, nil
	})
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, now := range []int64{9007199254740992, -9007199254740992} {
		if _, _, err := derive(t.Context(), absent, &publication.Facts{NowMillis: now}, publication.Grant{}); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal(now, err)
		}
	}
	for name, ctx := range map[string]context.Context{"nil": nil, "canceled": canceled} {
		if _, _, err := derive(ctx, absent, facts, publication.Grant{}); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal(name, err)
		}
	}
	if _, err := New(nil).Derive(t.Context(), DeriveQuery{Facts: facts}); !errors.Is(err, task.ErrUnavailable) || calls != 0 {
		t.Fatal("owner was asked for refused facts", calls, err)
	}
	// Omitted facts need no owner and no live call.
	if out, err := New(nil).Derive(canceled, DeriveQuery{}); err != nil || *out != (DeriveResult{}) {
		t.Fatal("omitted facts needed an owner", out, err)
	}
	if got, read, err := derive(t.Context(), absent, facts, publication.Grant{}); got != nil || read != nil || err != nil {
		t.Fatal("absence was not empty", got, read, err)
	}
	in := formed()
	if got, read, err := derive(t.Context(), answering(nil, in.Read), facts, in.Grant); !errors.Is(err, task.ErrUnavailable) || got != nil || read != nil {
		t.Fatal("a read without a source", got, read, err)
	}
	for name, answer := range map[string]func(context.CancelFunc) error{
		"owner error":     func(context.CancelFunc) error { return errors.New("owner") },
		"canceled during": func(stop context.CancelFunc) error { stop(); return nil },
	} {
		ctx, stop := context.WithCancel(t.Context())
		asked := 0
		owner := sourcesFunc(func(context.Context, []byte, int64) (*publication.Source, *publication.Read, error) {
			asked++
			return in.Source, in.Read, answer(stop)
		})
		if got, read, err := derive(ctx, owner, facts, in.Grant); err != task.ErrUnavailable || got != nil || read != nil || asked != 1 {
			t.Fatal(name, asked, err)
		}
		stop()
	}
}

// The controls are measured and saved nowhere. One that was not measured over the
// published schema of this executable proves nothing, and costs the publication
// nothing.
func TestDeriveKeepsOnlyControlsMeasuredOverThePublishedSchema(t *testing.T) {
	proof := func(kind string) *publication.Control {
		return &publication.Control{Kind: kind, Protocol: "codex-app-server/v2", BaseSchemaSHA256: strings.Repeat("b", 64), SchemaSHA256: strings.Repeat("9", 64)}
	}
	message, interrupt := "codex-message-schema/v1", "codex-interrupt-schema/v1"
	for name, tc := range map[string]struct {
		change             func(*publication.Controls)
		message, interrupt bool
		lacks              bool
	}{
		"both":               {change: func(*publication.Controls) {}, message: true, interrupt: true},
		"message only":       {change: func(c *publication.Controls) { c.Interrupt = nil }, message: true},
		"another executable": {change: func(c *publication.Controls) { c.ExecutableSHA256 = strings.Repeat("0", 64) }},
		"another schema":     {change: func(c *publication.Controls) { c.Message.BaseSchemaSHA256 = strings.Repeat("0", 64) }, interrupt: true},
		"the schema itself":  {change: func(c *publication.Controls) { c.Interrupt.SchemaSHA256 = strings.Repeat("b", 64) }, message: true},
		"in the wrong place": {change: func(c *publication.Controls) { c.Message, c.Interrupt = proof(interrupt), proof(message) }},
		// Only a Codex that was read and has no proof lacks it: a witness that did
		// not come, or that covers nothing, says nothing.
		"read and lacking": {change: func(c *publication.Controls) { c.Message, c.MessageLacking = nil, true }, interrupt: true, lacks: true},
		"not read":         {change: func(c *publication.Controls) { c.Message = nil }, interrupt: true},
		"another's lacking": {change: func(c *publication.Controls) {
			c.ExecutableSHA256, c.Message, c.MessageLacking = strings.Repeat("0", 64), nil, true
		}},
	} {
		in := formed()
		controls := &publication.Controls{ExecutableSHA256: in.Source.ExecutableSHA256, Message: proof(message), Interrupt: proof(interrupt)}
		tc.change(controls)
		got, _, err := derive(t.Context(), answering(in.Source, nil), &publication.Facts{Controls: controls}, in.Grant)
		if err != nil || got == nil || got.Followup == nil || (got.Message != nil) != tc.message || (got.Interrupt != nil) != tc.interrupt {
			t.Fatal(name, got, err)
		}
		if got.Measured != tc.lacks {
			t.Fatal(name, "measured", got.Measured)
		}
		if tc.message && (*got.Message != *proof(message) || got.Message == controls.Message) {
			t.Fatal(name, *got.Message)
		}
	}
}
