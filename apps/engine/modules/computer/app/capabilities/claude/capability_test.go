package claude

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const (
	computerID = "00000000-0000-4000-8000-000000000001"
	folderID   = "00000000-0000-4000-8000-000000000002"
)

var errPort = errors.New("PORT_FAILURE")

type approvalGate struct {
	calls int
	fail  bool
}

func (g *approvalGate) WithOwnerApproval(_ context.Context, inspect func(repoport.ApprovalStatus, *authority.Approval) error) error {
	g.calls++
	if g.fail {
		return errPort
	}
	return inspect(repoport.ApprovalStatus{}, nil)
}

func compose(store capabilityport.OwnerApprovals) *Capability {
	return New(Deps{
		Owner:   "owner",
		BuildID: strings.Repeat("c", 64),
		Store:   store,
		Pointer: &atomic.Pointer[Choices]{},
	})
}

func rawComputer() authority.Approval {
	return authority.Approval{
		OwnerID:      "owner",
		ComputerID:   computerID,
		Generation:   1,
		FilePolicy:   authority.RootScopedFiles,
		Commands:     authority.FullCommands,
		Network:      authority.ApprovedNetwork,
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Search, authority.Shell, authority.Write},
		ExpiresAt:    time.Now().Add(time.Hour).Truncate(time.Millisecond),
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: folderID,
			Root:        "/a",
			Access:      authority.WriteAccess,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
		}},
	}
}

// verified is a document with one checked folder.
func verified(t *testing.T) *document.Object {
	t.Helper()
	first, err := document.Default(computerID)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := document.Decode([]byte(`{"workspaceId":"` + folderID + `","root":"/a","label":"A","access":"read","excludedPaths":[],"rootIdentity":{"device":"1","inode":"2"},"accessCheck":{"buildId":"` + strings.Repeat("c", 64) +
		`","computerGeneration":1,"verifiedAt":"2026-10-04T09:00:00.000Z","rootIdentity":{"device":"1","inode":"2"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	checked, err := document.Decode([]byte(`{"profile":"readonly-computer/1","configRevision":1,"workspaceId":"` + folderID +
		`","runtimeGeneration":"r","buildId":"` + strings.Repeat("c", 64) + `","protocol":"p","verifiedAt":"2026-10-04T09:00:00.000Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	d, err := document.Parse(first.With("computer.workspaces", []any{folder}).
		With("setup.computer.configured", true).With("setup.computer.reachable", "reachable").
		With("setup.computer.verified", checked).With("computer.commands", "workspace").With("computer.filePolicy", "approved-roots-v1"))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func withClaude(t *testing.T, commands authority.Commands) *document.Object {
	t.Helper()
	d, err := settings.ChangeClaude(claude.Grant{
		Enabled:  true,
		Commands: commands,
		Folders: []claude.Folder{{
			WorkspaceID: folderID,
			Access:      authority.ReadAccess,
		}},
	})(verified(t))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func expectClaude(t *testing.T, c *Capability, want authority.Commands) {
	t.Helper()
	got := c.Project(rawComputer())
	if want == "" {
		if got != nil {
			t.Fatalf("unexpected approval %v", got)
		}
		return
	}
	if got == nil || got.Commands != want || got.Network != authority.NoNetwork {
		t.Fatalf("projected %v, want commands %q without network", got, want)
	}
}

func closed(changed <-chan struct{}) bool {
	select {
	case <-changed:
		return true
	default:
		return false
	}
}

func TestNewPublishesNothing(t *testing.T) {
	gate := &approvalGate{}
	c := compose(gate)
	expectClaude(t, c, "")
	if gate.calls != 0 {
		t.Fatal("composition read the Store", gate.calls)
	}
}
