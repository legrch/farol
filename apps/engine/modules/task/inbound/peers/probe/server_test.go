package probe_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	probeapi "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
)

// checking answers as it is told and keeps what it was asked.
type checking struct {
	asked  probe.CheckQuery
	answer *probe.CheckResult
	fails  error
	during func()
}

func (c *checking) Check(_ context.Context, query probe.CheckQuery) (*probe.CheckResult, error) {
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

var request = probeapi.Request{ExecutablePath: "/c", Expected: &probeapi.Expected{CanonicalPath: "/c", SHA256: "x"}}

// The very file is asked for by its path and its bytes, and every proof is told
// under the kind of its control.
func TestCheckAsksForTheVeryFileAndTellsItsProofs(t *testing.T) {
	message := &probeapi.Control{Kind: codex.MessageKind, Protocol: codex.Protocol, BaseSchemaSHA256: "h", SchemaSHA256: "m"}
	interrupt := &probeapi.Control{Kind: codex.InterruptKind, Protocol: codex.Protocol, BaseSchemaSHA256: "h", SchemaSHA256: "i"}
	for name, row := range map[string]struct {
		change func(*codex.Probed)
		want   func(*probeapi.Response)
	}{
		"both": {func(*codex.Probed) {}, func(*probeapi.Response) {}},
		"a message it lacks": {func(p *codex.Probed) { p.Message = codex.Witness{Code: codex.MessageLacking} }, func(r *probeapi.Response) {
			r.Found.Message, r.Found.MessageLacking = nil, true
			r.Refused = &probeapi.Refusal{Proof: "message", Code: codex.MessageLacking}
		}},
		"a message nobody could read": {func(p *codex.Probed) { p.Message = codex.Witness{Code: codex.SchemaUnsafe} }, func(r *probeapi.Response) {
			r.Found.Message = nil
			r.Refused = &probeapi.Refusal{Proof: "message", Code: codex.SchemaUnsafe}
		}},
		"no handoff": {func(p *codex.Probed) {
			p.Handoff, p.Message, p.Interrupt = codex.Witness{Code: codex.HandoffLacking}, codex.Witness{}, codex.Witness{}
		}, func(r *probeapi.Response) {
			r.Found.Message, r.Found.Interrupt = nil, nil
			r.Found.Handoff = probeapi.Proof{Code: codex.HandoffLacking}
			r.Refused = &probeapi.Refusal{Proof: "handoff", Code: codex.HandoffLacking}
		}},
	} {
		probed := proven()
		row.change(&probed)
		service := &checking{answer: &probe.CheckResult{Probed: probed}}
		want := &probeapi.Response{Found: &probeapi.Found{ExecutablePath: "/c", ExecutableSHA256: "x", Version: "1.2.3", Protocol: codex.Protocol,
			SchemaSHA256: "b", Capabilities: probeapi.Capabilities{DynamicTools: true, CorrelatedToolCalls: true, DescendantObservation: true,
				CollabObservation: true, Compaction: true},
			Handoff: probeapi.Proof{BaseSchemaSHA256: "b", SchemaSHA256: "h"}, Followup: probeapi.Proof{BaseSchemaSHA256: "h", SchemaSHA256: "f"},
			Message: message, Interrupt: interrupt}}
		row.want(want)
		got, err := probeapi.New(service).Check(t.Context(), request)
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
	service := &checking{answer: &probe.CheckResult{Probed: proven()}}
	got, err := probeapi.New(service).Check(t.Context(), probeapi.Request{ExecutablePath: "/link"})
	if err != nil || got.Found.ExecutablePath != "/c" || service.asked.Path != "/link" || service.asked.Expected != nil {
		t.Fatal(got, err, service.asked)
	}
}

// A path that is no text would be saved as another one.
func TestAPathThatIsNoTextIsNotFound(t *testing.T) {
	probed := proven()
	probed.Path = "/\xff"
	got, err := probeapi.New(&checking{answer: &probe.CheckResult{Probed: probed}}).Check(t.Context(), request)
	if got != nil || err == nil || err.Error() != codex.ProbeFailed {
		t.Fatal(got, err)
	}
}

func TestABaselineThatRefusesIsARefusalAndNothingFound(t *testing.T) {
	service := &checking{answer: &probe.CheckResult{Refused: &domain.CodexFailure{Code: codex.Incompatible, Detail: codex.CompactionLacking, Version: "1.2.3"}}}
	got, err := probeapi.New(service).Check(t.Context(), request)
	if err != nil || got.Found != nil || got.Refused == nil || *got.Refused != (probeapi.Refusal{Proof: "base", Code: codex.CompactionLacking}) ||
		got.Failed == nil || *got.Failed != (probeapi.Failure{Code: codex.Incompatible, Check: codex.CompactionLacking, Version: "1.2.3"}) {
		t.Fatal(got, err)
	}
}

// Whatever else ends a check is a closed code, without the path or the text of
// what failed.
func TestAFailedCheckIsAClosedCode(t *testing.T) {
	left, leave := context.WithCancel(context.Background())
	for name, row := range map[string]struct {
		contract *probeapi.Server
		ctx      context.Context
		code     string
	}{
		"stale":      {probeapi.New(&checking{answer: &probe.CheckResult{Refused: &domain.CodexFailure{Code: codex.CandidateStale}}}), t.Context(), codex.CandidateStale},
		"failed":     {probeapi.New(&checking{fails: errors.New("/secret/path said something")}), t.Context(), codex.ProbeFailed},
		"no answer":  {probeapi.New(&checking{}), t.Context(), codex.ProbeFailed},
		"no service": {probeapi.New((*probe.Service)(nil)), t.Context(), codex.ProbeFailed},
		"absent":     {nil, t.Context(), codex.ProbeFailed},
		"given up": {probeapi.New(&checking{answer: &probe.CheckResult{Refused: &domain.CodexFailure{Code: codex.Incompatible}}, during: leave}), left,
			codex.ProbeFailed},
	} {
		got, err := row.contract.Check(row.ctx, request)
		var failed *probeapi.Failure
		if got != nil || !errors.As(err, &failed) || failed.Code != row.code || strings.Contains(err.Error(), "/") {
			t.Error(name, got, err)
		}
	}
}
