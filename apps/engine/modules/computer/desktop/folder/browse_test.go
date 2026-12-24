package folder

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	browsect "github.com/legrch/farol/apps/engine/modules/computer/contracts/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// browser answers every read for the asked folder, or fails them all.
type browser struct {
	err     error
	crossed bool
	bytes   uint64
	matches int
}

var at = port.Root{Path: "/root", Device: "1", Inode: "2"}

func (b browser) id(asked string) string {
	if b.crossed {
		return "other"
	}
	return asked
}

func (b browser) Inspect(_ context.Context, q app.InspectQuery) (*app.InspectResult, error) {
	return &app.InspectResult{WorkspaceID: b.id(q.WorkspaceID), RelativePath: q.RelativePath, Root: at, WritableByOthers: true}, b.err
}
func (b browser) List(_ context.Context, q app.ListQuery) (*app.ListResult, error) {
	return &app.ListResult{WorkspaceID: b.id(q.WorkspaceID), RelativePath: q.RelativePath, Root: at, Entries: []string{"a"}}, b.err
}
func (b browser) Search(_ context.Context, q app.SearchQuery) (*app.SearchResult, error) {
	return &app.SearchResult{WorkspaceID: b.id(q.WorkspaceID), RelativePath: q.RelativePath, Pattern: q.Pattern, Root: at,
		Matches: make([]app.SearchMatch, b.matches)}, b.err
}
func (b browser) Snapshot(_ context.Context, q app.SnapshotQuery) (*app.SnapshotResult, error) {
	return &app.SnapshotResult{WorkspaceID: b.id(q.WorkspaceID), RelativePath: q.RelativePath, Root: at, Bytes: b.bytes}, b.err
}

func over(b browser) Browse {
	return Browse{Open: func(context.Context, uint64) (*browsect.Contract, error) { return browsect.New(b), nil }}
}

var scope = capability.FolderScope{Generation: 1, WorkspaceID: folderA, RelativePath: ".", Pattern: "x"}

// reads is every read's error.
func reads(b Browse) []error {
	ctx := context.Background()
	_, inspect := b.Inspect(ctx, scope)
	_, list := b.List(ctx, scope)
	_, search := b.Search(ctx, scope)
	_, snapshot := b.Snapshot(ctx, scope)
	return []error{inspect, list, search, snapshot}
}

func failures(t *testing.T, b Browse, code string, unknown bool) {
	t.Helper()
	for i, err := range reads(b) {
		var failure *rules.Failure
		if !errors.As(err, &failure) || failure.Code != code || failure.Unknown != unknown {
			t.Error(i, err)
		}
	}
}

func TestAReadPassesWhatTheContractAnswers(t *testing.T) {
	ctx := context.Background()
	b := over(browser{bytes: 4, matches: 1})
	for _, err := range reads(b) {
		if err != nil {
			t.Fatal(err)
		}
	}
	found, _ := b.Inspect(ctx, scope)
	if found.Root != (capability.FolderRoot{Path: "/root", Device: "1", Inode: "2"}) || !found.WritableByOthers || found.Git != nil {
		t.Fatalf("%+v", found)
	}
}

func TestARefusalKeepsItsCodeAndTheRestIsUnknown(t *testing.T) {
	failures(t, over(browser{err: authority.Fail("WORKSPACE_PATH_REFUSED", "native-workspace")}), "WORKSPACE_PATH_REFUSED", false)
	failures(t, over(browser{crossed: true}), rules.CodeReadFailed, true)
	failures(t, Browse{Open: func(context.Context, uint64) (*browsect.Contract, error) { return nil, errors.New("lost") }},
		rules.CodeReadFailed, true)
	failures(t, Browse{}, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", false)
}

func TestTheBoundsOfTheWireStay(t *testing.T) {
	ctx := context.Background()
	b := over(browser{bytes: snapshotBytes + 1, matches: searchMatches + 1})
	if _, err := b.Snapshot(ctx, scope); err == nil {
		t.Fatal("a large snapshot passed")
	}
	if _, err := b.Search(ctx, scope); err == nil {
		t.Fatal("too many matches passed")
	}
}
