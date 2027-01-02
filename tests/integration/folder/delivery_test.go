//go:build darwin || linux

package folder_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	deliverycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	digestclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/digest"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	lockclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/lock"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/computerfixture"
	"github.com/legrch/farol/tests/support/settingsfixture"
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
		Cases []struct {
			Name     string
			Document string
		}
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

// Recovery over the real owners: the settings file, the access store,
// the publication, the mutation journal and a saved pending document.
func TestTheComposedOwnerObservesASavedEditWithoutAnOutcome(t *testing.T) {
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
	file, err := settingsrepo.Open(config)
	must(t, err)
	saved := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		BuildID:   buildID,
		Documents: file,
		IDs:       fixtureIDs(func() string { return liveEdit }),
	}))
	_ = saved.Initialize(ctx, false)
	must(t, err)
	slots := deliverycap.Record(saved, settings.Scope{
		ProfileID: liveProfile,
		OwnerID:   "owner-desktop",
	})
	before, err := slots.LoadDelivery(ctx)
	must(t, err)
	computer, generation := before.Current.ComputerID, before.Current.Generation

	identity := func() authority.PublicationIdentity {
		return authority.PublicationIdentity{
			ProfileID:         liveProfile,
			BackendGeneration: "backend",
			OwnerID:           "owner-desktop",
			ComputerID:        computer,
		}
	}
	held, err := accessrepo.Create(state, accessrepo.Binding{
		ProfileID:  liveProfile,
		OwnerID:    "owner-desktop",
		ComputerID: computer,
	}, accessrepo.Clock{})
	must(t, err)
	t.Cleanup(func() { _ = held.Close() })
	claims, err := claimcap.New(claimcap.Deps{
		Gate:    new(sync.Mutex),
		Revoked: computerfixture.Revoked(func() bool { return false }),
	})
	must(t, err)
	c := func(operation string) error {
		err := claims.Claim(context.Background(), operation)
		return err
	}
	root, err := publicationcap.New(publicationcap.Deps{
		Effects:    &sync.Mutex{},
		Projection: &sync.RWMutex{},
		Fence:      &sync.Mutex{},
		State:      &sync.Mutex{},
		Claims: computerfixture.Builder(func(publicationcap.Gate, func() bool) (func(string) error, error) {
			return c, nil
		}),
		Store:    accessrepo.NewPublication(func() accessrepo.Held { return held }),
		Codec:    digestclient.Client{},
		Identity: computerfixture.Identity(identity),
		Clock:    computerfixture.Clock(func() clock.Clock { return accessrepo.Clock{} }),
		Timers:   systemclock.System{},
		IDs:      computerfixture.IDs(envelope.NewID),
		Native:   computerfixture.Native(func() bool { return true }),
	})
	must(t, err)

	var found syscall.Stat_t
	must(t, syscall.Stat(journal, &found))
	records, err := mutationrepo.New(ctx, mutationrepo.Root{
		Path:     journal,
		Device:   uint64(found.Dev),
		Inode:    found.Ino,
		OwnerUID: uint32(os.Geteuid()),
	})
	must(t, err)
	t.Cleanup(func() { _ = records.Close() })
	writer, err := filesystemclient.NewMutableWithFilePolicy(house, authority.LegacyProtectedFiles)
	must(t, err)
	mutations, err := container.WriteOwner(mutationcap.Deps{
		ID: mutationcap.RootOf(&struct {
			int
		}{}),
		Identity: computerfixture.Identity(identity),
		Renew: computerfixture.Refresh(func(ctx context.Context) error {
			return root.Refresh(ctx)
		}),
		Authority: root,
		Clock:     computerfixture.Clock(func() clock.Clock { return nil }),
		Fallback:  accessrepo.Clock{},
		Gate:      lockclient.Client{},
		Writes: capabilityport.MutationOwners{
			Repository: records,
			Native:     writer,
			Digester:   filesystemclient.Digester{},
		},
	}, computerfixture.Consume(c), claims)
	must(t, err)

	fence, err := root.Deactivate(ctx, "withdraw")
	must(t, err)
	must(t, syscall.Stat(work, &found))
	approval := authority.Approval{
		OwnerID:    "owner-desktop",
		ComputerID: computer,
		Generation: generation,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: liveWorkspace,
			Root:        work,
			Access:      authority.WriteAccess,
			RootIdentity: authority.RootIdentity{
				Device: fmt.Sprint(found.Dev),
				Inode:  fmt.Sprint(found.Ino),
			},
		}},
		Capabilities: []authority.Capability{authority.Read, authority.Write},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    time.UnixMilli(time.Now().Add(time.Hour).UnixMilli()),
	}
	_, err = root.Publish(ctx, capabilityport.DocumentPublishParams{
		Operation: "publish",
		Prepare: func(context.Context) (*publication.Prepared, error) {
			return &publication.Prepared{
				Approval:         approval,
				Fence:            fmt.Sprint(fence),
				SettingsRevision: fmt.Sprint(before.Revision),
				Renewable:        true,
			}, nil
		},
	})
	must(t, err)

	edits, err := mutations.Delivery(slots)
	must(t, err)

	pending := delivery.Pending{
		Backend:            delivery.Backend,
		OperationID:        liveEdit,
		ProfileID:          liveProfile,
		WorkspaceID:        liveWorkspace,
		RelativePath:       "note.md",
		ComputerGeneration: generation,
		BeforeSHA256:       strings.Repeat("a", 64),
		SubmittedAt:        "2026-10-04T00:00:00.123456789Z",
	}
	_, err = slots.SaveDelivery(ctx, delivery.Change{
		Expected: before,
		Next:     &pending,
	})
	must(t, err)
	offered, err := edits.Observe(ctx, pending)
	must(t, err)
	if offered.Phase != "outcome_unknown" || offered.Receipt.ID == "" {
		t.Fatalf("missing journal: %+v", offered)
	}
	if text, err := os.ReadFile(note); err != nil || string(text) != "an old line\n" {
		t.Fatal(string(text), err)
	}
	pended, err := slots.LoadDelivery(ctx)
	must(t, err)
	if pended.Pending == nil || pended.Pending.OperationID != liveEdit {
		t.Fatal("the edit is not recorded as undelivered", pended.Pending)
	}
	must(t, edits.Acknowledge(ctx, offered.Receipt))
	cleared, err := slots.LoadDelivery(ctx)
	must(t, err)
	if cleared.Pending != nil {
		t.Fatal("still pending", cleared.Pending)
	}
}
