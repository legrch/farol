package route

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

const (
	folder  = "00000000-0000-4000-8000-000000000001"
	project = "00000000-0000-4000-8000-000000000002"
)

type owner struct {
	asked   []codex.Choice
	revoked int
	outcome app.Outcome
	err     error
}

func (o *owner) Approve(_ context.Context, command app.ApproveCommand) (*app.ApproveResult, error) {
	o.asked = append(o.asked, command.Choice)
	return &app.ApproveResult{Outcome: o.outcome, ProjectID: project, ProjectRoot: "/project", ExpiresAt: time.UnixMilli(1_900_000_000_123)}, o.err
}

func (o *owner) Revoke(context.Context, app.RevokeCommand) (*app.RevokeResult, error) {
	o.revoked++
	return &app.RevokeResult{Outcome: o.outcome}, o.err
}

type served struct {
	owner
	told  []bool
	spent map[string]bool
}

func (s *served) call(t *testing.T, method, operation, body string) (*envelope.Outcome, error) {
	t.Helper()
	if s.spent == nil {
		s.spent = map[string]bool{}
	}
	calls := Calls{Routes: &s.owner, Commanded: func(_ context.Context, answered bool) { s.told = append(s.told, answered) }, Claim: func(id string) error {
		if s.spent[id] {
			return fence.ErrReused
		}
		s.spent[id] = true
		return nil
	}}
	found, ok := calls.Methods()[method]
	if !ok || !found.Concurrent || !wire.RequiresOperationID(method) {
		t.Fatalf("%s is no effect that runs beside the others", method)
	}
	return found.Handle(t.Context(), envelope.Request{OperationID: operation, Body: json.RawMessage(body)})
}

func answered(t *testing.T, outcome *envelope.Outcome, err error) string {
	t.Helper()
	if err != nil || outcome.Status != "ok" {
		t.Fatalf("%+v %v", outcome, err)
	}
	return string(outcome.Data)
}

func TestAnApprovalCarriesTheChoiceAndItsEnd(t *testing.T) {
	s := &served{owner: owner{outcome: app.Outcome{Status: app.Done}}}
	outcome, err := s.call(t, "task.codex.route.approve", "one", fmt.Sprintf(`{"workspaceId":%q,"projectId":%q,"sandbox":"read-only"}`, folder, project))
	want := fmt.Sprintf(`{"status":"done","projectId":%q,"projectRoot":"/project","expiresAtMillis":"1900000000123"}`, project)
	var got, expected any
	if json.Unmarshal([]byte(answered(t, outcome, err)), &got) != nil || json.Unmarshal([]byte(want), &expected) != nil || fmt.Sprint(got) != fmt.Sprint(expected) {
		t.Fatalf("%s", outcome.Data)
	}
	if len(s.asked) != 1 || s.asked[0] != (codex.Choice{WorkspaceID: folder, ProjectID: project, Sandbox: "read-only"}) {
		t.Fatalf("%+v", s.asked)
	}
	if fmt.Sprint(s.told) != "[false true]" {
		t.Fatalf("the connection was told %v", s.told)
	}
}

// Only a saved route has a project and an end. What is not known is said as that.
func TestARefusalAndAnUnknownEndNameNoRoute(t *testing.T) {
	for want, outcome := range map[string]app.Outcome{
		`{"code":"CODEX_TASK_ROUTE_REFUSED","detail":"git_identity","status":"refused"}`: {Status: app.Refused, Code: codex.RouteRefused, Detail: codex.GitIdentity},
		`{"code":"SETTINGS_WRITE_FAILED","status":"unknown"}`:                            {Status: app.Unknown, Code: codex.SettingsUnsaved},
	} {
		s := &served{owner: owner{outcome: outcome}}
		for _, asked := range [][2]string{{"task.codex.route.approve", fmt.Sprintf(`{"workspaceId":%q,"sandbox":"read-only"}`, folder)}, {"task.codex.route.revoke", `{}`}} {
			got, err := s.call(t, asked[0], asked[0], asked[1])
			var said map[string]any
			if json.Unmarshal([]byte(answered(t, got, err)), &said) != nil {
				t.Fatal("no answer")
			}
			raw, _ := json.Marshal(said)
			if string(raw) != want {
				t.Fatalf("%s: %s", asked[0], raw)
			}
		}
	}
}

func TestARepeatedOrMalformedRequestChangesNothing(t *testing.T) {
	s := &served{owner: owner{outcome: app.Outcome{Status: app.Done}}}
	if _, err := s.call(t, "task.codex.route.revoke", "once", `{}`); err != nil {
		t.Fatal(err)
	}
	if again, err := s.call(t, "task.codex.route.revoke", "once", `{}`); err != nil || again.Status != "unknown" || again.Code != codeRepeated {
		t.Fatalf("%+v %v", again, err)
	}
	for _, body := range []string{`{}`, `{"workspaceId":"x","sandbox":"danger-full-access"}`, `{"workspaceId":"x","sandbox":"read-only","socketPath":"/tmp/s"}`} {
		if got, err := s.call(t, "task.codex.route.approve", body, body); err == nil && got.Status != "refused" {
			t.Fatalf("%s: %+v", body, got)
		}
	}
	if got, err := s.call(t, "task.codex.route.revoke", "", `{}`); err == nil && got.Status != "refused" {
		t.Fatalf("without an operation ID: %+v", got)
	}
	if s.revoked != 1 || len(s.asked) != 0 {
		t.Fatalf("%d revokes, %d approvals", s.revoked, len(s.asked))
	}
}

func TestAFailureOfTheOwnerIsNoAnswer(t *testing.T) {
	broken := errors.New("broken")
	s := &served{owner: owner{err: broken}}
	if got, err := s.call(t, "task.codex.route.revoke", "one", `{}`); got != nil || !errors.Is(err, broken) {
		t.Fatalf("%+v %v", got, err)
	}
	if fmt.Sprint(s.told) != "[false true]" {
		t.Fatalf("the connection was told %v", s.told)
	}
}
