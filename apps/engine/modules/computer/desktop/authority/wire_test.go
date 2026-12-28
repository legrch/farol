package authority

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// recorder answers every command and notes what it was asked.
type recorder struct {
	applied  []service.ApplyCommand
	acquired []service.AcquireCommand
	released []service.ReleaseCommand
	change   service.ApplyResult
	hold     service.AcquireResult
	fails    error
}

func (r *recorder) Apply(_ context.Context, command service.ApplyCommand) (*service.ApplyResult, error) {
	r.applied = append(r.applied, command)
	return &r.change, r.fails
}

func (r *recorder) Acquire(_ context.Context, command service.AcquireCommand) (*service.AcquireResult, error) {
	r.acquired = append(r.acquired, command)
	return &r.hold, r.fails
}

func (r *recorder) Release(_ context.Context, command service.ReleaseCommand) (*service.ReleaseResult, error) {
	r.released = append(r.released, command)
	return &service.ReleaseResult{}, r.fails
}

func served(owner Owner) map[string]envelope.Method {
	return Calls{Authority: owner, Claim: fence.New().Claim, State: func(ctx context.Context) (wire.SettingsDocumentState, error) {
		return wire.SettingsDocumentState{Sequence: "1", Served: "none"}, ctx.Err()
	}}.Methods()
}

const (
	shown    = `"state":{"sequence":"1","served":"none"}`
	renaming = `{"command":"{\"kind\":\"computer.rename\"}","change":{"kind":"rename","now":"n","revision":"7","input":"{\"name\":\"a\"}"}}`
)

func answer(t *testing.T, owner Owner, method, body string) string {
	t.Helper()
	got, err := served(owner)[method].Handle(context.Background(), envelope.Request{OperationID: "op", Body: json.RawMessage(body)})
	if err != nil || got.Status != "ok" {
		t.Fatal(method, got, err)
	}
	return string(got.Data)
}

func TestTheAnswersCarryWhatTheOwnerSaid(t *testing.T) {
	r := &recorder{change: service.ApplyResult{Status: service.Unknown, Code: "LOST", ConnectorStopped: true, SettingsStopped: true, WorkspaceID: "folder",
		Verified: &capability.AuthorityVerified{Drift: "same"}, Held: service.Held{HeldBy: service.AuthorityChange, Running: "computer.rename"}},
		hold: service.AcquireResult{Status: service.Done, ID: "hold", HandedOff: "some"}}
	for _, row := range [][3]string{
		{"computer.authority.change", renaming, `{"status":"unknown","code":"LOST","stopped":true,"recorded":true,` + shown +
			`,"heldBy":"authority-change","running":"computer.rename","workspaceId":"folder","writableByOthers":false,"drift":"same"}`},
		{"computer.authority.hold", `{"kind":"update"}`, `{"status":"done","id":"hold","handedOff":"some",` + shown + `}`},
		{"computer.authority.release", `{"id":"hold"}`, `{"status":"done"}`},
	} {
		if got := answer(t, r, row[0], row[1]); got != row[2] {
			t.Errorf("%s\n got %s\nwant %s", row[0], got, row[2])
		}
	}
	if change := r.applied[0].Change; r.applied[0].Command != `{"kind":"computer.rename"}` || change.Kind != "rename" || change.Now != "n" ||
		*change.Revision != 7 || string(change.Input) != `{"name":"a"}` || !r.acquired[0].Update || r.released[0].ID != "hold" {
		t.Fatalf("%+v %+v %+v", r.applied, r.acquired, r.released)
	}
}

func TestARepeatedOrFormlessRequestRunsNothing(t *testing.T) {
	r := &recorder{change: service.ApplyResult{Status: service.Done}, hold: service.AcquireResult{Status: service.Refused}}
	for name, body := range map[string]string{"computer.authority.change": renaming, "computer.authority.hold": `{"kind":"update"}`, "computer.authority.release": `{"id":"hold"}`} {
		method := served(r)[name]
		for _, row := range []struct{ operation, body, status string }{{"op", body, "ok"}, {"op", body, "unknown"}, {"", body, "refused"}, {"other", `{"kind":1}`, "refused"}} {
			got, err := method.Handle(context.Background(), envelope.Request{OperationID: row.operation, Body: json.RawMessage(row.body)})
			if err != nil || got.Status != row.status || row.status == "unknown" && got.Code != "computer_authority_repeated" {
				t.Fatal(name, row, got, err)
			}
		}
	}
	if len(r.applied) != 1 || len(r.acquired) != 1 || len(r.released) != 1 {
		t.Fatal(r)
	}
}

// An authority failure whose code says the effect is unknown or unconfirmed is
// never reported as a refusal by the shared mapper, in any wrapping.
func TestUnknownEffectAuthorityFailuresStayUnknown(t *testing.T) {
	refused := domain.Fail("WORKSPACE_PATH_REFUSED", "native-workspace")
	for _, unknown := range []*domain.Failure{
		domain.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace"),
		domain.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "operation-store"),
		domain.Fail("COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED", "connector-owner"),
	} {
		for name, err := range map[string]error{
			"direct":        unknown,
			"wrapped":       fmt.Errorf("x: %w", unknown),
			"joined after":  errors.Join(refused, unknown),
			"joined before": errors.Join(unknown, refused),
		} {
			out, got := envelope.Result(nil, err)
			if out != nil || got != err {
				t.Fatalf("%s from %s, %s: mapped to %+v, %v", unknown.Code, unknown.Source, name, out, got)
			}
		}
	}
	out, err := envelope.Result(nil, fmt.Errorf("x: %w", refused))
	if err != nil || out == nil || out.Status != "refused" || out.Code != "WORKSPACE_PATH_REFUSED" {
		t.Fatalf("ordinary refusal mapped to %+v, %v", out, err)
	}
}
