package relay

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type access struct {
	participant authority.Participant
	approval    authority.Approval
}

func (a access) WithSnapshot(_ context.Context, _ string, inspect func(port.AccessSnapshot) error) error {
	p, v := a.participant.Clone(), a.approval.Clone()
	return inspect(port.AccessSnapshot{Participant: &p, Approval: &v})
}

type live struct{ binding peer.TaskBinding }

func (l live) WithCurrent(_ context.Context, inspect func(*peer.TaskBinding) error) error {
	binding := l.binding
	return inspect(&binding)
}

type clock struct{}

func (clock) Now() time.Time { return time.UnixMilli(1900000000000) }

type files struct{ store.Workspace }

func (files) Read(context.Context, store.ReadRequest) (*store.ReadResponse, error) {
	witness := port.Root{Path: "/disposable", Device: "1", Inode: "2"}
	return &store.ReadResponse{Text: "test", Bytes: 4, SHA256: strings.Repeat("a", 64), Physical: witness, ApprovedPhysical: witness}, nil
}

type journal struct {
	repo.MutationRepository
	admits, saves int
}

func (j *journal) Admit(_ context.Context, in *mutation.State) (repo.MutationAdmission, error) {
	j.admits++
	out := in.Clone()
	return repo.MutationAdmission{Status: repo.MutationAdmitted, Record: &out}, nil
}
func (j *journal) Save(context.Context, *mutation.State) error { j.saves++; return nil }

type disk struct{ calls int }

func (d *disk) Mutate(_ context.Context, in store.MutationRequest) (*store.MutationReceipt, error) {
	d.calls++
	return &store.MutationReceipt{Operation: "write", RelativePath: in.Operation.Path(), Bytes: 1, AfterSHA256: strings.Repeat("b", 64)}, nil
}

type digest struct{}

func (digest) RequestSize(client.MutationDigestInput) (int, error) { return 0, nil }

func (digest) Digest(client.MutationDigestInput) (string, error) { return strings.Repeat("c", 64), nil }

// route is a Route over a real sealed ceiling of one write participant.
func route(t *testing.T) Route {
	t.Helper()
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.WriteAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}, Capabilities: []authority.Capability{authority.List, authority.Read, authority.Write}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock{}.Now().Add(time.Hour)}
	b := relayed().Binding
	grant, err := authority.Derive(approval, authority.Admission{Identity: authority.Identity{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch}, AuthorityID: "authority", ComputerID: "computer", ComputerGeneration: 3,
		Policy: authority.Policy{Workspaces: []authority.Scope{{WorkspaceID: "work", Root: "/disposable", Mode: authority.Subtree, Access: authority.WriteAccess}}, Capabilities: []authority.Capability{authority.List, authority.Read, authority.Write}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: approval.ExpiresAt}}, clock{}.Now())
	if err != nil {
		t.Fatal(err)
	}
	participant, err := authority.Create(*grant, authority.ParticipantAdmission{ParticipantID: b.ParticipantID, Role: authority.Main, MutationOwnership: authority.TaskOwnership})
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := execution.New(access{*participant, approval}, live{taskBinding(b)}, clock{}, execution.Ceiling{Participant: *participant, Approval: approval})
	if err != nil {
		t.Fatal(err)
	}
	return Route{Issuer: issuer, Clock: clock{}, Failure: func(err error) error { return errors.New("boundary: " + err.Error()) },
		Contract: func(ctx context.Context, expected peer.TaskBinding, kind authority.Capability) (*workspacect.Contract, error) {
			lease, err := admitLease(ctx, issuer, kind)
			if err != nil || lease.Binding() != expected {
				return nil, errors.New("refused selection")
			}
			service, err := workspacesvc.NewForExecution(lease, files{}, clock{})
			if err != nil {
				return nil, err
			}
			return workspacect.New(service), nil
		}}
}

