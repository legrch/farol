package access

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
)

func TestNativeEmptyCatalogueFinalGateCannotBeSkipped(t *testing.T) {
	for _, test := range []struct {
		name   string
		code   string
		change func(*testing.T, stateFixture, *leaseTasks)
	}{
		{"none", "", func(_ *testing.T, _ stateFixture, _ *leaseTasks) {}},
		{"deadline", "AUTHORITY_EXPIRED", func(_ *testing.T, f stateFixture, _ *leaseTasks) { f.clock.ms.Add(15000) }},
		{"revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", func(t *testing.T, f stateFixture, _ *leaseTasks) {
			if err := f.store.RevokeParticipant(context.Background(), "main"); err != nil {
				t.Fatal(err)
			}
		}},
		{"turn", "AUTHORITY_TASK_MISMATCH", func(_ *testing.T, _ stateFixture, o *leaseTasks) {
			o.change(func(b *authority.Binding) { b.TurnID = "other" })
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := fixtureState(t)
			f.admission.Workspaces[0].Mode = authority.Exact
			f.admission.Workspaces[0].Paths = []string{filepath.Join(f.workspace, "README.md")}
			f.admission.Capabilities = []authority.Capability{authority.Read}
			approve(t, f)
			p := admit(t, f)
			tasks := &leaseTasks{binding: &authority.Binding{
				Identity:      f.admission.Identity,
				ParticipantID: p.ParticipantID,
				TurnID:        "trusted-turn",
			}}
			l := admittedLease(t, issuerLeases(t, f.store, f, connector.ExecutionCeiling{
				Participant: *p,
				Approval:    f.approval,
			}, tasks), authority.Read)
			observed := &observedLease{
				ExecutionAccessRepository: l,
				hook: func(calls int) {
					if calls == 2 {
						test.change(t, f, tasks)
					}
				},
			}
			n := &discoveryNative{Workspace: filesystemclient.New(f.home)}
			out, err := leasedWorkspace(t, f, observed, n).ListWorkspaces(context.Background(), workspacesvc.ListWorkspacesQuery{})
			if len(n.reads) != 0 || len(n.inspections) != 0 || observed.calls != 2 {
				t.Fatal("empty catalogue used IO or skipped final gate")
			}
			if test.code == "" {
				if err != nil || out == nil || out.Workspaces == nil || len(out.Workspaces) != 0 {
					t.Fatal("explicit empty result lost")
				}
			} else {
				if out != nil {
					t.Fatal("stale empty collection published")
				}
				expectContextFailure(t, err, test.code)
			}
		})
	}
}

// At the write bound, this build's own writes stay readable by 0.5.24, and the
// 257th participant is refused before publication while all 256 may be in use.
// A revoked one is removed to make room, and keeps answering as it did.
func TestNativeStoreRefusesThe257thParticipant(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	fill(t, f)
	ctx, store := context.Background(), f.store
	if err := predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused this build's write", err)
	}
	written, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Admit(ctx, repoport.AdmitParticipantParams{
		Revision:    status(t, store).Revision,
		Admission:   f.admission,
		Participant: f.participant,
	})
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if after, err := os.ReadFile(filepath.Join(f.root, stateName)); err != nil || !bytes.Equal(after, written) {
		t.Fatal("257th participant written", err)
	}

	if err = store.RevokeParticipant(ctx, "participant-1"); err != nil {
		t.Fatal("write at the bound", err)
	}
	if _, err = store.Admit(ctx, repoport.AdmitParticipantParams{
		Revision:    status(t, store).Revision,
		Admission:   f.admission,
		Participant: f.participant,
	}); err != nil {
		t.Fatal("refused while a revoked member holds the place", err)
	}
	if _, saved := store.current.Participants["participant-1"]; saved || len(store.current.Participants) != document.MaxParticipants {
		t.Fatal("the revoked member stayed", len(store.current.Participants))
	}
	if snapshot(t, store, "participant-1").Participant != nil {
		t.Fatal("a removed member reads as live")
	}
	admission, member := f.admission, f.participant
	admission.AuthorityID, member.ParticipantID = "authority-1", "participant-1"
	_, err = store.Admit(ctx, repoport.AdmitParticipantParams{
		Revision:    status(t, store).Revision,
		Admission:   admission,
		Participant: member,
	})
	failCode(t, err, "AUTHORITY_TASK_MISMATCH")
	before := status(t, store).Revision
	if err = store.RevokeParticipant(ctx, "participant-1"); err != nil || status(t, store).Revision != before+1 {
		t.Fatal("a removed member is not revoked as it was", err)
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}

func TestLineageRevocationPersistsWithoutResurrection(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	admit(t, f)
	child := authority.Delegation{
		ParticipantAdmission: authority.ParticipantAdmission{
			ParticipantID:     "child",
			Role:              authority.Critic,
			MutationOwnership: authority.NoOwnership,
		},
		Narrowing: &authority.Narrowing{
			Workspaces: []authority.Scope{{
				WorkspaceID: "work",
				Root:        f.workspace,
				Mode:        authority.Exact,
				Paths:       []string{f.workspace + "/README.md"},
				Access:      authority.ReadAccess,
			}},
			Capabilities: []authority.Capability{authority.Read},
			Network:      authority.NoNetwork,
			Commands:     authority.NoCommands,
		},
	}
	p, err := seedChild(context.Background(), f.store, "main", child)
	if err != nil || p.ParentParticipantID != "main" {
		t.Fatalf("delegate: %v", err)
	}
	if err = f.store.RevokeParticipant(context.Background(), "main"); err != nil {
		t.Fatal(err)
	}
	s := restored(t, f)
	for _, id := range []string{"main", "child"} {
		if v := snapshot(t, s, id); v.Participant != nil {
			t.Fatal("revoked lineage restored as active")
		}
	}
	_, err = s.Admit(context.Background(), repoport.AdmitParticipantParams{
		Revision:    4,
		Admission:   f.admission,
		Participant: f.participant,
	})
	failCode(t, err, "AUTHORITY_TASK_MISMATCH")
}
