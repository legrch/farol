package root

import (
	"context"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// launch is one admissible participant publication.
func launch() capabilityport.ConnectorLaunch {
	approval := authority.Approval{
		OwnerID:      "owner",
		ComputerID:   "computer",
		Generation:   1,
		FilePolicy:   authority.RootScopedFiles,
		Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/w", Access: authority.ReadAccess}},
		Capabilities: []authority.Capability{authority.List, authority.Read},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    time.UnixMilli(1000).Add(time.Hour),
	}
	policy, ownership := connector.LaunchPolicy(approval, false, false)
	return capabilityport.ConnectorLaunch{
		Approval:        approval,
		TurnCorrelation: "turn",
		Host: connector.Host{
			Client:              identity.ChatGPT,
			ProfileID:           "profile",
			BackendGeneration:   "backend",
			BuildID:             "build",
			RuntimeID:           "runtime",
			ConnectorGeneration: 1,
			LaunchDigest:        "digest",
		},
		Admission: authority.Admission{
			Identity: authority.Identity{
				OwnerID:   "owner",
				SessionID: "session",
				TaskID:    "task",
				TaskEpoch: 1,
			},
			AuthorityID:        "authority",
			ComputerID:         "computer",
			ComputerGeneration: 1,
			Policy:             policy,
		},
		Participant: authority.ParticipantAdmission{
			ParticipantID:     "participant",
			Role:              authority.Main,
			MutationOwnership: ownership,
		},
	}
}

func TestOwnerIsBuiltOverTheGuardOfTheSlot(t *testing.T) {
	f := newFixture(t)
	c := New(f.dependencies())
	parts := c.Guard(capabilityport.GuardParams{
		Host:        connector.Host{},
		Publication: identity.Publication{},
		Fence:       1,
	}).Attachment
	if owner, err := c.Owner(capabilityport.OwnerParams[*Parts[methods]]{
		Attachment: parts,
		Launch:     capabilityport.ConnectorLaunch{},
	}); owner != nil || err == nil || parts.Owner != nil {
		t.Fatal("a refused launch wrote an owner", owner, err, parts.Owner)
	}
	owner, err := c.Owner(capabilityport.OwnerParams[*Parts[methods]]{
		Attachment: parts,
		Launch:     launch(),
	})
	if err != nil || owner == nil || parts.Owner == nil || owner != any(parts.Owner) {
		t.Fatal("owner of the slot", err)
	}
	// The gates made: the guard's, the refused owner's and the owner's.
	guarded := f.gates[0]
	if err := owner.Publish(context.Background()); guarded.locked == 0 {
		t.Fatal("the owner did not ask the slot's guard", err)
	}
}