func TestRouteReadsUnderTheTurnsOwnLease(t *testing.T) {
	r := route(t)
	out, err := r.Read(context.Background(), relayed(), "note.md")
	if err != nil {
		t.Fatal(err)
	}
	want := capability.RelayContent{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", Generation: 2, CallID: "call", WorkspaceID: "work", RelativePath: "note.md", Text: "test", Bytes: 4, SHA256: strings.Repeat("a", 64)}
	if *out != want {
		t.Fatal(*out)
	}
	other := relayed()
	other.Binding.TurnID = "other"
	if out, err := r.Read(context.Background(), other, "note.md"); out != nil || err == nil || err.Error() != "refused selection" {
		t.Fatal(out, err)
	}
	if out, err := r.Read(context.Background(), relayed(), "../escape"); out != nil || err == nil {
		t.Fatal(out, err)
	}
}

func TestRouteSelectsOneAttemptThatExecutesOnce(t *testing.T) {
	r := route(t)
	ctx := context.Background()
	j, d := &journal{}, &disk{}
	owners := capability.RelayMutations{Repository: j, Native: d, Digester: digest{}}
	requested := NewMutation(mutationct.Write{RelativePath: "note.md", Content: "x"})
	selected, err := r.Select(ctx, relayed(), requested, owners)
	if err != nil || j.admits != 0 || d.calls != 0 {
		t.Fatal("selection had effects", err)
	}
	out, err := selected.Execute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if phase, publication := out.Published(); phase != "completed" || publication != "durable" || j.admits != 1 || j.saves != 1 || d.calls != 1 {
		t.Fatal(phase, publication)
	}
	if _, err = selected.Execute(ctx); err == nil || d.calls != 1 {
		t.Fatal("executed twice")
	}
	if _, err = selected.Read(ctx); err != nil || d.calls != 1 {
		t.Fatal("observation dispatched", err)
	}
}

func TestRouteSelectRefusesWithoutOwnersOrTheTurnsLease(t *testing.T) {
	ctx := context.Background()
	owners := capability.RelayMutations{Repository: &journal{}, Native: &disk{}, Digester: digest{}}
	requested := NewMutation(mutationct.Write{RelativePath: "note.md", Content: "x"})
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	refused := func(r Route, ctx context.Context, request capability.RelayInvocation, m capability.RelayMutation, o capability.RelayMutations, prefix string) {
		t.Helper()
		if out, err := r.Select(ctx, request, m, o); out != nil || err == nil || !strings.HasPrefix(err.Error(), prefix) {
			t.Fatal(out, err)
		}
	}
	unavailable := "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
	r := route(t)
	refused(r, ctx, relayed(), nil, owners, unavailable)
	refused(Route{}, ctx, relayed(), requested, owners, unavailable)
	refused(r, nil, relayed(), requested, owners, unavailable)
	refused(r, cancelled, relayed(), requested, owners, unavailable)
	for _, o := range []capability.RelayMutations{{Native: owners.Native, Digester: owners.Digester}, {Repository: owners.Repository, Digester: owners.Digester}, {Repository: owners.Repository, Native: owners.Native}} {
		refused(r, ctx, relayed(), requested, o, unavailable)
	}
	refused(r, ctx, relayed(), NewMutation(nil), owners, "COMPUTER_INVALID_REQUEST")
	other := relayed()
	other.Binding.TurnID = "other"
	refused(r, ctx, other, requested, owners, "AUTHORITY_TASK_MISMATCH")
	unversioned := relayed()
	unversioned.OperationID = strings.Repeat("o", 161)
	refused(r, ctx, unversioned, requested, owners, "COMPUTER_INVALID_REQUEST")
}

// admitLease is one Admit of kind; a lease beside a refusal stays visible.
func admitLease(ctx context.Context, s *execution.Service, kind authority.Capability) (*execution.Lease, error) {
	out, err := s.Admit(ctx, execution.AdmitQuery{Kind: kind})
	if out == nil {
		return nil, err
	}
	return out.Lease, err
}
