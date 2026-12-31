package process

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	execution "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
)

// Real execution and process services over an in-memory authority and a
// controlled native preparer. No native or provider process is qualified.
type admissionAccess struct {
	*accessrepo.Repository
	reads int
}

func (a *admissionAccess) WithSnapshot(ctx context.Context, id string, f func(port.AccessSnapshot) error) error {
	a.reads++
	return a.Repository.WithSnapshot(ctx, id, f)
}

type admissionTasks struct{ binding authority.Binding }

func (o *admissionTasks) WithCurrent(_ context.Context, inspect func(*authority.Binding) error) error {
	b := o.binding
	return inspect(&b)
}

type admissionClock struct{ now time.Time }

func (c *admissionClock) Now() time.Time { return c.now }

type admissionReservation struct{ intents []processdomain.Intent }

func (r *admissionReservation) Reserve(_ context.Context, in processdomain.Intent) (*repo.ProcessReceipt, error) {
	r.intents = append(r.intents, in)
	return &repo.ProcessReceipt{Status: repo.Reserved, Intent: in}, nil
}

type admissionFixture struct {
	access       *admissionAccess
	tasks        *admissionTasks
	clock        *admissionClock
	issuer       *execution.Capability
	native       *preparationNative
	reservations *admissionReservation
}

func newAdmissionFixture(t *testing.T) *admissionFixture {
	t.Helper()
	f := &admissionFixture{access: &admissionAccess{Repository: accessrepo.New()}, clock: &admissionClock{time.UnixMilli(1900000000000)}, reservations: &admissionReservation{},
		native: &preparationNative{scope: client.Scope{RuntimeID: "cli", WorkspaceID: "code", Root: "/code", Cwd: "/code", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}}
	identity := authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 4}
	policy := authority.Policy{Workspaces: []authority.Scope{{WorkspaceID: "code", Root: "/code", Mode: authority.Subtree, Access: authority.ReadAccess}}, Capabilities: []authority.Capability{authority.Shell}, Commands: authority.WorkspaceCommands, Network: authority.NoNetwork, ExpiresAt: f.clock.now.Add(12 * time.Hour)}
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 1, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "code", Root: "/code", Access: authority.ReadAccess, RootIdentity: f.native.scope.RootIdentity, ShellVerified: true}}, Capabilities: policy.Capabilities, Commands: policy.Commands, Network: policy.Network, ExpiresAt: policy.ExpiresAt}
	grant, err := authority.Derive(approval, authority.Admission{Identity: identity, AuthorityID: "authority", ComputerID: "computer", ComputerGeneration: 1, Policy: policy}, f.clock.now)
	if err != nil {
		t.Fatal(err)
	}
	participant, err := authority.Create(*grant, authority.ParticipantAdmission{ParticipantID: "participant", Role: authority.Main, MutationOwnership: authority.NoOwnership})
	if err != nil {
		t.Fatal(err)
	}
	f.access.PutApproval(approval)
	f.access.PutParticipant(*participant)
	f.tasks = &admissionTasks{authority.Binding{Identity: identity, ParticipantID: "participant", TurnID: "turn"}}
	f.issuer, err = execution.New(f.access, f.tasks, f.clock, connectordomain.ExecutionCeiling{Participant: *participant, Approval: approval})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *admissionFixture) admission(operation string) *Admission {
	return NewAdmission(operation, f.issuer, f.native, f.reservations, f.clock, &sync.Mutex{})
}

func TestAdmissionOpensOverTheLeaseItAdmitted(t *testing.T) {
	f := newAdmissionFixture(t)
	ctx := context.Background()
	admission := f.admission("op")
	if f.access.reads != 0 {
		t.Fatal("construction admitted")
	}
	admitted := f.clock.now
	lease, err := admission.Admit(ctx)
	if err != nil || lease.AuthorityID != "authority" || lease.OwnerID != "owner" || lease.SessionID != "session" || lease.TaskID != "task" || lease.TaskEpoch != 4 || lease.ParticipantID != "participant" || lease.TurnID != "turn" || f.access.reads != 1 {
		t.Fatal(lease, err, f.access.reads)
	}
	f.clock.now = f.clock.now.Add(time.Second)
	contract, err := lease.Open()
	if err != nil || contract == nil || f.access.reads != 1 {
		t.Fatal("open admitted again", err, f.access.reads)
	}
	if _, err := contract.Prepare(ctx, PrepareRequest{OperationID: "op", Invocation: Invocation{RuntimeID: "cli", SessionID: "session", ModelID: "model", AdmissionID: "authority", Arguments: []string{"--print"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := contract.Start(ctx, StartRequest{OperationID: "op"}); err != nil {
		t.Fatal(err)
	}
	// The process carries the admitted binding and the admission's own deadline.
	got := f.reservations.intents
	if len(got) != 1 || got[0].Binding != f.tasks.binding || !got[0].Deadline.Equal(admitted.Add(authority.OrdinaryExecutionLifetime)) {
		t.Fatalf("reservation %+v", got)
	}
}

// Both refusals leave in this contract's own terms.
func TestAdmissionRefusalsStayContractFailures(t *testing.T) {
	ctx := context.Background()
	f := newAdmissionFixture(t)
	f.tasks.binding.TurnID = ""
	var domain *authority.Failure
	var out *Failure
	lease, err := f.admission("op").Admit(ctx)
	if lease != nil || !errors.As(err, &out) || out.Code != "AUTHORITY_TASK_MISMATCH" || out.Outcome != "refused" || errors.As(err, &domain) {
		t.Fatal(lease, err)
	}
	f = newAdmissionFixture(t)
	lease, err = f.admission("").Admit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	contract, err := lease.Open()
	if contract != nil || !errors.As(err, &out) || out.Code != "PROCESS_INPUT_INVALID" || out.Outcome != "refused" {
		t.Fatal(contract, err)
	}
}

func TestAdmissionWithoutAnIssuerRefusesACancelledCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, want := NewAdmission("operation", (*execution.Capability)(nil), nil, nil, nil, nil).Admit(ctx)
	if want == nil {
		t.Fatal("a nil issuer admitted")
	}
	for name, a := range map[string]*Admission{"zero": {}, "nil": NewAdmission("operation", nil, nil, nil, nil, nil)} {
		if lease, err := a.Admit(ctx); lease != nil || err == nil || err.Error() != want.Error() {
			t.Fatalf("%s: %v, %v; want %v", name, lease, err, want)
		}
	}
}
