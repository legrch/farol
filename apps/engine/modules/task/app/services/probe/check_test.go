package probe

import (
	"context"
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

type pick struct {
	calls    int
	name     string
	expected *codex.Expected
	probed   codex.Probed
	err      error
	during   func()
}

func (p *pick) Pick(_ context.Context, input clientport.PickParams) (codex.Probed, error) {
	name, expected := input.Name, input.Expected

	p.calls, p.name, p.expected = p.calls+1, name, expected
	if p.during != nil {
		p.during()
	}
	return p.probed, p.err
}

func TestCheckAnswersProofOrClosedRefusal(t *testing.T) {
	expected := &codex.Expected{
		Path:   "/real",
		SHA256: "a",
	}
	proven := &pick{probed: codex.Probed{Path: "/real"}}
	got, err := New(Deps{Probe: proven}).Check(context.Background(), CheckQuery{
		Path:     "/link",
		Expected: expected,
	})
	if err != nil || got.Refused != nil || got.Probed.Path != "/real" || proven.name != "/link" || proven.expected != expected {
		t.Error(got, err)
	}
	for _, code := range []string{codex.SelectionInvalid, codex.ExecutableUnsafe, codex.CandidateStale, codex.ProbeFailed, codex.Incompatible} {
		got, err := New(Deps{Probe: &pick{err: &domain.CodexFailure{Code: code}}}).Check(context.Background(), CheckQuery{})
		if err != nil || got.Refused == nil || got.Refused.Code != code {
			t.Error(code, got, err)
		}
	}
	for _, unknown := range []error{errors.New("private"), &domain.CodexFailure{Code: "UNRECOGNIZED_PROBE_FAILURE"}} {
		if got, err := New(Deps{Probe: &pick{err: unknown}}).Check(context.Background(), CheckQuery{}); got != nil || err != unknown {
			t.Error(got, err)
		}
	}
}

func TestCheckOfACallerThatLeftAnswersNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	picked := &pick{
		err:    &domain.CodexFailure{Code: codex.ProbeFailed},
		during: cancel,
	}
	if got, err := New(Deps{Probe: picked}).Check(ctx, CheckQuery{}); got != nil || !errors.Is(err, context.Canceled) {
		t.Error(got, err)
	}
}
