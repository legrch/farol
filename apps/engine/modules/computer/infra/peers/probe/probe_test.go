package probe

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	contract "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
)

type task struct {
	asked  contract.Request
	answer *contract.Response
	fails  error
}

func (c *task) Check(_ context.Context, in contract.Request) (*contract.Response, error) {
	c.asked = in
	return c.answer, c.fails
}

var (
	chosen = settings.Codex{ExecutablePath: "/c", ExecutableSHA256: "x"}
	pick   = settings.CodexPick{Path: "/l", Expected: &chosen}
)

func TestTaskChecksTheChosenFile(t *testing.T) {
	said := &task{answer: &contract.Response{Refused: &contract.Refusal{Proof: "message", Code: "LACKING"},
		Found: &contract.Found{ExecutablePath: "/c", ExecutableSHA256: "x", Version: "1", Protocol: "p", SchemaSHA256: "s", MessageLacking: true,
			Capabilities: contract.Capabilities{Compaction: true}, Handoff: contract.Proof{BaseSchemaSHA256: "s", SchemaSHA256: "b"}, Followup: contract.Proof{Code: "LACKING"},
			Interrupt: &contract.Control{Kind: "k", Protocol: "p", BaseSchemaSHA256: "b", SchemaSHA256: "i"}}}}
	found, refused, err := Codex{Task: said}.Check(t.Context(), pick)
	want := settings.Checked{Codex: chosen, Version: "1", Protocol: "p", SchemaSHA256: "s",
		Capabilities: settings.Capabilities{Compaction: true}, Handoff: settings.Proof{BaseSchemaSHA256: "s", SchemaSHA256: "b"}, Followup: settings.Proof{Code: "LACKING"},
		Controls: settings.Controls{ExecutableSHA256: "x", MessageLacking: true,
			Interrupt: &settings.Control{Kind: "k", Protocol: "p", BaseSchemaSHA256: "b", SchemaSHA256: "i"}}}
	if err != nil || !reflect.DeepEqual(found, want) || refused == nil || *refused != (settings.SchemaRefusal{Proof: "message", Code: "LACKING"}) ||
		!reflect.DeepEqual(said.asked, contract.Request{ExecutablePath: "/l", Expected: &contract.Expected{CanonicalPath: "/c", SHA256: "x"}}) {
		t.Fatalf("%+v %+v %v, asked %+v", found, refused, err, said.asked)
	}
	said.answer.Refused = nil
	said.answer.Found.Message = &contract.Control{Kind: "m"}
	if found, refused, err := (Codex{Task: said}).Check(t.Context(), pick); err != nil || refused != nil || found.Controls.Message == nil || found.Controls.Message.Kind != "m" {
		t.Fatal(found, refused, err)
	}
}

func TestAFileIsPickedByItsNameAlone(t *testing.T) {
	said := &task{answer: &contract.Response{Found: &contract.Found{}}}
	if _, _, err := (Codex{Task: said}).Check(t.Context(), settings.CodexPick{Path: "/l"}); err != nil || said.asked != (contract.Request{ExecutablePath: "/l"}) {
		t.Fatal(err, said.asked)
	}
}

// Only the closed codes go on, and only an incompatible Codex has a version.
func TestACheckThatFoundNothingIsAClosedFailureBesideItsRefusal(t *testing.T) {
	refusal := &contract.Refusal{Proof: "base", Code: "LACKING"}
	incompatible := &contract.Failure{Code: "CODEX_HOST_INCOMPATIBLE", Check: "LACKING", Version: "1.2.3"}
	for name, row := range map[string]struct {
		said *task
		want settings.CodexFailure
	}{
		"refused":  {&task{answer: &contract.Response{Refused: refusal, Failed: incompatible}}, settings.CodexFailure{Code: settings.CodexIncompatible, Version: "1.2.3"}},
		"unsafe":   {&task{fails: &contract.Failure{Code: "CODEX_HOST_EXECUTABLE_UNSAFE", Version: "1"}}, settings.CodexFailure{Code: settings.CodexUnsafe}},
		"stale":    {&task{fails: &contract.Failure{Code: "CODEX_HOST_DISCOVERY_CANDIDATE_STALE"}}, settings.CodexFailure{Code: settings.CodexStale}},
		"no file":  {&task{fails: &contract.Failure{Code: "CODEX_HOST_SELECTION_INVALID"}}, settings.CodexFailure{Code: settings.CodexSelection}},
		"new code": {&task{fails: &contract.Failure{Code: "/a/path"}}, settings.CodexFailure{Code: settings.CodexFailed}},
		"failed":   {&task{fails: errors.New("/a/path")}, settings.CodexFailure{Code: settings.CodexFailed}},
		"nothing":  {&task{}, settings.CodexFailure{Code: settings.CodexFailed}},
	} {
		found, refused, err := Codex{Task: row.said}.Check(t.Context(), pick)
		if settings.FailureOf(err) != row.want || err.Error() != string(row.want.Code) || !reflect.DeepEqual(found, settings.Checked{}) ||
			(refused != nil) != (name == "refused") {
			t.Error(name, found, refused, err)
		}
	}
}
