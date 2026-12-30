package browse

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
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

func (b browser) inspect(_ context.Context, workspaceID, relativePath string) (*ListResult, error) {
	return &ListResult{WorkspaceID: b.id(workspaceID), RelativePath: relativePath, Root: at.Path, RootIdentity: authority.RootIdentity{Device: at.Device, Inode: at.Inode}, WritableByOthers: true}, b.err
}
func (b browser) List(_ context.Context, q ListQuery) (*ListResult, error) {
	return &ListResult{WorkspaceID: b.id(q.WorkspaceID), RelativePath: q.RelativePath, Root: at.Path, RootIdentity: authority.RootIdentity{Device: at.Device, Inode: at.Inode}, Entries: []string{"a"}}, b.err
}
func (b browser) search(_ context.Context, workspaceID, relativePath, pattern string) (*hits, error) {
	return &hits{workspaceID: b.id(workspaceID), relativePath: relativePath, pattern: pattern, root: at,
		matches: make([]SearchMatch, b.matches)}, b.err
}
func (b browser) snapshot(_ context.Context, workspaceID, relativePath string) (*content, error) {
	return &content{workspaceID: b.id(workspaceID), relativePath: relativePath, root: at, bytes: b.bytes}, b.err
}

// published is a publication that answers every look, renewal and lease, or
// fails them all.
type published struct{ err error }

func (p published) Published(context.Context, uint64) (wire.Publication, error) {
	return wire.Publication{}, p.err
}
func (p published) Renew(context.Context) error { return p.err }
func (p published) Lease(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error) {
	return nil, p.err
}

// unused stands only for a workspace being there: the reader is the double.
type unused struct{ store.Folders }

func composed(publication capability.FolderPublication, b browser) Folders {
	return Folders{Publication: publication, Native: unused{}, Clock: func() port.Clock { return nil },
		reading: func(capability.CurrentOwnerApproval) reader { return b }}
}

func over(b browser) Folders { return composed(published{}, b) }

const folderA = "00000000-0000-4000-8000-000000000001"

var scope = capability.FolderScope{Generation: 1, WorkspaceID: folderA, RelativePath: ".", Pattern: "x"}

// reads is every read's error.
func reads(b Folders) []error {
	ctx := context.Background()
	_, inspect := b.Inspect(ctx, scope)
	_, list := b.List(ctx, scope)
	_, search := b.Search(ctx, scope)
	_, snapshot := b.Snapshot(ctx, scope)
	return []error{inspect, list, search, snapshot}
}

func failures(t *testing.T, b Folders, code string, unknown bool) {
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
	failures(t, composed(published{errors.New("lost")}, browser{}), rules.CodeReadFailed, true)
	failures(t, composed(published{&rules.Failure{Code: "AUTHORITY_EXPIRED"}}, browser{}), "AUTHORITY_EXPIRED", false)
	failures(t, Folders{}, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", false)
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

// Only an allowlisted code and source leave the browsing; an exclusion is told.
func TestOnlyAllowlistedFailuresAreDisclosed(t *testing.T) {
	failures(t, over(browser{err: authority.Fail("SYNTHETIC_PRIVATE", "native-workspace")}), "WORKSPACE_HELPER_FAILED", false)
	failures(t, over(browser{err: authority.Fail("WORKSPACE_NOT_FOUND", "synthetic")}), "WORKSPACE_HELPER_FAILED", false)
	excluded := &authority.Failure{Code: "AUTHORITY_PATH_DENIED", Source: "computer-policy", Excluded: true}
	failures(t, over(browser{err: excluded}), rules.CodePathExcluded, false)
	if code, source, told := Disclosed(excluded); code != "AUTHORITY_PATH_DENIED" || source != "computer-policy" || !told {
		t.Fatal("an exclusion was not told", code, source, told)
	}
	var typedNil *authority.Failure
	for _, hidden := range []error{nil, typedNil, errors.New("private /path credential text"), authority.Fail("PRIVATE_PATH_/secret", "native-workspace"),
		authority.Fail("PRIVATE_CODE", "native-workspace"), authority.Fail("WORKSPACE_PATH_REFUSED", "private /path"), authority.Fail("WORKSPACE_NOT_TEXT", "private source"),
		&authority.Failure{Code: "PRIVATE_CODE", Source: "native-workspace", Excluded: true}} {
		if code, source, told := Disclosed(hidden); code != "WORKSPACE_HELPER_FAILED" || source != "native-workspace" || told {
			t.Fatal("private diagnostics leaked", code, source, told)
		}
	}
	for code, source := range map[string]string{"AUTHORITY_EXPIRED": "computer-approval", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE": "authority-store",
		"WORKSPACE_FILE_TOO_LARGE": "native-workspace", "WORKSPACE_NOT_TEXT": "native-workspace", "WORKSPACE_NOT_A_FILE": "native-workspace",
		"WORKSPACE_ROOT_CHANGED": "native-workspace", "WORKSPACE_PATH_REFUSED": "native-workspace", "WORKSPACE_SEARCH_TIMEOUT": "native-workspace"} {
		wrapped := fmt.Errorf("private wrapper: %w", &authority.Failure{Code: code, Source: source, Retry: "private retry"})
		if got, from, told := Disclosed(wrapped); got != code || from != source || told {
			t.Fatal("a classified refusal was lost", got, from, told)
		}
	}
}
