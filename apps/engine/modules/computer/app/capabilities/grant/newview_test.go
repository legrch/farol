package grant

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
)

type projection func(authority.Approval) *authority.Approval

func (f projection) Project(a authority.Approval) *authority.Approval { return f(a) }

func newView(t *testing.T, store repoport.Participants, project capabilityport.ApprovalProjection) *View {
	t.Helper()
	v, err := NewView(ViewDeps{
		Store:      store,
		Projection: project,
	})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestViewRequiresBothDependencies(t *testing.T) {
	for name, deps := range map[string]ViewDeps{
		"store":      {Projection: projection(func(a authority.Approval) *authority.Approval { return &a })},
		"projection": {Store: approvedStore()},
	} {
		v, err := NewView(deps)
		if v != nil {
			t.Fatal(name, "missing dependency accepted")
		}
		requireUnavailable(t, name, err)
	}
}

// The Store uses a disposable directory. Folder identity and sandbox evidence
// are fixtures. No connector process runs.
const chosenFolder = "11111111-1111-4111-8111-111111111111"

type choices struct {
	grant claude.Grant
}

func (c *choices) Project(a authority.Approval) *authority.Approval {
	out, ok := claude.Approve(c.grant, a, map[string]bool{chosenFolder: true})
	if !ok {
		return nil
	}
	return &out
}

func fullStore(t *testing.T) (accessrepo.Publication, *View, *choices, capabilityport.ConnectorLaunch) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	in := launch()
	in.Host.Client = identity.ClaudeLocal
	binding := accessrepo.Binding{
		ProfileID:  in.Host.ProfileID,
		OwnerID:    in.Approval.OwnerID,
		ComputerID: in.Approval.ComputerID,
	}
	store, err := accessrepo.Create(root, binding, fixedClock{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	raw := in.Approval
	raw.Workspaces[0].WorkspaceID = chosenFolder
	raw.Workspaces[0].Access = authority.WriteAccess
	raw.FilePolicy = authority.RootScopedFiles
	raw.Commands, raw.Network = authority.FullCommands, authority.ApprovedNetwork
	raw.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Search, authority.Shell, authority.Write}
	if err := store.UpdateApproval(t.Context(), repoport.ApprovalParams{Approval: raw}); err != nil {
		t.Fatal(err)
	}
	c := &choices{grant: claude.Grant{
		Generation: 1,
		Enabled:    true,
		Commands:   authority.WorkspaceCommands,
		Folders:    []claude.Folder{{WorkspaceID: chosenFolder, Access: authority.ReadAccess}},
	}}
	narrow := c.Project(raw)
	if narrow == nil || narrow.Commands != authority.WorkspaceCommands {
		t.Fatal("expected sandboxed commands")
	}
	in.Approval = *narrow
	in.Admission.FilePolicy = narrow.FilePolicy
	in.Admission.Workspaces[0].WorkspaceID = chosenFolder
	in.Admission.Commands = narrow.Commands
	in.Admission.Capabilities = narrow.Capabilities
	pub := accessrepo.NewPublication(func() accessrepo.Held { return store })
	return pub, newView(t, pub, c), c, in
}

func snapshotOf(t *testing.T, store repoport.Participants, id string) authority.Snapshot {
	t.Helper()
	var got authority.Snapshot
	err := store.WithSnapshot(t.Context(), repoport.WithSnapshotParams{
		ParticipantID: id,
		Inspect: func(s authority.Snapshot) error {
			got = s
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestViewAdmissionUnderFullMatchesTheNarrowParticipant(t *testing.T) {
	raw, v, _, in := fullStore(t)
	status, err := v.ReadApprovalStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := participantOf(in.Approval, in.Admission, in.Participant)
	got, err := v.AdmitParticipant(t.Context(), repoport.AdmitParticipantParams{
		Revision:    status.Revision,
		Admission:   in.Admission,
		Participant: in.Participant,
	})
	if err != nil || !reflect.DeepEqual(got, &want) {
		t.Fatalf("admission = %+v, %v, want %+v", got, err, want)
	}
	s := snapshotOf(t, raw, want.ParticipantID)
	if !reflect.DeepEqual(s.Participant, &want) || s.Approval == nil || s.Approval.Commands != authority.FullCommands {
		t.Fatal("stored participant or owner approval changed", s)
	}
	if got := snapshotOf(t, v, want.ParticipantID); !reflect.DeepEqual(got.Approval, &in.Approval) {
		t.Fatal("missing narrow approval", got.Approval)
	}
}

func TestViewAdmissionCannotExceedTheStoreApproval(t *testing.T) {
	raw, v, _, in := fullStore(t)
	before, err := raw.ReadApprovalStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	in.Admission.Workspaces[0].Root = "/outside"
	p, err := v.AdmitParticipant(t.Context(), repoport.AdmitParticipantParams{
		Revision:    before.Revision,
		Admission:   in.Admission,
		Participant: in.Participant,
	})
	if p != nil || failureCode(err) != "AUTHORITY_INFLATION_DENIED" {
		t.Fatal("expected the Store to refuse the wider scope", p, err)
	}
	if after, err := raw.ReadApprovalStatus(t.Context()); err != nil || after != before {
		t.Fatal("refusal changed the Store", after, err)
	}
}

func connectorOverView(t *testing.T, v *View) *Capability {
	t.Helper()
	c, err := New(Deps{
		Store:     v,
		ProfileID: "profile",
		Clock:     fixedClock{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestViewPublicationKeepsTheParticipantWhenParentExclusionsComeFirst(t *testing.T) {
	for _, order := range []string{"parent first", "child first"} {
		t.Run(order, func(t *testing.T) {
			store, view, choice, in := fullStore(t)
			status, err := store.ReadApprovalStatus(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			owner := in.Approval.Clone()
			owner.Generation++
			parent := authority.ApprovedWorkspace{
				WorkspaceID: "22222222-2222-4222-8222-222222222222",
				Root:        "/parent",
				Access:      authority.ReadAccess,
				RootIdentity: authority.RootIdentity{
					Device: "1",
					Inode:  "3",
				},
			}
			child := owner.Workspaces[0]
			child.Root = "/parent/work"
			owner.Workspaces = []authority.ApprovedWorkspace{parent, child}
			owner.ExcludedPaths = []authority.Exclusion{
				{
					WorkspaceID:       parent.WorkspaceID,
					Path:              child.Root + "/private",
					RestrictionSource: authority.ComputerApprovalSource,
				},
				{WorkspaceID: child.WorkspaceID, Path: child.Root + "/hidden", RestrictionSource: authority.ComputerApprovalSource},
			}
			if order == "child first" {
				owner.Workspaces[0], owner.Workspaces[1] = child, parent
				owner.ExcludedPaths[0], owner.ExcludedPaths[1] = owner.ExcludedPaths[1], owner.ExcludedPaths[0]
			}
			if err := store.UpdateApproval(t.Context(), repoport.ApprovalParams{
				Revision: status.Revision,
				Approval: owner,
			}); err != nil {
				t.Fatal(err)
			}
			narrow := choice.Project(owner)
			if narrow == nil {
				t.Fatal("refused the child folder")
			}
			in.Approval = *narrow
			in.Admission.ComputerGeneration = owner.Generation
			in.Admission.Policy, in.Participant.MutationOwnership = connector.LaunchPolicy(*narrow, false, false)
			want := participantOf(*narrow, in.Admission, in.Participant)
			got, err := connectorOverView(t, view).PublishConnector(t.Context(), in)
			if err != nil || !got.OriginalPublished {
				t.Fatal("publication failed", err)
			}
			stored := snapshotOf(t, store, want.ParticipantID)
			if !reflect.DeepEqual(got.Participant, want) || !reflect.DeepEqual(stored.Participant, &want) {
				t.Fatalf("published %+v, stored %+v, want %+v", got.Participant, stored.Participant, want)
			}
		})
	}
}

func TestViewResumeRequiresTheSameProjection(t *testing.T) {
	_, v, c, in := fullStore(t)
	r := connectorOverView(t, v)
	p, err := r.PublishConnector(t.Context(), in)
	if err != nil || !p.OriginalPublished || !authority.SameApprovalPolicy(p.Approval, in.Approval) {
		t.Fatal("publish", p, err)
	}
	got, err := r.ResumeConnector(t.Context(), in)
	if err != nil || got.Revision != p.Revision || !reflect.DeepEqual(got.Participant, p.Participant) {
		t.Fatal("resume", got, err)
	}
	c.grant.Commands = authority.NoCommands
	got, err = r.ResumeConnector(t.Context(), in)
	requireUnavailable(t, "narrower commands", err)
	if got.Participant.ParticipantID != "" {
		t.Fatal("resumed under the earlier approval")
	}
}

func TestViewWithdrawalWhileProjectionRefuses(t *testing.T) {
	raw, v, c, in := fullStore(t)
	r := connectorOverView(t, v)
	p, err := r.PublishConnector(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	c.grant.Enabled = false
	id := in.Participant.ParticipantID
	s := snapshotOf(t, v, id)
	if s.Approval != nil || !reflect.DeepEqual(s.Participant, &p.Participant) {
		t.Fatal("refusal hid the participant or exposed the approval", s)
	}
	if err := r.WithdrawConnector(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if snapshotOf(t, v, id).Participant != nil || snapshotOf(t, raw, id).Participant != nil {
		t.Fatal("withdrawal left a live participant")
	}
	status, err := v.ReadApprovalStatus(t.Context())
	if err != nil || !status.ApprovalPresent || status.Revision != p.Revision+1 {
		t.Fatal("withdrawal status", status, err)
	}
}

func TestViewAbsentApprovalSkipsProjection(t *testing.T) {
	s := publishedStore()
	s.approval = nil
	v := newView(t, s, projection(func(a authority.Approval) *authority.Approval {
		t.Fatal("projected a missing approval")
		return &a
	}))
	want, err := s.ReadApprovalStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	err = v.WithOwnerApproval(t.Context(), func(status repoport.ApprovalStatus, a *authority.Approval) error {
		if status != want || a != nil {
			t.Fatal("missing approval", status, a)
		}
		return unavailable()
	})
	requireUnavailable(t, "callback", err)
	got := snapshotOf(t, v, s.live.ParticipantID)
	if got.Approval != nil || !reflect.DeepEqual(got.Participant, s.live) {
		t.Fatal("lost participant without approval", got)
	}
}

func TestViewProjectsOncePerReadAndIsolatesCallbackCopies(t *testing.T) {
	s := publishedStore()
	original, participant := s.approval.Clone(), s.live.Clone()
	status, err := s.ReadApprovalStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	answer := original.Clone()
	answer.Capabilities[0] = authority.Read
	calls := 0
	v := newView(t, s, projection(func(a authority.Approval) *authority.Approval {
		calls++
		if !reflect.DeepEqual(a, original) {
			t.Fatal("projection received a previous answer")
		}
		if calls > 1 {
			return nil
		}
		return &answer
	}))
	first := snapshotOf(t, v, participant.ParticipantID)
	if calls != 1 || !reflect.DeepEqual(first.Approval, &answer) || !reflect.DeepEqual(first.Participant, &participant) {
		t.Fatal("first snapshot", calls, first)
	}
	first.Approval.Workspaces[0].Root = "/changed"
	first.Participant.Grant.Workspaces[0].Root = "/changed"
	if answer.Workspaces[0].Root != "/work" || !reflect.DeepEqual(s.live, &participant) {
		t.Fatal("callback changed the projection or stored participant")
	}
	err = v.WithOwnerApproval(t.Context(), func(got repoport.ApprovalStatus, a *authority.Approval) error {
		if calls != 2 || got != status || a != nil {
			t.Fatal("refusal changed status or exposed approval", calls, got, a)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	last := snapshotOf(t, v, participant.ParticipantID)
	if calls != 3 || last.Approval != nil || !reflect.DeepEqual(last.Participant, &participant) {
		t.Fatal("refused snapshot", calls, last)
	}
}

func TestViewOwnerCallbackCannotChangeTheStore(t *testing.T) {
	s := approvedStore()
	want := s.approval.Clone()
	v := newView(t, s, projection(func(a authority.Approval) *authority.Approval {
		a.Workspaces[0].Access = authority.WriteAccess
		return &a
	}))
	err := v.WithOwnerApproval(t.Context(), func(_ repoport.ApprovalStatus, a *authority.Approval) error {
		if a == nil || a.Workspaces[0].Access != authority.WriteAccess {
			t.Fatal("missing projected approval")
		}
		a.Capabilities[0] = authority.Write
		return nil
	})
	if err != nil || !reflect.DeepEqual(*s.approval, want) {
		t.Fatal("changed the owner's approval", err)
	}
}

func TestViewForwardsOriginalStopWithoutReadingApproval(t *testing.T) {
	s := publishedStore()
	s.stopErr = unavailable()
	v := newView(t, s, projection(func(a authority.Approval) *authority.Approval {
		t.Fatal("projection during Stop")
		return nil
	}))
	err := connectorOverView(t, v).WithdrawConnectorForStop(t.Context(), capabilityport.WithdrawConnectorForStopParams{
		ParentID:      "parent",
		ParticipantID: "main",
	})
	if err != s.stopErr || !reflect.DeepEqual(s.calls, []string{"stop parent main"}) {
		t.Fatal("changed Stop withdrawal", s.calls, err)
	}
}
