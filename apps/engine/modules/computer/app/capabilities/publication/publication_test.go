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

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	browsecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/browse"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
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
	*publicationcap.Capability
	native    clientport.Folders
	access    *accessrepo.Repo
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
	store, err := accessrepo.Create(state, accessrepo.Binding{
		ProfileID:  "profile",
		OwnerID:    "owner",
		ComputerID: "computer",
	}, accessrepo.Clock{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ids := 0
	root, err := publicationcap.New(publicationcap.Deps{
		Effects:    &sync.Mutex{},
		Projection: &sync.RWMutex{},
		Fence:      &sync.Mutex{},
		State:      &sync.Mutex{},
		Claims: fixtureClaimsStub(func(publicationcap.Gate, func() bool) (func(string) error, error) {
			return func(string) error { return nil }, nil
		}),
		Store: accessrepo.NewPublication(func() accessrepo.Held { return store }),
		Codec: digested{},
		Identity: fixturePublicationidentityStub(func() authority.PublicationIdentity {
			return authority.PublicationIdentity{
				ProfileID:         "profile",
				BackendGeneration: "backend",
				OwnerID:           "owner",
				ComputerID:        "computer",
			}
		}),
		Clock:  fixtureCurrentclockStub(func() clock.Clock { return accessrepo.Clock{} }),
		Timers: systemclock.System{},
		IDs:    fixtureFreshids(func() (string, error) { ids++; return fmt.Sprintf("renewal-%d", ids), nil }),
		Native: fixtureHasnativeStub(func() bool { return true }),
	})
	if err != nil {
		t.Fatal(err)
	}
	native := filesystemclient.New(home)
	return &publishing{
		access:     store,
		home:       home,
		native:     native,
		Capability: root,
	}
}

var ticking = func() clock.Clock { return accessrepo.Clock{} }

// browser is the folder commands' reading over this publication.
func (p *publishing) browser() *browsecap.Capability {
	return reads(p.Capability, p)
}

func reads(folderPublication capabilityport.FolderPublication, p *publishing) *browsecap.Capability {
	return browsecap.New(browsecap.Deps{
		Publication: folderPublication,
		Native:      fixtureFolders(func() clientport.Folders { return p.native }),
		Clock:       fixtureCurrentclockStub(ticking),
	})
}

// publish withdraws the fence and publishes the folder at generation, for life.
func (p *publishing) publish(t *testing.T, generation uint64, life time.Duration, exclusions ...string) {
	t.Helper()
	ctx := context.Background()
	p.operation++
	fence, err := p.Deactivate(ctx, fmt.Sprintf("withdraw-%d", p.operation))
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(p.home, "work")
	var found syscall.Stat_t
	if err = syscall.Stat(work, &found); err != nil {
		t.Fatal(err)
	}
	approval := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: generation,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: folderA,
			Root:        work,
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: fmt.Sprint(found.Dev),
				Inode:  fmt.Sprint(found.Ino),
			},
		}},
		Capabilities: []authority.Capability{authority.Read, authority.List, authority.Search},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    time.UnixMilli(time.Now().Add(life).UnixMilli()),
	}
	for _, path := range exclusions {
		approval.ExcludedPaths = append(approval.ExcludedPaths, authority.Exclusion{
			WorkspaceID:       folderA,
			Path:              filepath.Join(work, path),
			RestrictionSource: authority.ComputerApprovalSource,
		})
	}
	if _, err = p.Publish(ctx, capabilityport.DocumentPublishParams{
		Operation: fmt.Sprintf("publish-%d", p.operation),
		Prepare: func(context.Context) (*publication.Prepared, error) {
			return &publication.Prepared{
				Approval:         approval,
				Fence:            fmt.Sprint(fence),
				SettingsRevision: "8",
				Renewable:        true,
			}, nil
		},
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
	var failure *domain.FolderFailure
	if !errors.As(err, &failure) {
		return fmt.Sprint(err)
	}
	if failure.Unknown {
		return "unknown " + failure.Code
	}
	return failure.Code
}

const unavailable = "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"

var listing = capabilityport.FolderScope{
	Generation:   7,
	WorkspaceID:  folderA,
	RelativePath: ".",
}

func TestAFolderIsReadUnderThePublicationOfItsGeneration(t *testing.T) {
	ctx := context.Background()
	p := publisher(t)
	browsed := p.browser()
	if _, err := browsed.Inspect(ctx, listing); code(err) != unavailable {
		t.Fatal("nothing published", err)
	}
	p.publish(t, 7, time.Hour)
	found, err := browsed.Inspect(ctx, listing)
	if err != nil || found == nil {
		t.Fatal(found, err)
	}
	receipt, err := p.Acknowledged(ctx, 7)
	if err != nil || receipt.Generation != "7" || receipt.PublishOperationID != "publish-1" {
		t.Fatal(receipt, err)
	}
	other := listing
	other.Generation = 6
	if _, err := browsed.Inspect(ctx, other); code(err) != unavailable {
		t.Fatal("another generation", err)
	}
	p.publish(t, 8, time.Hour)
	if _, err := browsed.Inspect(ctx, listing); code(err) != unavailable {
		t.Fatal("replaced", err)
	}
	p.withdraw(t)
	other.Generation = 8
	if _, err := browsed.Inspect(ctx, other); code(err) != unavailable {
		t.Fatal("withdrawn", err)
	}
	if receipt, err := p.Acknowledged(ctx, 8); !refusal(folder.Unpublished(err)) {
		t.Fatal("a withdrawn receipt for an edit", receipt, err)
	}
}

// refusal reports the proof that nothing happened, on which an edit is told as
// unsent.
func refusal(err error) bool {
	var failure *domain.FolderFailure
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
		if found, err := p.browser().Listing(ctx, capabilityport.ListingParams{
			Lease:        lease,
			WorkspaceID:  folderA,
			RelativePath: ".",
		}); err == nil {
			t.Error(name, found.Root)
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
	if _, err := p.browser().Inspect(ctx, other); code(err) != unavailable || p.revision(t) != before {
		t.Fatal("renewed for a generation nobody published", err, p.revision(t))
	}
	if _, err := p.browser().Inspect(ctx, listing); err != nil || p.revision(t) != before+1 {
		t.Fatal(err, p.revision(t))
	}
}

// Only a refusal of the owner proves that nothing happened.
func TestWhatTheOwnerCannotSayStaysUnknown(t *testing.T) {
	ctx := context.Background()
	p := publisher(t)
	p.publish(t, 7, time.Hour)
	p.Poison()
	if _, err := p.browser().Inspect(ctx, listing); code(err) != "unknown "+folder.CodeReadFailed {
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
	read := func(at capabilityport.FolderScope) map[string]error {
		_, inspected := browsed.Inspect(ctx, at)
		return map[string]error{"inspect": inspected}
	}
	for _, row := range []struct {
		at      capabilityport.FolderScope
		refused string
		shown   string
	}{
		{capabilityport.FolderScope{
			Generation:   7,
			WorkspaceID:  folderA,
			RelativePath: "private/note.txt",
		}, folder.CodePathExcluded, folder.CodePathExcluded},
		{capabilityport.FolderScope{
			Generation:   7,
			WorkspaceID:  "other",
			RelativePath: "note.txt",
		}, "AUTHORITY_PATH_DENIED", folder.CodeUnavailable},
	} {
		for name, err := range read(row.at) {
			if code(err) != row.refused || folder.Reads.Code(code(err)) != row.shown || folder.Withdraws(code(err)) {
				t.Error(name, row.at.RelativePath, err)
			}
		}
	}
}

type fixtureClaimsStub func(publicationcap.Gate, func() bool) (func(string) error, error)

func (f fixtureClaimsStub) BuildClaims(p capabilityport.ClaimsParams) (capabilityport.Operations, error) {
	claim, err := f(p.State.(publicationcap.Gate), p.Root.Unknown)
	if claim == nil {
		return nil, err
	}
	return publicationClaim(claim), err
}

type publicationClaim func(string) error

func (f publicationClaim) Consume(op string) error {
	return f(op)
}

type fixturePublicationidentityStub func() authority.PublicationIdentity

func (f fixturePublicationidentityStub) PublicationIdentity() authority.PublicationIdentity {
	return f()
}

type fixtureHasnativeStub func() bool

func (f fixtureHasnativeStub) HasNative() bool {
	return f()
}

type fixtureFreshids func() (string, error)

func (f fixtureFreshids) NewID() (string, error) {
	return f()
}

type fixtureCurrentclockStub func() clock.Clock

func (f fixtureCurrentclockStub) CurrentClock() clock.Clock {
	return f()
}

type fixtureFolders func() clientport.Folders

func (f fixtureFolders) NativeFolders() clientport.Folders {
	return f()
}

func TestRepublishAfterClaudeWithdrawal(t *testing.T) {
	ctx := t.Context()
	p := publisher(t)
	p.publish(t, 7, time.Hour)
	var approval authority.Approval
	if err := p.WithCurrent(ctx, func(held publication.Current) error {
		approval = held.Known.Approval
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	member, err := p.access.Admit(ctx, repoport.AdmitParticipantParams{
		Revision: p.revision(t),
		Admission: authority.Admission{
			Identity: authority.Identity{
				OwnerID:   "owner",
				SessionID: "claude-local",
				TaskID:    "claude-task",
				TaskEpoch: 1,
			},
			AuthorityID:        "local",
			ComputerID:         "computer",
			ComputerGeneration: 7,
			Policy: authority.Policy{
				Workspaces: []authority.Scope{{
					WorkspaceID: folderA,
					Root:        approval.Workspaces[0].Root,
					Mode:        authority.Subtree,
					Access:      authority.ReadAccess,
				}},
				Capabilities: approval.Capabilities,
				Network:      authority.NoNetwork,
				Commands:     authority.NoCommands,
				ExpiresAt:    approval.ExpiresAt.Add(-time.Minute),
			},
		},
		Participant: authority.ParticipantAdmission{
			ParticipantID:     "local-participant",
			Role:              authority.Main,
			MutationOwnership: authority.NoOwnership,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	fence, err := p.DeactivateAfterAdmission(ctx, "withdraw-local")
	if err != nil {
		t.Fatal(err)
	}
	local := publicationcap.Session[*publicationcap.Renewals]{
		Publications: p.Capability,
		Waits:        true,
	}
	if err = local.HoldWithdrawal(ctx, func(ctx context.Context) error {
		return p.access.RevokeParticipant(ctx, member.ParticipantID)
	}); err != nil {
		t.Fatal(err)
	}
	receipt, err := p.Publish(ctx, capabilityport.DocumentPublishParams{
		Operation: "republish",
		Prepare: func(context.Context) (*publication.Prepared, error) {
			return &publication.Prepared{
				Approval:         approval,
				Fence:            fmt.Sprint(fence),
				SettingsRevision: "9",
			}, nil
		},
	})
	if err != nil {
		t.Fatal("the participant left after withdrawal", err)
	}
	got, err := p.Acknowledged(ctx, 7)
	if err != nil || got != receipt || receipt.StoreRevision != fmt.Sprint(p.revision(t)) {
		t.Fatal(got, err)
	}
}
