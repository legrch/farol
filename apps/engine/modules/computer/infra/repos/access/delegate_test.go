package access

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Making room keeps what this holder works with: what it admitted, and the
// earlier participant it delegated from or answered for again.
func TestNativeStoreMakingRoomKeepsWhatTheHolderWorksWith(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	fill(t, f)
	reopen(t, &f)
	ctx, store := context.Background(), f.store
	admission, member := f.admission, f.participant
	admission.AuthorityID, member.ParticipantID = "authority-7", "participant-7"
	if _, err := store.Admit(ctx, repo.ParticipantParams{Revision: status(t, store).Revision, Admission: admission, Participant: member}); err != nil {
		t.Fatal("an identical admission is observed", err)
	}
	// This one passes the bound: the earlier holder's participants go.
	child := authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{ParticipantID: "child", Role: authority.Agent, MutationOwnership: authority.NoOwnership}}
	if _, err := store.Delegate(ctx, status(t, store).Revision, "participant-3", child); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"participant-3", "participant-7", "child"} {
		if snapshot(t, store, id).Participant == nil {
			t.Fatal("removed a participant in use:", id)
		}
	}
	if len(store.current.Participants) != 3 {
		t.Fatal("participants left", len(store.current.Participants))
	}
	reopen(t, &f)
	if snapshot(t, f.store, "child").Participant == nil {
		t.Fatal("the saved lineage does not open")
	}
}

func TestDelegationAndParticipantRevocationPersistWithoutResurrection(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	admit(t, f)
	child := authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{ParticipantID: "child", Role: authority.Critic, MutationOwnership: authority.NoOwnership}, Narrowing: &authority.Narrowing{Workspaces: []authority.Scope{{WorkspaceID: "work", Root: f.workspace, Mode: authority.Exact, Paths: []string{f.workspace + "/README.md"}, Access: authority.ReadAccess}}, Capabilities: []authority.Capability{authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands}}
	p, err := f.store.Delegate(context.Background(), 2, "main", child)
	if err != nil || p.ParentParticipantID != "main" {
		t.Fatalf("delegate: %v", err)
	}
	child.ParticipantID = "inflated"
	child.Narrowing.Capabilities = []authority.Capability{authority.Write}
	_, err = f.store.Delegate(context.Background(), 3, "main", child)
	failCode(t, err, "AUTHORITY_INFLATION_DENIED")
	if err = f.store.RevokeParticipant(context.Background(), repo.RevokeParticipantParams{Revision: 3, ParticipantID: "main"}); err != nil {
		t.Fatal(err)
	}
	s := restored(t, f)
	for _, id := range []string{"main", "child"} {
		if v := snapshot(t, s, id); v.Participant != nil {
			t.Fatal("revoked lineage restored as active")
		}
	}
	_, err = s.Admit(context.Background(), repo.ParticipantParams{Revision: 4, Admission: f.admission, Participant: f.participant})
	failCode(t, err, "AUTHORITY_TASK_MISMATCH")
	_, err = s.Delegate(context.Background(), 4, "main", child)
	failCode(t, err, "COMPUTER_PARTICIPANT_NOT_FOUND")
}

func TestRestoreRejectsInflatedOrBrokenDelegation(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	admit(t, f)
	_, err := f.store.Delegate(context.Background(), 2, "main", authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{ParticipantID: "child", Role: authority.Critic, MutationOwnership: authority.NoOwnership}, Narrowing: &authority.Narrowing{Workspaces: []authority.Scope{{WorkspaceID: "work", Root: f.workspace, Mode: authority.Exact, Paths: []string{f.workspace + "/README.md"}, Access: authority.ReadAccess}}, Capabilities: []authority.Capability{authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands}})
	if err != nil {
		t.Fatal(err)
	}
	f.store.Close()
	for _, kind := range []string{"scope", "capability", "expiry", "generation", "missing-parent", "cycle", "revoked-parent", "exclusion"} {
		t.Run(kind, func(t *testing.T) {
			n := f.store.current
			n.Participants = map[string]retainedParticipant{}
			for id, v := range f.store.current.Participants {
				n.Participants[id] = retainedParticipant{Value: participant(v.Value), Revoked: v.Revoked}
			}
			child := n.Participants["child"]
			switch kind {
			case "scope":
				child.Value.Grant.Workspaces[0].Root = f.home
				child.Value.Grant.Workspaces[0].Paths = []string{f.home + "/README.md"}
			case "capability":
				child.Value.Grant.Capabilities = append(child.Value.Grant.Capabilities, authority.Shell)
			case "expiry":
				child.Value.Grant.ExpiresAt = child.Value.Grant.ExpiresAt.Add(time.Hour)
			case "generation":
				child.Value.Grant.ComputerGeneration++
			case "missing-parent":
				child.Value.ParentParticipantID = "absent"
			case "cycle":
				parent := n.Participants["main"]
				parent.Value.ParentParticipantID = "child"
				n.Participants["main"] = parent
			case "revoked-parent":
				parent := n.Participants["main"]
				parent.Revoked = true
				n.Participants["main"] = parent
			case "exclusion":
				parent := n.Participants["main"]
				parent.Value.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: f.workspace + "/README.md", RestrictionSource: authority.TaskGrantSource}}
				n.Participants["main"] = parent
			}
			n.Participants["child"] = child
			raw, err := encodeState(testBinding, n)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(f.root, stateName), raw, 0600); err != nil {
				t.Fatal(err)
			}
			s, err := Open(f.root, testBinding, f.clock)
			if s != nil {
				s.Close()
				t.Fatal("restore widened delegated authority")
			}
			failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
		})
	}
}
