package probe_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	probesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	probepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
)

// checking answers as it is told and keeps what it was asked.
type checking struct {
	asked  probesvc.CheckCodexQuery
	answer *probesvc.CheckCodexResult
	fails  error
	during func()
}

func (c *checking) CheckCodex(_ context.Context, query probesvc.CheckCodexQuery) (*probesvc.CheckCodexResult, error) {
	c.asked = query
	if c.during != nil {
		c.during()
	}
	return c.answer, c.fails
}

func proven() codex.Probed {
	return codex.Probed{
		Path:         "/c",
		SHA256:       "x",
		Version:      "1.2.3",
		Protocol:     codex.Protocol,
		SchemaSHA256: "b",
		Handoff: codex.Witness{
			BaseSchemaSHA256: "b",
			SchemaSHA256:     "h",
		},
		Followup: codex.Witness{
			BaseSchemaSHA256: "h",
			SchemaSHA256:     "f",
		},
		Message: codex.Witness{
			BaseSchemaSHA256: "h",
			SchemaSHA256:     "m",
		},
		Interrupt: codex.Witness{
			BaseSchemaSHA256: "h",
			SchemaSHA256:     "i",
		},
	}
}

var request = probepeer.Request{
	ExecutablePath: "/c",
	Expected: &probepeer.Expected{
		CanonicalPath: "/c",
		SHA256:        "x",
	},
}

// The very file is asked for by its path and its bytes, and every proof is told
// under the kind of its control.
func TestCheckAsksForTheVeryFileAndTellsItsProofs(t *testing.T) {
	message := &probepeer.Control{
		Kind:             codex.MessageKind,
		Protocol:         codex.Protocol,
		BaseSchemaSHA256: "h",
		SchemaSHA256:     "m",
	}
	interrupt := &probepeer.Control{
		Kind:             codex.InterruptKind,
		Protocol:         codex.Protocol,
		BaseSchemaSHA256: "h",
		SchemaSHA256:     "i",
	}
	for name, row := range map[string]struct {
		change func(*codex.Probed)
		want   func(*probepeer.Response)
	}{
		"both": {func(*codex.Probed) {}, func(*probepeer.Response) {}},
		"a message it lacks": {func(p *codex.Probed) { p.Message = codex.Witness{Code: codex.MessageLacking} }, func(r *probepeer.Response) {
			r.Found.Message, r.Found.MessageLacking = nil, true
			r.Refused = &probepeer.Refusal{
				Proof: "message",
				Code:  codex.MessageLacking,
			}
		}},
		"a message nobody could read": {func(p *codex.Probed) { p.Message = codex.Witness{Code: codex.SchemaUnsafe} }, func(r *probepeer.Response) {
			r.Found.Message = nil
			r.Refused = &probepeer.Refusal{
				Proof: "message",
				Code:  codex.SchemaUnsafe,
			}
		}},
		"no handoff": {func(p *codex.Probed) {
			p.Handoff, p.Message, p.Interrupt = codex.Witness{Code: codex.HandoffLacking}, codex.Witness{}, codex.Witness{}
		}, func(r *probepeer.Response) {
			r.Found.Message, r.Found.Interrupt = nil, nil
			r.Found.Handoff = probepeer.Proof{Code: codex.HandoffLacking}
			r.Refused = &probepeer.Refusal{
				Proof: "handoff",
				Code:  codex.HandoffLacking,
			}
		}},
	} {
		probed := proven()
		row.change(&probed)
		service := &checking{answer: &probesvc.CheckCodexResult{Probed: probed}}
		want := &probepeer.Response{Found: &probepeer.Found{
			ExecutablePath:   "/c",
			ExecutableSHA256: "x",
			Version:          "1.2.3",
			Protocol:         codex.Protocol,
			SchemaSHA256:     "b",
			Capabilities: probepeer.Capabilities{
				DynamicTools:          true,
				CorrelatedToolCalls:   true,
				DescendantObservation: true,
				CollabObservation:     true,
				Compaction:            true,
			},
			Handoff: probepeer.Proof{
				BaseSchemaSHA256: "b",
				SchemaSHA256:     "h",
			},
			Followup: probepeer.Proof{
				BaseSchemaSHA256: "h",
				SchemaSHA256:     "f",
			},
			Message:   message,
			Interrupt: interrupt,
		}}
		row.want(want)
		got, err := probepeer.New(service).Check(t.Context(), request)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
		if service.asked.Path != "/c" || service.asked.Expected == nil || *service.asked.Expected != (codex.Expected{
			Path:   "/c",
			SHA256: "x",
		}) {
			t.Fatalf("asked %+v", service.asked)
		}
	}
}

