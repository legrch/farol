package authority

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	folder "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// route is the route over an owner that admits everything and folders that note
// what they were asked.
type route struct {
	capability.ResumeDesktop
	facts     capability.ResumeFacts
	slot      admission.Slot
	commanded []bool
	added     *folder.AddCommand
	verified  *folder.VerifyCommand
	held      service.HoldCommand
	refuses   bool
	released  int
	// asked counts the changes that reached the owner of the authority.
	asked int
	// announces has a change announced and taken back before it is made.
	announces bool
	// working has something under way that an update waits for, and quiets counts
	// what the updates that were let in still hold off.
	working bool
	quiets  int
	// running has a command of the connector run on.
	running bool
	// changes are those the owner of the settings read, and announced what it was told.
	changes   []capability.AuthorityChange
	announced []string
	unchanged bool
}

func (r *route) Facts() capability.ResumeFacts { return r.facts }

func (r *route) QuietForUpdate() (func(), bool) {
	if r.working {
		return nil, false
	}
	r.quiets++
	return func() { r.quiets-- }, true
}

func (r *route) Change(ctx context.Context, command service.ChangeCommand) (*service.ChangeResult, error) {
	r.asked++
	if r.announces && command.Announce != nil {
		command.Announce(ctx)(true)
	}
	recorded, err := command.Apply(ctx)
	return &service.ChangeResult{Outcome: service.Outcome{Status: recorded.Status, Code: recorded.Code}, ConnectorStopped: true, SettingsStopped: true}, err
}

func (r *route) Hold(_ context.Context, command service.HoldCommand) (*service.HoldResult, error) {
	r.held = command
	if r.refuses {
		return &service.HoldResult{Held: service.Held{HeldBy: service.AuthorityChange, Running: "computer.rename"}}, nil
	}
	return &service.HoldResult{Release: func() { r.released++ }}, nil
}

func (r *route) Add(_ context.Context, command folder.AddCommand) (*folder.AddResult, error) {
	r.added = &command
	out := &folder.AddResult{WorkspaceID: "folder"}
	out.Status = capability.RecordDone
	return out, nil
}

func (r *route) Verify(_ context.Context, command folder.VerifyCommand) (*folder.VerifyResult, error) {
	r.verified = &command
	out := &folder.VerifyResult{WritableByOthers: true}
	out.Status = capability.RecordDone
	return out, nil
}

func (r *route) Applied(change capability.AuthorityChange) (func(context.Context) (capability.Recorded, error), error) {
	r.changes = append(r.changes, change)
	if change.Kind != "rename" && change.Kind != "codexHost" && change.Kind != "codexHostFailure" {
		return nil, errors.New("none")
	}
	return func(context.Context) (capability.Recorded, error) {
		return capability.Recorded{Status: capability.RecordUnknown, Code: "LOST"}, nil
	}, nil
}

func (r *route) Announced(change capability.AuthorityChange) func(context.Context) func(bool) string {
	return func(context.Context) func(bool) string {
		r.announced = append(r.announced, change.Kind)
		return func(bool) string { r.announced = append(r.announced, "retracted"); return "" }
	}
}

func (r *route) Unchanged(context.Context, capability.AuthorityChange) bool { return r.unchanged }

func (r *route) calls() Calls {
	return Calls{Authority: r, Folders: r, Desktop: r, Slot: &r.slot, Holds: NewHolds(), NewID: func() string { return "hold" },
		Running:   func() bool { return r.running },
		Commanded: func(_ context.Context, answered bool) { r.commanded = append(r.commanded, answered) },
		Settings:  r,
		State: func(context.Context) (wire.SettingsDocumentState, error) {
			return wire.SettingsDocumentState{Sequence: "1", Served: "none"}, nil
		},
		Claim: func(id string) error {
			if id == "used" {
				return fence.ErrReused
			}
			return nil
		}}
}

