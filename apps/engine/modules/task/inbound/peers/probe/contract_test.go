package probe_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	contract "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
)

// checking answers as it is told and keeps what it was asked.
type checking struct {
	asked  app.CheckQuery
	answer *app.CheckResult
	fails  error
	during func()
}

func (c *checking) Check(_ context.Context, query app.CheckQuery) (*app.CheckResult, error) {
	c.asked = query
	if c.during != nil {
		c.during()
	}
	return c.answer, c.fails
}

func proven() codex.Probed {
	return codex.Probed{Path: "/c", SHA256: "x", Version: "1.2.3", Protocol: codex.Protocol, SchemaSHA256: "b",
		Handoff: codex.Witness{BaseSchemaSHA256: "b", SchemaSHA256: "h"}, Followup: codex.Witness{BaseSchemaSHA256: "h", SchemaSHA256: "f"},
		Message: codex.Witness{BaseSchemaSHA256: "h", SchemaSHA256: "m"}, Interrupt: codex.Witness{BaseSchemaSHA256: "h", SchemaSHA256: "i"}}
}

var request = contract.Request{ExecutablePath: "/c", Expected: &contract.Expected{CanonicalPath: "/c", SHA256: "x"}}

// The very file is asked for by its path and its bytes, and every proof is told
// under the kind of its control.
func TestCheckAsksForTheVeryFileAndTellsItsProofs(t *testing.T) {
	message := &contract.Control{Kind: codex.MessageKind, Protocol: codex.Protocol, BaseSchemaSHA256: "h", SchemaSHA256: "m"}
	interrupt := &contract.Control{Kind: codex.InterruptKind, Protocol: codex.Protocol, BaseSchemaSHA256: "h", SchemaSHA256: "i"}
	for name, row := range map[string]struct {
		change func(*codex.Probed)
		want   func(*contract.Response)
	}{
		"both": {func(*codex.Probed) {}, func(*contract.Response) {}},
		"a message it lacks": {func(p *codex.Probed) { p.Message = codex.Witness{Code: codex.MessageLacking} }, func(r *contract.Response) {
			r.Found.Message, r.Found.MessageLacking = nil, true
			r.Refused = &contract.Refusal{Proof: "message", Code: codex.MessageLacking}
		}},
		"a message nobody could read": {func(p *codex.Probed) { p.Message = codex.Witness{Code: codex.SchemaUnsafe} }, func(r *contract.Response) {
			r.Found.Message = nil
			r.Refused = &contract.Refusal{Proof: "message", Code: codex.SchemaUnsafe}
		}},
		"no handoff": {func(p *codex.Probed) {
			p.Handoff, p.Message, p.Interrupt = codex.Witness{Code: codex.HandoffLacking}, codex.Witness{}, codex.Witness{}
		}, func(r *contract.Response) {
			r.Found.Message, r.Found.Interrupt = nil, nil
			r.Found.Handoff = contract.Proof{Code: codex.HandoffLacking}
			r.Refused = &contract.Refusal{Proof: "handoff", Code: codex.HandoffLacking}
		}},
	} {
		probed := proven()
		row.change(&probed)
		service := &checking{answer: &app.CheckResult{Probed: probed}}
		want := &contract.Response{Found: &contract.Found{ExecutablePath: "/c", ExecutableSHA256: "x", Version: "1.2.3", Protocol: codex.Protocol,
			SchemaSHA256: "b", Capabilities: contract.Capabilities{DynamicTools: true, CorrelatedToolCalls: true, DescendantObservation: true,
				CollabObservation: true, Compaction: true},
			Handoff: contract.Proof{BaseSchemaSHA256: "b", SchemaSHA256: "h"}, Followup: contract.Proof{BaseSchemaSHA256: "h", SchemaSHA256: "f"},
			Message: message, Interrupt: interrupt}}
		row.want(want)
		got, err := contract.New(service).Check(t.Context(), request)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
		if service.asked.Path != "/c" || service.asked.Expected == nil || *service.asked.Expected != (codex.Expected{Path: "/c", SHA256: "x"}) {
			t.Fatalf("asked %+v", service.asked)
		}
	}
}

// A name may be a link, and then nobody says which file it has to lead to.
func TestAFileIsCheckedByItsNameAlone(t *testing.T) {
	service := &checking{answer: &app.CheckResult{Probed: proven()}}
	got, err := contract.New(service).Check(t.Context(), contract.Request{ExecutablePath: "/link"})
	if err != nil || got.Found.ExecutablePath != "/c" || service.asked.Path != "/link" || service.asked.Expected != nil {
		t.Fatal(got, err, service.asked)
	}
}

// A path that is no text would be saved as another one.
func TestAPathThatIsNoTextIsNotFound(t *testing.T) {
	probed := proven()
	probed.Path = "/\xff"
	got, err := contract.New(&checking{answer: &app.CheckResult{Probed: probed}}).Check(t.Context(), request)
	if got != nil || err == nil || err.Error() != codex.ProbeFailed {
		t.Fatal(got, err)
	}
}

func TestABaselineThatRefusesIsARefusalAndNothingFound(t *testing.T) {
	service := &checking{answer: &app.CheckResult{Refused: &codex.Failure{Code: codex.Incompatible, Detail: codex.CompactionLacking, Version: "1.2.3"}}}
	got, err := contract.New(service).Check(t.Context(), request)
	if err != nil || got.Found != nil || got.Refused == nil || *got.Refused != (contract.Refusal{Proof: "base", Code: codex.CompactionLacking}) ||
		got.Failed == nil || *got.Failed != (contract.Failure{Code: codex.Incompatible, Check: codex.CompactionLacking, Version: "1.2.3"}) {
		t.Fatal(got, err)
	}
}

// Whatever else ends a check is a closed code, without the path or the text of
// what failed.
func TestAFailedCheckIsAClosedCode(t *testing.T) {
	left, leave := context.WithCancel(context.Background())
	for name, row := range map[string]struct {
		contract *contract.Contract
		ctx      context.Context
		code     string
	}{
		"stale":      {contract.New(&checking{answer: &app.CheckResult{Refused: &codex.Failure{Code: codex.CandidateStale}}}), t.Context(), codex.CandidateStale},
		"failed":     {contract.New(&checking{fails: errors.New("/secret/path said something")}), t.Context(), codex.ProbeFailed},
		"no answer":  {contract.New(&checking{}), t.Context(), codex.ProbeFailed},
		"no service": {contract.New((*app.Service)(nil)), t.Context(), codex.ProbeFailed},
		"absent":     {nil, t.Context(), codex.ProbeFailed},
		"given up": {contract.New(&checking{answer: &app.CheckResult{Refused: &codex.Failure{Code: codex.Incompatible}}, during: leave}), left,
			codex.ProbeFailed},
	} {
		got, err := row.contract.Check(row.ctx, request)
		var failed *contract.Failure
		if got != nil || !errors.As(err, &failed) || failed.Code != row.code || strings.Contains(err.Error(), "/") {
			t.Error(name, got, err)
		}
	}
}
