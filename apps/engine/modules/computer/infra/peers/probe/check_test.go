package probe

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
)

type task struct {
	asked  probe.Request
	answer *probe.Response
	fails  error
}

func (c *task) Check(_ context.Context, in probe.Request) (*probe.Response, error) {
	c.asked = in
	return c.answer, c.fails
}

var (
	chosen = settings.Codex{ExecutablePath: "/c", ExecutableSHA256: "x"}
	pick   = settings.CodexPick{Path: "/l", Expected: &chosen}
)

func TestTaskChecksTheChosenFile(t *testing.T) {
	said := &task{answer: &probe.Response{Refused: &probe.Refusal{Proof: "message", Code: "LACKING"},
		Found: &probe.Found{ExecutablePath: "/c", ExecutableSHA256: "x", Version: "1", Protocol: "p", SchemaSHA256: "s", MessageLacking: true,
			Capabilities: probe.Capabilities{Compaction: true}, Handoff: probe.Proof{BaseSchemaSHA256: "s", SchemaSHA256: "b"}, Followup: probe.Proof{Code: "LACKING"},
			Interrupt: &probe.Control{Kind: "k", Protocol: "p", BaseSchemaSHA256: "b", SchemaSHA256: "i"}}}}
	found, refused, err := Client{Task: said}.Check(t.Context(), pick)
	want := settings.Checked{Codex: chosen, Version: "1", Protocol: "p", SchemaSHA256: "s",
		Capabilities: settings.Capabilities{Compaction: true}, Handoff: settings.Proof{BaseSchemaSHA256: "s", SchemaSHA256: "b"}, Followup: settings.Proof{Code: "LACKING"},
		Controls: settings.Controls{ExecutableSHA256: "x", MessageLacking: true,
			Interrupt: &settings.Control{Kind: "k", Protocol: "p", BaseSchemaSHA256: "b", SchemaSHA256: "i"}}}
	if err != nil || !reflect.DeepEqual(found, want) || refused == nil || *refused != (settings.SchemaRefusal{Proof: "message", Code: "LACKING"}) ||
		!reflect.DeepEqual(said.asked, probe.Request{ExecutablePath: "/l", Expected: &probe.Expected{CanonicalPath: "/c", SHA256: "x"}}) {
		t.Fatalf("%+v %+v %v, asked %+v", found, refused, err, said.asked)
	}
	said.answer.Refused = nil
	said.answer.Found.Message = &probe.Control{Kind: "m"}
	if found, refused, err := (Client{Task: said}).Check(t.Context(), pick); err != nil || refused != nil || found.Controls.Message == nil || found.Controls.Message.Kind != "m" {
		t.Fatal(found, refused, err)
	}
}

func TestAFileIsPickedByItsNameAlone(t *testing.T) {
	said := &task{answer: &probe.Response{Found: &probe.Found{}}}
	if _, _, err := (Client{Task: said}).Check(t.Context(), settings.CodexPick{Path: "/l"}); err != nil || said.asked != (probe.Request{ExecutablePath: "/l"}) {
		t.Fatal(err, said.asked)
	}
}

// Only the closed codes go on, and only an incompatible Codex has a version.
func TestACheckThatFoundNothingIsAClosedFailureBesideItsRefusal(t *testing.T) {
	refusal := &probe.Refusal{Proof: "base", Code: "LACKING"}
	incompatible := &probe.Failure{Code: "CODEX_HOST_INCOMPATIBLE", Check: "LACKING", Version: "1.2.3"}
	for name, row := range map[string]struct {
		said *task
		want domain.CodexFailure
	}{
		"refused":  {&task{answer: &probe.Response{Refused: refusal, Failed: incompatible}}, domain.CodexFailure{Code: domain.CodexIncompatible, Version: "1.2.3"}},
		"unsafe":   {&task{fails: &probe.Failure{Code: "CODEX_HOST_EXECUTABLE_UNSAFE", Version: "1"}}, domain.CodexFailure{Code: domain.CodexUnsafe}},
		"stale":    {&task{fails: &probe.Failure{Code: "CODEX_HOST_DISCOVERY_CANDIDATE_STALE"}}, domain.CodexFailure{Code: domain.CodexStale}},
		"no file":  {&task{fails: &probe.Failure{Code: "CODEX_HOST_SELECTION_INVALID"}}, domain.CodexFailure{Code: domain.CodexSelection}},
		"new code": {&task{fails: &probe.Failure{Code: "/a/path"}}, domain.CodexFailure{Code: domain.CodexFailed}},
		"failed":   {&task{fails: errors.New("/a/path")}, domain.CodexFailure{Code: domain.CodexFailed}},
		"nothing":  {&task{}, domain.CodexFailure{Code: domain.CodexFailed}},
	} {
		found, refused, err := Client{Task: row.said}.Check(t.Context(), pick)
		if settings.FailureOf(err) != row.want || err.Error() != string(row.want.Code) || !reflect.DeepEqual(found, settings.Checked{}) ||
			(refused != nil) != (name == "refused") {
			t.Error(name, found, refused, err)
		}
	}
}
