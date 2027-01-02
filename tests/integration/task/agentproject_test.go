package task_test

import (
	"context"
	"slices"
	"testing"
	"time"

	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	computerapprovalpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	taskapprovalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
)

// agentAnswer names the common directory itself; what may be done in the folder
// is Computer's own decision for the approved folder of a case.
type agentAnswer struct {
	common   string
	commands authority.Commands
}

func (a agentAnswer) Agent(_ context.Context, q executioncap.AgentQuery) (*executioncap.AgentResult, error) {
	// Only full commands reach a repository below the approved folder.
	approved := q.Root
	if a.commands == authority.FullCommands {
		approved = "/work"
	}
	participant, grant, err := approvedFor(folderApproval{
		root:     approved,
		commands: a.commands,
		access:   authority.WriteAccess,
		history:  true,
	}, time.Now())
	if err != nil {
		return nil, err
	}
	return &executioncap.AgentResult{
		Generation:         1,
		GitCommonDirectory: a.common,
		Access:             authority.AgentWork(participant, grant, q.WorkspaceID, q.Root, time.Now()),
	}, nil
}

// folderApproval is one approved folder and what the owner lets be done in it.
type folderApproval struct {
	root     string
	commands authority.Commands
	access   authority.Access
	history  bool
}

// approvedFor derives the approval of a folder and the grant of its participant.
func approvedFor(f folderApproval, now time.Time) (authority.Participant, authority.Approval, error) {
	network := authority.NoNetwork
	if f.commands == authority.FullCommands {
		network = authority.ApprovedNetwork
	}
	a := authority.Approval{
		OwnerID:      "owner",
		ComputerID:   "computer",
		Generation:   1,
		Commands:     f.commands,
		Network:      network,
		ExpiresAt:    now.Add(time.Hour),
		Capabilities: []authority.Capability{authority.Read, authority.List, authority.Search, authority.Verify, authority.Write, authority.Shell},
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        f.root,
			Access:      f.access,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
			GitMetadata: &authority.GitMetadata{
				GitDirectory:    f.root + "/.git",
				CommonDirectory: f.root + "/.git",
			},
			GitHistoryApproved: f.history,
		}},
	}
	grant, err := authority.Derive(a, authority.Admission{
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 1,
		},
		AuthorityID:        "authority",
		ComputerID:         a.ComputerID,
		ComputerGeneration: a.Generation,
		Policy: authority.Policy{
			Workspaces: []authority.Scope{{
				WorkspaceID: "work",
				Root:        f.root,
				Mode:        authority.Subtree,
				Access:      f.access,
			}},
			Capabilities: slices.Clone(a.Capabilities),
			Commands:     a.Commands,
			Network:      a.Network,
			ExpiresAt:    now.Add(time.Hour),
		},
	}, now)
	if err != nil {
		return authority.Participant{}, a, err
	}
	participant, err := authority.Create(*grant, authority.ParticipantAdmission{
		ParticipantID:     "main",
		Role:              authority.Main,
		MutationOwnership: authority.TaskOwnership,
	})
	if err != nil {
		return authority.Participant{}, a, err
	}
	return *participant, a, nil
}

// An answer without a common directory, as for a repository below the approved
// folder, is admitted for reading under any commands and for control only with
// full ones. A named one has to be the proven one. Only full commands cover a
// sandbox.
func TestTaskControlsAnAgentAnswerWithoutCommonDirectoryOnlyWithFullCommands(t *testing.T) {
	const full, workspace = authority.FullCommands, authority.WorkspaceCommands
	for _, c := range []struct {
		answer   string
		asked    string
		commands authority.Commands
		covered  bool
		refused  bool
	}{
		{"/work/.git", "/work/.git", full, true, false},
		{"", "/work/repo/.git", full, true, false},
		{"/other/.git", "/work/repo/.git", full, false, true},
		{"", "", full, false, true},
		{"/work/.git", "/work/.git", workspace, false, false},
		{"", "/work/repo/.git", workspace, false, false},
		{"/other/.git", "/work/repo/.git", workspace, false, true},
	} {
		project := taskapprovalpeer.New(computerapprovalpeer.New(agentAnswer{c.answer, c.commands})).AdmitProject
		got, err := project(context.Background(), publication.AgentProject{
			OwnerID:            "owner",
			Generation:         1,
			WorkspaceID:        "work",
			Root:               "/work/repo",
			GitCommonDirectory: c.asked,
			Sandbox:            "read-only",
		})
		// A directory that is named and is another refuses that folder alone.
		refusal := domain.ErrUnavailable
		if c.answer != "" && c.answer != c.asked {
			refusal = domain.ErrIdentity
		}
		if got != c.covered || c.refused != (err != nil) || err != nil && err != refusal {
			t.Fatal(c, got, err)
		}
	}
}