// A name may be a link, and then nobody says which file it has to lead to.
func TestAFileIsCheckedByItsNameAlone(t *testing.T) {
	service := &checking{answer: &probesvc.CheckCodexResult{Probed: proven()}}
	got, err := probepeer.New(service).Check(t.Context(), probepeer.Request{ExecutablePath: "/link"})
	if err != nil || got.Found.ExecutablePath != "/c" || service.asked.Path != "/link" || service.asked.Expected != nil {
		t.Fatal(got, err, service.asked)
	}
}

// A path that is no text would be saved as another one.
func TestAPathThatIsNoTextIsNotFound(t *testing.T) {
	probed := proven()
	probed.Path = "/\xff"
	got, err := probepeer.New(&checking{answer: &probesvc.CheckCodexResult{Probed: probed}}).Check(t.Context(), request)
	if got != nil || err == nil || err.Error() != codex.ProbeFailed {
		t.Fatal(got, err)
	}
}

func TestABaselineThatRefusesIsARefusalAndNothingFound(t *testing.T) {
	service := &checking{answer: &probesvc.CheckCodexResult{Refused: &domain.CodexFailure{
		Code:    codex.Incompatible,
		Detail:  codex.CompactionLacking,
		Version: "1.2.3",
	}}}
	got, err := probepeer.New(service).Check(t.Context(), request)
	if err != nil || got.Found != nil || got.Refused == nil || *got.Refused != (probepeer.Refusal{
		Proof: "base",
		Code:  codex.CompactionLacking,
	}) ||
		got.Failed == nil || *got.Failed != (probepeer.Failure{
		Code:    codex.Incompatible,
		Check:   codex.CompactionLacking,
		Version: "1.2.3",
	}) {
		t.Fatal(got, err)
	}
}

// Whatever else ends a check is a closed code, without the path or the text of
// what failed.
func TestAFailedCheckIsAClosedCode(t *testing.T) {
	left, leave := context.WithCancel(context.Background())
	for name, row := range map[string]struct {
		contract *probepeer.Server
		ctx      context.Context
		code     string
	}{
		"stale":      {probepeer.New(&checking{answer: &probesvc.CheckCodexResult{Refused: &domain.CodexFailure{Code: codex.CandidateStale}}}), t.Context(), codex.CandidateStale},
		"failed":     {probepeer.New(&checking{fails: errors.New("/secret/path said something")}), t.Context(), codex.ProbeFailed},
		"no answer":  {probepeer.New(&checking{}), t.Context(), codex.ProbeFailed},
		"no service": {probepeer.New(nil), t.Context(), codex.ProbeFailed},
		"absent":     {nil, t.Context(), codex.ProbeFailed},
		"given up": {probepeer.New(&checking{
			answer: &probesvc.CheckCodexResult{Refused: &domain.CodexFailure{Code: codex.Incompatible}},
			during: leave,
		}), left,
			codex.ProbeFailed},
	} {
		got, err := row.contract.Check(row.ctx, request)
		var failed *probepeer.Failure
		if got != nil || !errors.As(err, &failed) || failed.Code != row.code || strings.Contains(err.Error(), "/") {
			t.Error(name, got, err)
		}
	}
}
