//go:build darwin

package computer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	"github.com/legrch/farol/tests/support/computerfixture"
	"github.com/legrch/farol/tests/support/files"
	"github.com/legrch/farol/tests/support/memorygrants"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

type clock struct {
	at time.Time
}

func (c clock) Now() time.Time { return c.at }

type revokeAfterRead struct {
	files.Unasked
	native *filesystemclient.Client
	revoke func()
}

func (w revokeAfterRead) Read(ctx context.Context, r clientport.ReadParams) (*clientport.ReadResult, error) {
	out, err := w.native.Read(ctx, r)
	w.revoke()
	return out, err
}
func (w revokeAfterRead) List(ctx context.Context, r clientport.ListParams) (*clientport.ListResult, error) {
	return w.native.List(ctx, r)
}

// admittedLease is the one admission of a fixture over its in-memory owner.
type admittedLease struct {
	*memorygrants.Grants
}

func (admittedLease) Binding() authority.Binding {
	return authority.Binding{
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 9007199254740993,
		},
		ParticipantID: "participant",
		TurnID:        "turn",
	}
}

type leasedReads interface {
	ReadFile(context.Context, workspacesvc.ReadFileQuery) (*workspacesvc.ReadFileResult, error)
	ListEntries(context.Context, workspacesvc.ListEntriesQuery) (*workspacesvc.ListEntriesResult, error)
}

func leased(t *testing.T, grants *memorygrants.Grants, native clientport.Workspace, at clock) leasedReads {
	t.Helper()
	route := &workspacefixture.Route{
		Files:  native,
		Access: admittedLease{grants},
	}
	service := workspacesvc.New(workspacesvc.Deps{
		Clock: at,
		Route: computerfixture.Route(route.Current),
	})
	return service
}

func admittedFixture(t *testing.T) (string, *memorygrants.Grants, clock, workspacesvc.ReadFileQuery) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	var stat unix.Stat_t
	if err := unix.Lstat(root, &stat); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 2, 20, 0, 0, 0, time.UTC)
	a := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 17,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "workspace",
			Root:        root,
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: strconv.FormatUint(uint64(stat.Dev), 10),
				Inode:  strconv.FormatUint(uint64(stat.Ino), 10),
			},
		}},
		Capabilities: []authority.Capability{authority.Read, authority.List},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    now.Add(time.Hour),
	}
	grant, err := authority.Derive(a, authority.Admission{
		AuthorityID: "authority",
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 9007199254740993,
		},
		ComputerID:         "computer",
		ComputerGeneration: 17,
		Policy: authority.Policy{
			Workspaces: []authority.Scope{{
				WorkspaceID: "workspace",
				Root:        root,
				Mode:        authority.Subtree,
				Access:      authority.ReadAccess,
			}},
			Capabilities: []authority.Capability{authority.Read, authority.List},
			Network:      authority.NoNetwork,
			Commands:     authority.NoCommands,
			ExpiresAt:    now.Add(time.Hour),
		},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	participant, err := authority.Create(*grant, authority.ParticipantAdmission{
		ParticipantID:     "participant",
		Role:              authority.Main,
		MutationOwnership: authority.NoOwnership,
	})
	if err != nil {
		t.Fatal(err)
	}
	request := workspacesvc.ReadFileQuery{
		WorkspaceID:  "workspace",
		RelativePath: "note.md",
	}
	store := memorygrants.New()
	store.PutParticipant(*participant)
	store.PutApproval(a)
	return root, store, clock{at: now}, request
}

func TestPublishedReadUsesNativeBytesAndPreservesLosslessCorrelation(t *testing.T) {
	root, grants, clock, request := admittedFixture(t)
	if err := os.WriteFile(filepath.Join(root, "note.md"), []byte("# Native 🌊"), 0600); err != nil {
		t.Fatal(err)
	}
	reads := leased(t, grants, filesystemclient.New(root+"-home"), clock)
	out, err := reads.ReadFile(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if out.Text != "# Native 🌊" || out.Bytes != 13 || len(out.SHA256) != 64 {
		t.Fatalf("wrong native result %+v", out)
	}
	request.Range = &workspace.Range{
		Offset: 0,
		Length: 4,
	}
	ranged, err := reads.ReadFile(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if ranged.SHA256 != "" || ranged.Page == nil || ranged.Page.NextOffset == nil || *ranged.Page.NextOffset != 4 {
		t.Fatalf("wrong window %+v", ranged)
	}
	listed, err := reads.ListEntries(context.Background(), workspacesvc.ListEntriesQuery{
		WorkspaceID:  request.WorkspaceID,
		RelativePath: ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Entries) != 1 || listed.Entries[0] != "note.md" {
		t.Fatalf("wrong native list %+v", listed)
	}
}
func TestNativeOutputCannotDiscloseAfterGrantRevocation(t *testing.T) {
	root, grants, clock, request := admittedFixture(t)
	if err := os.WriteFile(filepath.Join(root, "note.md"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	native := revokeAfterRead{
		native: filesystemclient.New(root + "-home"),
		revoke: func() { grants.RevokeParticipant("participant") },
	}
	out, err := leased(t, grants, native, clock).ReadFile(context.Background(), request)
	if out != nil {
		t.Fatal("revoked native result disclosed")
	}
	var failure *domain.WorkspaceFailure
	if !errors.As(workspace.Disclosed(err), &failure) || failure.Code != "COMPUTER_PARTICIPANT_NOT_FOUND" || failure.Retry != "never" {
		t.Fatalf("wrong revocation %v", err)
	}
}
