//go:build darwin || linux

package folder_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	browsecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/browse"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	deliverysvc "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	publicationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	owner "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	publicationrules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	store "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

const (
	liveProfile   = "00000000-0000-4000-8000-0000000000dd"
	liveWorkspace = "00000000-0000-4000-8000-000000000001"
	liveEdit      = "00000000-0000-4000-8000-0000000000aa"
)

// document is the starting settings file of one case of the desktop rows.
func startingFile(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../fixtures/folder-cases.json")
	must(t, err)
	var table struct {
		Cases []struct{ Name, Document string }
	}
	must(t, json.Unmarshal(raw, &table))
	for _, one := range table.Cases {
		if one.Name == "document:"+name {
			return []byte(one.Document)
		}
	}
	t.Fatal("no document", name)
	return nil
}

func private(t *testing.T, path string) string {
	t.Helper()
	must(t, os.MkdirAll(path, 0o700))
	must(t, os.Chmod(path, 0o700))
	return path
}

// The composed edit over the real owners: the settings file, the access store,
// the publication, the mutation journal and the native writer.
func TestTheComposedEditIsDeliveredOverTheRealOwners(t *testing.T) {
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	config := private(t, filepath.Join(base, "config"))
	state := private(t, filepath.Join(base, "access"))
	journal := private(t, filepath.Join(base, "journal"))
	private(t, filepath.Join(journal, "mutations"))
	house := private(t, filepath.Join(base, "home"))
	work := private(t, filepath.Join(house, "work"))
	note := filepath.Join(work, "note.md")
	must(t, os.WriteFile(note, []byte("an old line\n"), 0o600))

	must(t, os.WriteFile(filepath.Join(config, "config.json"), startingFile(t, "ready"), 0o600))
	file, err := store.Open(config)
	must(t, err)
	saved := owner.New(owner.Dependencies{Documents: file, NewID: func() string { return liveEdit }})
	_, err = saved.Initialize(ctx, owner.InitializeCommand{})
	must(t, err)
	slots := owner.Deliveries{Settings: saved, Scope: settings.Scope{ProfileID: liveProfile, OwnerID: "owner-desktop"}}
	before, err := slots.Load(ctx)
	must(t, err)
	computer, generation := before.Current.ComputerID, before.Current.Generation

	identity := func() authority.PublicationIdentity {
		return authority.PublicationIdentity{ProfileID: liveProfile, BackendGeneration: "backend", OwnerID: "owner-desktop", ComputerID: computer}
	}
	held, err := accessrepo.Create(state, accessrepo.Binding{ProfileID: liveProfile, OwnerID: "owner-desktop", ComputerID: computer}, accessrepo.Clock{})
	must(t, err)
	t.Cleanup(func() { _ = held.Close() })
	claims, err := claimcap.New(claimcap.Dependencies{Gate: new(sync.Mutex), Revoked: func() bool { return false }, Valid: envelope.ValidID,
		Unavailable: workspacedomain.Unavailable})
	must(t, err)
	claim := func(operation string) error {
		_, err := claims.Claim(context.Background(), claimcap.ClaimCommand{OperationID: operation})
		return err
	}
	root, err := publicationsvc.New(publicationsvc.Dependencies{Effects: &sync.Mutex{}, Projection: &sync.RWMutex{}, Fence: &sync.Mutex{},
		State: &sync.Mutex{},
		Claims: func(publicationsvc.Gate, func() bool) (publicationsvc.Claims, error) {
			return publicationsvc.ClaimFunc(claim), nil
		},
		Store: accessrepo.NewPublication(func() accessrepo.Held { return held }), Codec: connectorinfra.Digest{},
		Identity: identity, Clock: func() port.Clock { return accessrepo.Clock{} }, Timers: systemclock.System{}, NewID: envelope.NewID,
		Unavailable: workspacedomain.Unavailable, PublicationUnknown: publicationrules.Unknown})
	must(t, err)

	var found syscall.Stat_t
	must(t, syscall.Stat(journal, &found))
	records, err := mutationrepo.New(ctx, mutationrepo.Root{Path: journal, Device: uint64(found.Dev), Inode: found.Ino, OwnerUID: uint32(os.Geteuid())})
	must(t, err)
	t.Cleanup(func() { _ = records.Close() })
	native := filesystem.New(house)
	writer, err := filesystem.NewMutableWithFilePolicy(house, authority.LegacyProtectedFiles)
	must(t, err)
	source := publicationsvc.Source{Root: root, Native: native}
	mutations, err := container.WriteOwner(mutationsvc.Root{ID: mutationsvc.RootOf(&struct{ int }{}), Identity: identity,
		Renew: func(ctx context.Context) error {
			_, err := root.Refresh(ctx, publicationsvc.RefreshCommand{Attached: true})
			return err
		},
		Authority: source.Approval, Clock: func() port.Clock { return nil }, Fallback: accessrepo.Clock{},
		Writes: capability.MutationOwners{Repository: records, Native: writer, Digester: filesystem.Digester{}}}, claim, claims)
	must(t, err)

	withdrawn, err := root.Deactivate(ctx, publicationsvc.DeactivateCommand{OperationID: "withdraw"})
	must(t, err)
	must(t, syscall.Stat(work, &found))
	approval := authority.Approval{OwnerID: "owner-desktop", ComputerID: computer, Generation: generation,
		Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: liveWorkspace, Root: work, Access: authority.WriteAccess,
			RootIdentity: authority.RootIdentity{Device: fmt.Sprint(found.Dev), Inode: fmt.Sprint(found.Ino)}}},
		Capabilities: []authority.Capability{authority.Read, authority.Write}, Network: authority.NoNetwork, Commands: authority.NoCommands,
		ExpiresAt: time.UnixMilli(time.Now().Add(time.Hour).UnixMilli())}
	_, err = (publicationsvc.Publisher{Root: root, Prepare: func(context.Context) (*publicationrules.Prepared, error) {
		return &publicationrules.Prepared{Approval: approval, Fence: fmt.Sprint(withdrawn.Fence),
			ExpectedRevision: fmt.Sprint(withdrawn.StoreRevision), SettingsRevision: fmt.Sprint(before.Revision), Renewable: true}, nil
	}}).Publish(ctx, publicationsvc.PublishCommand{OperationID: "publish"})
	must(t, err)

	published := publicationsvc.Folders{Root: root}
	edits, err := deliverysvc.NewFolders(mutations, slots, published)
	must(t, err)

	browser := browsecap.New(browsecap.Dependencies{Publication: published, Native: func() computerstore.Folders { return native },
		Clock: func() port.Clock { return accessrepo.Clock{} }})
	content, err := browser.Snapshot(ctx,
		capability.FolderScope{Generation: generation, WorkspaceID: liveWorkspace, RelativePath: "note.md"})
	must(t, err)
	offered, err := edits.Apply(ctx, capability.FolderEdit{OperationID: liveEdit, Generation: generation, WorkspaceID: liveWorkspace,
		RelativePath: "note.md", BeforeSHA256: content.SHA256, OldText: "old", NewText: "new"})
	must(t, err)
	if offered.Phase != "completed" || offered.Retention != "durable" || offered.Written == nil || offered.Written.Replacements != 1 {
		t.Fatalf("%+v", offered)
	}
	if text, err := os.ReadFile(note); err != nil || string(text) != "an new line\n" {
		t.Fatal(string(text), err)
	}
	pended, err := slots.Load(ctx)
	must(t, err)
	if pended.Pending == nil || pended.Pending.OperationID != liveEdit {
		t.Fatal("the edit is not recorded as undelivered", pended.Pending)
	}
	must(t, edits.Acknowledge(ctx, offered.Receipt))
	cleared, err := slots.Load(ctx)
	must(t, err)
	if cleared.Pending != nil {
		t.Fatal("still pending", cleared.Pending)
	}
}
