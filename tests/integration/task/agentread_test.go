package task_test

import (
	"context"
	"slices"
	"testing"
	"time"

	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerapprovalpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	taskapprovalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
	"github.com/legrch/farol/tests/support/memorygrants"
)

type currentTurn struct {
	binding authority.Binding
}

func (c currentTurn) WithCurrent(_ context.Context, inspect func(*authority.Binding) error) error {
	binding := c.binding
	return inspect(&binding)
}

type at time.Time

func (a at) Now() time.Time { return time.Time(a) }

// issued is Computer's own answer about the participant of a slot, at the given
// time, over an approval derived an hour before it ends.
func issued(t *testing.T, folder folderApproval, now time.Time, change func(*authority.Participant, *authority.Approval)) computerapprovalpeer.Server {
	t.Helper()
	derived := time.Now()
	participant, grant, err := approvedFor(folder, derived)
	if err != nil {
		t.Fatal(folder, err)
	}
	if change != nil {
		change(&participant, &grant)
	}
	stored := memorygrants.New()
	stored.PutParticipant(participant)
	stored.PutApproval(grant)
	turn := currentTurn{authority.Binding{
		Identity:      participant.Grant.Identity,
		ParticipantID: participant.ParticipantID,
		TurnID:        "turn",
	}}
	service, err := executioncap.New(stored, turn, at(now), connector.ExecutionCeiling{
		Participant: participant,
		Approval:    grant,
	})
	if err != nil {
		t.Fatal(folder, err)
	}
	return computerapprovalpeer.New(service)
}

type answered struct {
	covered bool
	err     error
}

// asked is what the peer answers a reader of stored work and one that would
// control it, for the approved folder or a repository below it.
func asked(t *testing.T, contract computerapprovalpeer.Server, root string, change func(*publication.AgentProject)) (reading, control answered) {
	t.Helper()
	q := publication.AgentProject{
		OwnerID:            "owner",
		Generation:         1,
		WorkspaceID:        "work",
		Root:               root,
		GitCommonDirectory: root + "/.git",
		Sandbox:            "workspace-write",
	}
	if change != nil {
		change(&q)
	}
	project := taskapprovalpeer.New(contract).AdmitProject
	control.covered, control.err = project(context.Background(), q)
	q.Stored, q.Sandbox = true, ""
	reading.covered, reading.err = project(context.Background(), q)
	return reading, control
}

// What is stored may be read wherever its folder may be read, under any command
// mode and without history. Control is what it was.
func TestStoredWorkIsReadWhereItsFolderMayBeRead(t *testing.T) {
	refused := answered{err: domain.ErrAgentWorkspace}
	for _, commands := range []authority.Commands{authority.NoCommands, authority.VerificationCommands, authority.WorkspaceCommands, authority.FullCommands} {
		for _, history := range []bool{false, true} {
			for _, approved := range []authority.Access{authority.ReadAccess, authority.WriteAccess} {
				for _, root := range []string{"/work", "/work/repo"} {
					folder := folderApproval{
						root:     "/work",
						commands: commands,
						access:   approved,
						history:  history,
					}
					reading, control := asked(t, issued(t, folder, time.Now(), nil), root, nil)
					want := refused
					switch {
					case commands == authority.FullCommands:
						want = answered{covered: approved == authority.WriteAccess}
					case root == "/work" && (history || commands == authority.NoCommands):
						want = answered{}
					}
					if reading != (answered{}) || control != want {
						t.Error(folder, root, reading, control)
					}
				}
			}
		}
	}
}

func TestStoredWorkIsNotReadWithoutTheFolder(t *testing.T) {
	folder := folderApproval{
		root:     "/work",
		commands: authority.FullCommands,
		access:   authority.WriteAccess,
		history:  true,
	}
	for name, c := range map[string]struct {
		now    time.Duration
		change func(*authority.Participant, *authority.Approval)
		ask    func(*publication.AgentProject)
		want   error
	}{
		"stale generation": {ask: func(q *publication.AgentProject) { q.Generation = 2 }, want: domain.ErrUnavailable},
		"another owner":    {ask: func(q *publication.AgentProject) { q.OwnerID = "other" }, want: domain.ErrUnavailable},
		"expired approval": {now: 2 * time.Hour, want: domain.ErrAgentWorkspace},
		"no read": {
			change: func(p *authority.Participant, a *authority.Approval) {
				write := func(c authority.Capability) bool { return c == authority.Read }
				p.Grant.Capabilities, a.Capabilities = slices.DeleteFunc(slices.Clone(p.Grant.Capabilities), write), slices.DeleteFunc(slices.Clone(a.Capabilities), write)
			},
			want: domain.ErrAgentWorkspace,
		},
		"excluded": {
			change: func(p *authority.Participant, _ *authority.Approval) {
				p.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/repo/private"}}
			},
			want: domain.ErrAgentWorkspace,
		},
		"another common directory": {
			ask:  func(q *publication.AgentProject) { q.GitCommonDirectory = "/other/.git" },
			want: domain.ErrIdentity,
		},
	} {
		root := "/work/repo"
		if name == "another common directory" {
			root = "/work"
		}
		reading, control := asked(t, issued(t, folder, time.Now().Add(c.now), c.change), root, c.ask)
		if reading != (answered{err: c.want}) || control != (answered{err: c.want}) {
			t.Error(name, reading, control)
		}
	}
}
