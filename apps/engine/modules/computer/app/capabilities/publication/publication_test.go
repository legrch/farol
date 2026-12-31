package publication_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	browsecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	publicationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	publicationrules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	systemclock "github.com/legrch/farol/pkg/clock"
)

type digested struct{}

func (digested) ApprovalDigest(authority.Approval) (string, error) {
	return strings.Repeat("a", 64), nil
}

// publishing is one root's publication over a real access store and one folder
// on disk.
type publishing struct {
	*publicationsvc.Capability
	native    client.Folders
	access    *accessrepo.Store
	home      string
	operation int
}

func publisher(t *testing.T) *publishing {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state, home := filepath.Join(base, "state"), filepath.Join(base, "home")
	for _, directory := range []string{state, home, filepath.Join(home, "work")} {
		if err = os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(home, "work", "a.txt"), []byte("disposable\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := accessrepo.Create(state, accessrepo.Binding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}, accessrepo.Clock{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ids := 0
	root, err := publicationsvc.New(publicationsvc.Dependencies{Effects: &sync.Mutex{}, Projection: &sync.RWMutex{}, Fence: &sync.Mutex{},
		State: &sync.Mutex{},
		Claims: func(publicationsvc.Gate, func() bool) (func(string) error, error) {
			return func(string) error { return nil }, nil
		},
		Store: accessrepo.NewPublication(func() accessrepo.Held { return store }), Codec: digested{},
		Identity: func() authority.PublicationIdentity {
			return authority.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
		},
		Clock: func() port.Clock { return accessrepo.Clock{} }, Timers: systemclock.System{},
		NewID:       func() (string, error) { ids++; return fmt.Sprintf("renewal-%d", ids), nil },
		Unavailable: workspacedomain.Unavailable, PublicationUnknown: func() error { return errors.New("SYNTHETIC_UNKNOWN") },
		Native: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	native := filesystem.New(home)
	return &publishing{access: store, home: home, native: native, Capability: root}
}

var ticking = func() port.Clock { return accessrepo.Clock{} }

// browser is the folder commands' reading over this publication.
func (p *publishing) browser() *browsecap.Capability { return reads(p.Capability, p) }

func reads(folderPublication capability.FolderPublication, p *publishing) *browsecap.Capability {
	return browsecap.New(browsecap.Dependencies{Publication: folderPublication, Native: func() client.Folders { return p.native }, Clock: ticking})
}

// publish withdraws the fence and publishes the folder at generation, for life.
func (p *publishing) publish(t *testing.T, generation uint64, life time.Duration, exclusions ...string) {
	t.Helper()
	ctx := context.Background()
	p.operation++
	fence, revision, err := p.Deactivate(ctx, fmt.Sprintf("withdraw-%d", p.operation))
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(p.home, "work")
	var found syscall.Stat_t
	if err = syscall.Stat(work, &found); err != nil {
		t.Fatal(err)
	}
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: generation,
		Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: folderA, Root: work, Access: authority.ReadAccess,
			RootIdentity: authority.RootIdentity{Device: fmt.Sprint(found.Dev), Inode: fmt.Sprint(found.Ino)}}},
		Capabilities: []authority.Capability{authority.Read, authority.List, authority.Search},
		Network:      authority.NoNetwork, Commands: authority.NoCommands,
		ExpiresAt: time.UnixMilli(time.Now().Add(life).UnixMilli())}
	for _, path := range exclusions {
		approval.ExcludedPaths = append(approval.ExcludedPaths, authority.Exclusion{WorkspaceID: folderA, Path: filepath.Join(work, path),
			RestrictionSource: authority.ComputerApprovalSource})
	}
	if _, err = p.Publish(ctx, fmt.Sprintf("publish-%d", p.operation), func(context.Context) (*publicationrules.Prepared, error) {
		return &publicationrules.Prepared{Approval: approval, Fence: fmt.Sprint(fence),
			ExpectedRevision: fmt.Sprint(revision), SettingsRevision: "8", Renewable: true}, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func (p *publishing) withdraw(t *testing.T) {
	t.Helper()
	if _, err := p.Withdraw(); err != nil {
		t.Fatal(err)
	}
}

func (p *publishing) revision(t *testing.T) uint64 {
	t.Helper()
	status, err := p.access.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return status.Revision
}

const (
	folderA = "00000000-0000-4000-8000-000000000001"
	edited  = "00000000-0000-4000-8000-0000000000ee"
)

func code(err error) string {
	var failure *rules.Failure
	if !errors.As(err, &failure) {
		return fmt.Sprint(err)
	}
	if failure.Unknown {
		return "unknown " + failure.Code
	}
	return failure.Code
}

const unavailable = "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"

var listing = capability.FolderScope{Generation: 7, WorkspaceID: folderA, RelativePath: "."}

func TestAFolderIsReadUnderThePublicationOfItsGeneration(t *testing.T) {
	ctx := context.Background()
	p := publisher(t)
	browsed := p.browser()
	if _, err := browsed.List(ctx, listing); code(err) != unavailable {
		t.Fatal("nothing published", err)
	}
	p.publish(t, 7, time.Hour)
	found, err := browsed.List(ctx, listing)
	if err != nil || len(found.Entries) == 0 {
		t.Fatal(found, err)
	}
	receipt, err := p.Acknowledged(ctx, 7)
	if err != nil || receipt.Generation != "7" || receipt.PublishOperationID != "publish-1" {
		t.Fatal(receipt, err)
	}
	other := listing
	other.Generation = 6
	if _, err := browsed.List(ctx, other); code(err) != unavailable {
		t.Fatal("another generation", err)
	}
	p.publish(t, 8, time.Hour)
	if _, err := browsed.List(ctx, listing); code(err) != unavailable {
		t.Fatal("replaced", err)
	}
	p.withdraw(t)
	other.Generation = 8
	if _, err := browsed.List(ctx, other); code(err) != unavailable {
		t.Fatal("withdrawn", err)
	}
	if receipt, err := p.Acknowledged(ctx, 8); !refusal(rules.Unpublished(err)) {
		t.Fatal("a withdrawn receipt for an edit", receipt, err)
	}
}

// refusal reports the proof that nothing happened, on which an edit is told as
// unsent.
func refusal(err error) bool {
	var failure *rules.Failure
	return errors.As(err, &failure) && !failure.Unknown
}

// The lease is of the receipt it was taken for, not of whatever is published
// when it is used.
func TestAPublicationWithdrawnAfterTheOpenReadsNothing(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(*publishing){
		"withdrawn": func(p *publishing) { p.withdraw(t) },
		"replaced":  func(p *publishing) { p.publish(t, 7, time.Hour) },
	} {
		p := publisher(t)
		p.publish(t, 7, time.Hour)
		receipt, err := p.Acknowledged(ctx, 7)
		if err != nil {
			t.Fatal(name, err)
		}
		lease, err := p.Lease(ctx, receipt)
		if err != nil {
			t.Fatal(name, err)
		}
		change(p)
		if found, err := p.browser().Listing(ctx, lease, folderA, "."); err == nil {
			t.Error(name, found.Entries)
		}
	}
}

func TestAnExpiringApprovalIsRenewedBeforeTheRead(t *testing.T) {
	ctx := context.Background()
	p := publisher(t)
	p.publish(t, 7, time.Minute)
	before := p.revision(t)
	// A look for an edit renews nothing: the mutation owner renews itself.
	if _, err := p.Acknowledged(ctx, 7); err != nil || p.revision(t) != before {
		t.Fatal(err, p.revision(t))
	}
	other := listing
	other.Generation = 6
	if _, err := p.browser().List(ctx, other); code(err) != unavailable || p.revision(t) != before {
		t.Fatal("renewed for a generation nobody published", err, p.revision(t))
	}
	if _, err := p.browser().List(ctx, listing); err != nil || p.revision(t) != before+1 {
		t.Fatal(err, p.revision(t))
	}
}

// Only a refusal of the owner proves that nothing happened.
func TestWhatTheOwnerCannotSayStaysUnknown(t *testing.T) {
	ctx := context.Background()
	p := publisher(t)
	p.publish(t, 7, time.Hour)
	// No edit of this test reaches the other ports.
	dispatched, err := delivery.New(delivery.DeliveryDependencies{Gate: &sync.Mutex{}, Store: struct{ repo.DeliveryStore }{},
		Outcomes: struct{ capability.SettingsEdits }{}, Publication: p.Capability, Clock: struct{ port.Clock }{},
		NewID: func() (string, error) { return "", nil }})
	if err != nil {
		t.Fatal(err)
	}
	edit := capability.FolderEdit{OperationID: edited, Generation: 6, WorkspaceID: folderA}
	if _, err := dispatched.Apply(ctx, edit); !errors.Is(err, capability.EditUnsent) {
		t.Fatal("refused before anything was saved", err)
	}
	p.Poison()
	edit.Generation = 7
	if _, err := dispatched.Apply(ctx, edit); err == nil || errors.Is(err, capability.EditUnsent) {
		t.Fatal("an unknown root", err)
	}
	if _, err := p.browser().List(ctx, listing); code(err) != "unknown "+rules.CodeReadFailed {
		t.Fatal(err)
	}
}

// A path that the owner excluded is refused in his own words, and a folder that
// the approval does not hold is not told as one: both come as one code.
func TestAnExcludedPathIsToldAsOne(t *testing.T) {
	ctx := context.Background()
	p := publisher(t)
	p.publish(t, 7, time.Hour, "private")
	browsed := p.browser()
	read := func(at capability.FolderScope) map[string]error {
		_, inspected := browsed.Inspect(ctx, at)
		_, listed := browsed.List(ctx, at)
		_, searched := browsed.Search(ctx, at)
		_, identified := browsed.Snapshot(ctx, at)
		return map[string]error{"inspect": inspected, "list": listed, "search": searched, "snapshot": identified}
	}
	for _, row := range []struct {
		at             capability.FolderScope
		refused, shown string
	}{
		{capability.FolderScope{Generation: 7, WorkspaceID: folderA, RelativePath: "private/note.txt", Pattern: "x"}, rules.CodePathExcluded, rules.CodePathExcluded},
		{capability.FolderScope{Generation: 7, WorkspaceID: "other", RelativePath: "note.txt", Pattern: "x"}, "AUTHORITY_PATH_DENIED", rules.CodeUnavailable},
	} {
		for name, err := range read(row.at) {
			if code(err) != row.refused || rules.Reads.Code(code(err)) != row.shown || rules.Withdraws(code(err)) {
				t.Error(name, row.at.RelativePath, err)
			}
		}
	}
}
