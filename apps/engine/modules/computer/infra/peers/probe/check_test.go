package probe

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	probepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
)

type task struct {
	asked  probepeer.Request
	answer *probepeer.Response
	fails  error
}

func (c *task) Check(_ context.Context, in probepeer.Request) (*probepeer.Response, error) {
	c.asked = in
	return c.answer, c.fails
}

var (
	chosen = settings.Codex{
		ExecutablePath:   "/c",
		ExecutableSHA256: "x",
	}
	pick = settings.CodexPick{
		Path:     "/l",
		Expected: &chosen,
	}
)

func TestTaskChecksTheChosenFile(t *testing.T) {
	said := &task{answer: &probepeer.Response{Refused: &probepeer.Refusal{
		Proof: "message",
		Code:  "LACKING",
	},
		Found: &probepeer.Found{
			ExecutablePath:   "/c",
			ExecutableSHA256: "x",
			Version:          "1",
			Protocol:         "p",
			SchemaSHA256:     "s",
			MessageLacking:   true,
			Capabilities:     probepeer.Capabilities{Compaction: true},
			Handoff: probepeer.Proof{
				BaseSchemaSHA256: "s",
				SchemaSHA256:     "b",
			},
			Followup: probepeer.Proof{Code: "LACKING"},
			Interrupt: &probepeer.Control{
				Kind:             "k",
				Protocol:         "p",
				BaseSchemaSHA256: "b",
				SchemaSHA256:     "i",
			},
		}}}
	checked, err := Client{Task: said}.Check(t.Context(), pick)
	want := settings.Checked{
		Codex:        chosen,
		Version:      "1",
		Protocol:     "p",
		SchemaSHA256: "s",
		Capabilities: settings.Capabilities{Compaction: true},
		Handoff: settings.Proof{
			BaseSchemaSHA256: "s",
			SchemaSHA256:     "b",
		},
		Followup: settings.Proof{Code: "LACKING"},
		Controls: settings.Controls{
			ExecutableSHA256: "x",
			MessageLacking:   true,
			Interrupt: &settings.Control{
				Kind:             "k",
				Protocol:         "p",
				BaseSchemaSHA256: "b",
				SchemaSHA256:     "i",
			},
		},
	}
	if err != nil || !reflect.DeepEqual(checked.Found, want) || checked.Refused == nil || *checked.Refused != (settings.SchemaRefusal{
		Proof: "message",
		Code:  "LACKING",
	}) ||
		!reflect.DeepEqual(said.asked, probepeer.Request{
			ExecutablePath: "/l",
			Expected: &probepeer.Expected{
				CanonicalPath: "/c",
				SHA256:        "x",
			},
		}) {
		t.Fatalf("%+v %+v %v, asked %+v", checked.Found, checked.Refused, err, said.asked)
	}
	said.answer.Refused = nil
	said.answer.Found.Message = &probepeer.Control{Kind: "m"}
	if checked, err := (Client{Task: said}).Check(t.Context(), pick); err != nil || checked.Refused != nil || checked.Found.Controls.Message == nil || checked.Found.Controls.Message.Kind != "m" {
		t.Fatal(checked.Found, checked.Refused, err)
	}
}

func TestAFileIsPickedByItsNameAlone(t *testing.T) {
	said := &task{answer: &probepeer.Response{Found: &probepeer.Found{}}}
	if _, err := (Client{Task: said}).Check(t.Context(), settings.CodexPick{Path: "/l"}); err != nil || said.asked != (probepeer.Request{ExecutablePath: "/l"}) {
		t.Fatal(err, said.asked)
	}
}

// Only the closed codes go on, and only an incompatible Codex has a version.
func TestACheckThatFoundNothingIsAClosedFailureBesideItsRefusal(t *testing.T) {
	refusal := &probepeer.Refusal{
		Proof: "base",
		Code:  "LACKING",
	}
	incompatible := &probepeer.Failure{
		Code:    "CODEX_HOST_INCOMPATIBLE",
		Check:   "LACKING",
		Version: "1.2.3",
	}
	for name, row := range map[string]struct {
		said *task
		want domain.CodexFailure
	}{
		"refused": {&task{answer: &probepeer.Response{
			Refused: refusal,
			Failed:  incompatible,
		}}, domain.CodexFailure{
			Code:    domain.CodexIncompatible,
			Version: "1.2.3",
		}},
		"unsafe": {&task{fails: &probepeer.Failure{
			Code:    "CODEX_HOST_EXECUTABLE_UNSAFE",
			Version: "1",
		}}, domain.CodexFailure{Code: domain.CodexUnsafe}},
		"stale":    {&task{fails: &probepeer.Failure{Code: "CODEX_HOST_DISCOVERY_CANDIDATE_STALE"}}, domain.CodexFailure{Code: domain.CodexStale}},
		"no file":  {&task{fails: &probepeer.Failure{Code: "CODEX_HOST_SELECTION_INVALID"}}, domain.CodexFailure{Code: domain.CodexSelection}},
		"new code": {&task{fails: &probepeer.Failure{Code: "/a/path"}}, domain.CodexFailure{Code: domain.CodexFailed}},
		"failed":   {&task{fails: errors.New("/a/path")}, domain.CodexFailure{Code: domain.CodexFailed}},
		"nothing":  {&task{}, domain.CodexFailure{Code: domain.CodexFailed}},
	} {
		checked, err := Client{Task: row.said}.Check(t.Context(), pick)
		if settings.FailureOf(err) != row.want || err.Error() != string(row.want.Code) || checked != nil && !reflect.DeepEqual(checked.Found, settings.Checked{}) ||
			(checked != nil && checked.Refused != nil) != (name == "refused") {
			t.Error(name, checked, err)
		}
	}
}