func ask[Out any](t *testing.T, calls Calls, method, body string) (out Out) {
	t.Helper()
	got, err := calls.Methods()[method].Handle(context.Background(), envelope.Request{OperationID: "op", Body: json.RawMessage(body)})
	if err != nil || got.Status != "ok" || json.Unmarshal(got.Data, &out) != nil {
		t.Fatal(method, got, err)
	}
	return out
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func TestAChangeCarriesWhatItsOwnerSaid(t *testing.T) {
	r := &route{facts: capability.ResumeFacts{Agent: true, Editing: true}}
	calls := r.calls()
	lost := ask[wire.ComputerAuthorityChanged](t, calls, "computer.authority.change",
		`{"command":"{\"kind\":\"computer.rename\"}","change":{"kind":"rename","now":"n","input":"{\"name\":\"a\"}"}}`)
	if lost.Status != "unknown" || text(lost.Code) != "LOST" || !lost.Stopped || !lost.Recorded || len(r.commanded) != 2 || !r.commanded[1] {
		t.Fatalf("%+v %v", lost, r.commanded)
	}
	added := ask[wire.ComputerAuthorityChanged](t, calls, "computer.authority.change",
		`{"command":"{\"kind\":\"computer.add-workspace\",\"access\":\"read\"}","add":{"selectionId":"s","access":"read"}}`)
	if added.Status != "done" || text(added.WorkspaceId) != "folder" || r.added.SelectionID != "s" || r.added.Access != "read" || !r.added.Facts.Agent || !r.added.Facts.Editing {
		t.Fatalf("%+v %+v", added, r.added)
	}
	free, _ := r.slot.Claim()
	defer free()
	checked := ask[wire.ComputerAuthorityChanged](t, calls, "computer.authority.change",
		`{"command":"{\"kind\":\"computer.verify-workspace\",\"workspaceId\":\"w\"}","verify":{"workspaceId":"w","expectedRevision":"7"}}`)
	if checked.WritableByOthers == nil || !*checked.WritableByOthers || *r.verified.ExpectedRevision != 7 || !r.verified.Facts.Connecting {
		t.Fatalf("%+v %+v", checked, r.verified)
	}
}

// A change of the settings is announced by the one who knows it, and no other.
func TestOnlyAChangeOfTheSettingsIsAnnounced(t *testing.T) {
	r := &route{announces: true}
	calls := r.calls()
	for _, body := range []string{
		`{"command":"{\"kind\":\"computer.rename\"}","change":{"kind":"rename","now":"n","input":"{\"name\":\"a\"}"}}`,
		`{"command":"{\"kind\":\"computer.add-workspace\",\"access\":\"read\"}","add":{"selectionId":"s","access":"read"}}`,
	} {
		ask[wire.ComputerAuthorityChanged](t, calls, "computer.authority.change", body)
	}
	if strings.Join(r.announced, " ") != "rename retracted" {
		t.Fatal(r.announced)
	}
}

// The owner of the settings reads a change as it was asked for, and is not asked
// where its revision is none.
func TestAChangeReachesTheOwnerOfTheSettingsAsAsked(t *testing.T) {
	r := &route{}
	const request = `{"command":"{\"kind\":\"computer.rename\"}","change":{"kind":"rename","now":"n","revision":"REVISION","input":"{\"name\":\"a\"}"}}`
	ask[wire.ComputerAuthorityChanged](t, r.calls(), "computer.authority.change", strings.Replace(request, "REVISION", "7", 1))
	if len(r.changes) != 1 || r.changes[0].Kind != "rename" || r.changes[0].Now != "n" || *r.changes[0].Revision != 7 || string(r.changes[0].Input) != `{"name":"a"}` {
		t.Fatalf("%+v", r.changes)
	}
	odd := "x"
	if change, read := changing(wire.SettingsDocumentChange{Kind: "rename", Revision: &odd}); read {
		t.Fatalf("read as asked over a revision: %+v", change)
	}
}

// A failed check that changes nothing is done at once, whatever the owner of the
// authority would say of a change and while a desktop quits. Any other change is
// the owner's to admit, one that changes nothing too.
func TestAFailedCheckThatChangesNothingAsksForNoAdmission(t *testing.T) {
	for name, row := range map[string]struct {
		kind, command     string
		unchanged, closed bool
		status            string
		asked             int
	}{
		"another file":                  {"codexHostFailure", "host.select-codex", true, false, "done", 0},
		"another file as Farol quits":   {"codexHostFailure", "host.select-codex", true, true, "done", 0},
		"the saved file":                {"codexHostFailure", "host.verify-codex", false, false, "unknown", 1},
		"the saved file as Farol quits": {"codexHostFailure", "host.verify-codex", false, true, "refused", 0},
		"a checked Codex":               {"codexHost", "host.select-codex", true, false, "unknown", 1},
	} {
		r := &route{facts: capability.ResumeFacts{Closed: row.closed}, unchanged: row.unchanged}
		calls := r.calls()
		got := ask[wire.ComputerAuthorityChanged](t, calls, "computer.authority.change",
			`{"command":"{\"kind\":\"`+row.command+`\"}","change":{"kind":"`+row.kind+`","now":"n","input":"{}"}}`)
		if got.Status != row.status || r.asked != row.asked || len(r.commanded) != 2*row.asked || got.Stopped != (row.asked > 0) || got.State.Sequence != "1" {
			t.Errorf("%s: %+v, asked %d", name, got, r.asked)
		}
	}
}

func TestAChangeThatIsNotItsCommandAsksNobody(t *testing.T) {
	r := &route{}
	for _, body := range []string{
		`{"command":"{\"kind\":\"computer.add-workspace\",\"access\":\"read\"}","add":{"access":"write"}}`,
		`{"command":"{\"kind\":\"computer.rename\"}","add":{}}`,
		`{"command":"{\"kind\":\"computer.verify-workspace\",\"workspaceId\":\"w\"}","verify":{"workspaceId":"v"}}`,
		`{"command":"{\"kind\":\"computer.update-git-history\",\"workspaceId\":\"w\",\"approved\":false}","change":{"kind":"history","now":"n","input":"{\"workspaceId\":\"w\",\"approved\":true}"}}`,
		`{"command":"{","change":{"kind":"rename","now":"n","input":"{}"}}`,
		`{"command":"{\"kind\":\"computer.rename\"}","change":{"kind":"rename","now":"n","input":"["}}`,
	} {
		got := ask[wire.ComputerAuthorityChanged](t, r.calls(), "computer.authority.change", body)
		if got.Status != "refused" || text(got.Code) != codeInput {
			t.Fatal(body, got.Status, text(got.Code))
		}
	}
	r.facts.Closed = true
	closed := ask[wire.ComputerAuthorityChanged](t, r.calls(), "computer.authority.change",
		`{"command":"{\"kind\":\"computer.rename\"}","change":{"kind":"rename","now":"n","input":"{}"}}`)
	if closed.Status != "refused" || text(closed.Code) != codeTransition || r.commanded != nil || r.added != nil || r.verified != nil {
		t.Fatal(closed.Status, text(closed.Code), r.commanded)
	}
}

func TestEachKindHoldsItsOwn(t *testing.T) {
	r := &route{}
	calls := r.calls()
	if got := ask[wire.ComputerAuthorityHeld](t, calls, "computer.authority.hold", `{"kind":"update"}`); got.Status != "done" || text(got.Id) != "hold" || r.held.Holder != service.AuthorityChange {
		t.Fatal(got, r.held)
	}
	ask[wire.ComputerAuthorityReleased](t, calls, "computer.authority.release", `{"id":"hold"}`)
	if r.released != 1 {
		t.Fatal(r.released)
	}
	r.refuses = true
	if got := ask[wire.ComputerAuthorityHeld](t, calls, "computer.authority.hold", `{"kind":"update"}`); got.Status != "refused" || got.Id != nil || text(got.HeldBy) != "authority-change" || text(got.Running) != "computer.rename" {
		t.Fatal(got)
	}
	// Only a granted hold of an update tells of the tasks handed off.
	calls.HandedOff = func() string { return "some" }
	for kind, told := range map[string]string{"check": "", "update": "some"} {
		r.refuses = false
		if got := ask[wire.ComputerAuthorityHeld](t, calls, "computer.authority.hold", `{"kind":"`+kind+`"}`); got.Status != "done" || text(got.HandedOff) != told {
			t.Fatal(kind, got.Status, text(got.HandedOff))
		}
		ask[wire.ComputerAuthorityReleased](t, calls, "computer.authority.release", `{"id":"hold"}`)
	}
	r.refuses = true
	if got := ask[wire.ComputerAuthorityHeld](t, calls, "computer.authority.hold", `{"kind":"update"}`); got.HandedOff != nil {
		t.Fatal("told without a hold", *got.HandedOff)
	}
	// Once closed only the update that closed it still holds.
	r.refuses, r.facts.Closed = false, true
	for kind, status := range map[string]string{"check": "refused", "update": "done"} {
		if got := ask[wire.ComputerAuthorityHeld](t, calls, "computer.authority.hold", `{"kind":"`+kind+`"}`); got.Status != status {
			t.Fatal(kind, got.Status)
		}
	}
	if r.slot.Busy() {
		t.Fatal("a refused check holds the slot")
	}
}

// An update waits for what the desktop has under way before it takes anything,
// and keeps new work off for as long as it is held.
func TestAnUpdateIsHeldOverNothingUnderWay(t *testing.T) {
	const update = `{"kind":"update"}`
	r := &route{working: true}
	calls := r.calls()
	calls.HandedOff = func() string { return "some" }
	got := ask[wire.ComputerAuthorityHeld](t, calls, "computer.authority.hold", update)
	if got.Status != "refused" || text(got.Code) != "UPDATE_WORK_PENDING" || got.Id != nil || got.HeldBy != nil || got.HandedOff != nil || r.held.Holder != "" {
		t.Fatal(got.Status, text(got.Code), r.held)
	}
	// A check asks for no quiet and takes none.
	if got := ask[wire.ComputerAuthorityHeld](t, calls, "computer.authority.hold", `{"kind":"check"}`); got.Status != "done" || r.quiets != 0 {
		t.Fatal(got.Status, r.quiets)
	}
	ask[wire.ComputerAuthorityReleased](t, calls, "computer.authority.release", `{"id":"hold"}`)
	r.working = false
	if got := ask[wire.ComputerAuthorityHeld](t, calls, "computer.authority.hold", update); got.Status != "done" || r.quiets != 1 {
		t.Fatal(got.Status, r.quiets)
	}
	ask[wire.ComputerAuthorityReleased](t, calls, "computer.authority.release", `{"id":"hold"}`)
	if r.quiets != 0 || r.released != 1 {
		t.Fatal(r.quiets, r.released)
	}
	// The reservation is another's: the work it kept off goes on.
	r.refuses = true
	if got := ask[wire.ComputerAuthorityHeld](t, calls, "computer.authority.hold", update); got.Status != "refused" || text(got.Code) != codeTransition || r.quiets != 0 {
		t.Fatal(got.Status, text(got.Code), r.quiets)
	}
}

func TestARepeatedOrFormlessRequestRunsNothing(t *testing.T) {
	r := &route{}
	for name, method := range r.calls().Methods() {
		body := map[string]string{"computer.authority.change": `{"command":"{}"}`, "computer.authority.hold": `{"kind":"update"}`, "computer.authority.release": `{"id":"hold"}`}[name]
		for _, row := range []struct{ operation, body, status string }{{"used", body, "unknown"}, {"", body, "refused"}, {"op", `{"kind":1}`, "refused"}} {
			got, err := method.Handle(context.Background(), envelope.Request{OperationID: row.operation, Body: json.RawMessage(row.body)})
			if err != nil || got.Status != row.status || row.status == "unknown" && got.Code != codeRepeated {
				t.Fatal(name, row, got, err)
			}
		}
	}
	if r.held.Holder != "" || !strings.HasSuffix(codeRepeated, "repeated") {
		t.Fatal(r.held)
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

// An update that the owner asks for ends no command. A desktop that closed before
// it asked, at Quit or to restore the earlier version, ends them with its stop.
func TestAnUpdateIsHeldOverNoRunningCommand(t *testing.T) {
	const update = `{"kind":"update"}`
	r := &route{running: true}
	calls := r.calls()
	if got := ask[wire.ComputerAuthorityHeld](t, calls, "computer.authority.hold", update); got.Status != "refused" ||
		text(got.Code) != "UPDATE_WORK_PENDING" || got.Id != nil || r.quiets != 0 || r.held.Holder != "" {
		t.Fatal(got.Status, text(got.Code), r.quiets, r.held)
	}
	// A new command is kept out before the running ones are counted.
	calls.Running = func() bool {
		if r.quiets != 1 {
			t.Error("counted while a command could still begin")
		}
		return false
	}
	for _, closed := range []bool{false, true} {
		r.facts.Closed = closed
		if closed {
			calls.Running = func() bool { return true }
		}
		if got := ask[wire.ComputerAuthorityHeld](t, calls, "computer.authority.hold", update); got.Status != "done" || r.quiets != 1 {
			t.Fatal(closed, got.Status, text(got.Code), r.quiets)
		}
		ask[wire.ComputerAuthorityReleased](t, calls, "computer.authority.release", `{"id":"hold"}`)
	}
}
