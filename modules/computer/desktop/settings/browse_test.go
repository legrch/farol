package settings

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/ports/store"
	browsesvc "github.com/legrch/farol/modules/computer/app/services/browse"
	publicationsvc "github.com/legrch/farol/modules/computer/app/services/publication"
	browsect "github.com/legrch/farol/modules/computer/contracts/browse"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/transport/desktop"
)

var browseNow = time.UnixMilli(1900000000000)

// browseOwner answers the real browsing service: owner approval, clock and a
// native workspace with a scripted size.
type browseOwner struct {
	matches, size int
	calls         []string
	git           *store.GitMetadata
}

func (o *browseOwner) GitMetadata(context.Context, port.Root, bool) (*store.GitMetadata, error) {
	return o.git, nil
}

func (o *browseOwner) Now() time.Time { return browseNow }
func (o *browseOwner) WithCurrent(_ context.Context, inspect func(*authority.Approval) error) error {
	return inspect(&authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3,
		Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}},
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Search}, Network: authority.NoNetwork, Commands: authority.NoCommands,
		ExpiresAt: browseNow.Add(time.Hour)})
}
func (o *browseOwner) binding(w store.Descriptor, relative string) *store.DirectoryBinding {
	return &store.DirectoryBinding{Root: w.Root, ApprovedRoot: w.ApprovedRoot, RelativePath: relative, WritableByOthers: true}
}
func (o *browseOwner) List(_ context.Context, r store.ListRequest) (*store.ListResponse, error) {
	o.calls = append(o.calls, "list")
	return &store.ListResponse{Binding: o.binding(r.Workspace, r.RelativePath), Truncated: true}, nil
}
func (o *browseOwner) Inspect(_ context.Context, r store.ListRequest) (*store.DirectoryBinding, error) {
	o.calls = append(o.calls, "inspect")
	return o.binding(r.Workspace, r.RelativePath), nil
}
func (o *browseOwner) Search(_ context.Context, r store.SearchRequest) (*store.SearchResponse, error) {
	o.calls = append(o.calls, "search")
	out := &store.SearchResponse{Binding: o.binding(r.Workspace, r.RelativePath), ResultLimited: true}
	for range o.matches {
		out.Matches = append(out.Matches, store.SearchMatch{Path: "note.md", Line: 12, Text: "match"})
	}
	return out, nil
}
func (o *browseOwner) Read(context.Context, store.ReadRequest) (*store.ReadResponse, error) {
	o.calls = append(o.calls, "read")
	text := strings.Repeat("a", o.size)
	digest := sha256.Sum256([]byte(text))
	return &store.ReadResponse{Text: text, Bytes: uint64(o.size), SHA256: hex.EncodeToString(digest[:])}, nil
}

var browseReceipt = wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "4", SettingsRevision: "8", Generation: "3",
	ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publication"}

// browsing is the route over owner; order records refresh and selection.
func browsing(owner *browseOwner, order *[]string) Browse {
	return Browse{Ready: true,
		Refresh: func(context.Context) error { *order = append(*order, "refresh"); return nil },
		Select: func(_ context.Context, p wire.ComputerAuthorityPublication) (*browsect.Contract, error) {
			*order = append(*order, "select "+p.PublishOperationId)
			return browsect.New(browsesvc.New(owner, owner, owner)), nil
		}}
}

func browseBody(t *testing.T, read string) json.RawMessage {
	t.Helper()
	var in any = wire.ComputerSettingsListRequest{Publication: browseReceipt, WorkspaceId: "work", RelativePath: "."}
	switch read {
	case "search":
		in = wire.ComputerSettingsSearchRequest{Publication: browseReceipt, WorkspaceId: "work", RelativePath: ".", Pattern: "match"}
	case "snapshot":
		in = wire.ComputerSettingsSnapshotRequest{Publication: browseReceipt, WorkspaceId: "work", RelativePath: "note.md"}
	}
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

var browseReads = []string{"list", "inspect", "search", "snapshot"}

func browseCall(t *testing.T, a Browse, ctx context.Context, read, operation string, body json.RawMessage) (*desktop.Outcome, error) {
	t.Helper()
	method := a.Methods()["computer.settings."+read]
	if !method.Concurrent {
		t.Fatal(read, "would block a withdrawal")
	}
	return method.Handle(ctx, desktop.Request{RequestID: "request", OperationID: operation, Body: body})
}

func TestBrowseAnswersEachReadAfterRefreshAndSelection(t *testing.T) {
	const head = `{"publication":{"fence":"1","storeRevision":"4","settingsRevision":"8","generation":"3","approvalDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","publishOperationId":"publication"},"workspaceId":"work",`
	const root = `"root":{"path":"/disposable","device":"1","inode":"2"}`
	for read, want := range map[string]string{
		"list":     `"relativePath":".",` + root + `,"entries":[],"truncated":true}`,
		"inspect":  `"relativePath":".",` + root + `,"writableByOthers":true}`,
		"search":   `"relativePath":".","pattern":"match",` + root + `,"matches":[],"resultLimited":true,"scanLimited":false}`,
		"snapshot": `"relativePath":"note.md",` + root + `,"bytes":3,"sha256":"9834876dcfb05cb167a5c24953eba58c4ac89b1adf57f28f2f9d09af107ee8f0"}`,
	} {
		t.Run(read, func(t *testing.T) {
			owner, order := &browseOwner{size: 3}, []string{}
			out, err := browseCall(t, browsing(owner, &order), context.Background(), read, "", browseBody(t, read))
			if err != nil || out == nil || out.Status != "ok" || string(out.Data) != head+want {
				t.Fatalf("%+v %v %s", out, err, out.Data)
			}
			if strings.Join(order, ",") != "refresh,select publication" || len(owner.calls) != 1 {
				t.Fatal("order", order, owner.calls)
			}
		})
	}
}

func TestBrowseAnswersTheRootsGitLayoutWithItsAccess(t *testing.T) {
	owner, order := &browseOwner{git: &store.GitMetadata{GitDirectory: "/main/.git/worktrees/disposable", CommonDirectory: "/main/.git"}}, []string{}
	out, err := browseCall(t, browsing(owner, &order), context.Background(), "inspect", "", browseBody(t, "inspect"))
	if err != nil || out == nil || out.Status != "ok" || !strings.Contains(string(out.Data),
		`"gitMetadata":{"gitDirectory":"/main/.git/worktrees/disposable","commonDirectory":"/main/.git"}`) {
		t.Fatalf("%+v %v %s", out, err, out.Data)
	}
}

func TestBrowseRefusesAnInvalidCallBeforeRefresh(t *testing.T) {
	for _, read := range browseReads {
		for name, call := range map[string]struct {
			operation string
			body      json.RawMessage
		}{
			"effect key":    {"operation", browseBody(t, read)},
			"empty":         {"", json.RawMessage(`{}`)},
			"unknown field": {"", json.RawMessage(strings.Replace(string(browseBody(t, read)), `{`, `{"text":"x",`, 1))},
			"duplicate key": {"", json.RawMessage(strings.Replace(string(browseBody(t, read)), `{`, `{"workspaceId":"other",`, 1))},
		} {
			order := []string{}
			out, err := browseCall(t, browsing(&browseOwner{}, &order), context.Background(), read, call.operation, call.body)
			if err != nil || out == nil || out.Status != "refused" || out.Data != nil || len(order) != 0 {
				t.Fatal(read, name, out, err, order)
			}
		}
	}
}

// List, inspect and search check the context, the request and the native
// workspace before they refresh; snapshot checks only the request.
func TestBrowseChecksBeforeRefresh(t *testing.T) {
	ctx := context.Background()
	dead, cancel := context.WithCancel(ctx)
	cancel()
	refused := func(err error) bool {
		var failure *workspacect.Failure
		return errors.As(err, &failure) && failure.Code == "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
	}
	for _, read := range browseReads {
		order := []string{}
		a := browsing(&browseOwner{size: 3}, &order)
		a.Ready = false
		unready, ready := browseCall(t, a, ctx, read, "", browseBody(t, read))
		a.Ready = true
		a.Refresh = func(context.Context) error { order = append(order, "refresh"); return workspacect.StoreUnavailable() }
		cancelled, ended := browseCall(t, a, dead, read, "", browseBody(t, read))
		if read == "snapshot" {
			// Its native check belongs to the selection; the refresh runs.
			if !refused(ended) || strings.Join(order, ",") != "refresh,select publication,refresh" {
				t.Fatal(read, ready, ended, order)
			}
			continue
		}
		// Only the refresh knows whether the root is unknown, so it, and not
		// the route, refuses an ended context.
		if unready == nil || unready.Status != "refused" || unready.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" ||
			cancelled != nil || !refused(ended) || strings.Join(order, ",") != "refresh" {
			t.Fatal(read, unready, ready, cancelled, ended, order)
		}
	}
	order := []string{}
	a := browsing(&browseOwner{}, &order)
	for _, err := range []error{
		second(a.List(ctx, wire.ComputerSettingsListRequest{})), second(a.Inspect(ctx, wire.ComputerSettingsInspectRequest{})),
		second(a.Search(ctx, wire.ComputerSettingsSearchRequest{})), second(a.Snapshot(ctx, wire.ComputerSettingsSnapshotRequest{})),
		second(a.List(nil, wire.ComputerSettingsListRequest{Publication: browseReceipt, WorkspaceId: "work", RelativePath: "."})),
	} {
		if !refused(err) || len(order) != 0 {
			t.Fatal("invalid value refreshed", err, order)
		}
	}
}

func second[T any](_ T, err error) error { return err }

func TestBrowseStopsAtARefusedRefreshOrSelection(t *testing.T) {
	failed := errors.New("failed")
	for _, read := range browseReads {
		order := []string{}
		a := browsing(&browseOwner{}, &order)
		a.Refresh = func(context.Context) error { return failed }
		if out, err := browseCall(t, a, context.Background(), read, "", browseBody(t, read)); out != nil || err != failed || len(order) != 0 {
			t.Fatal(read, "refresh", out, err, order)
		}
		a = browsing(&browseOwner{}, &order)
		a.Select = func(context.Context, wire.ComputerAuthorityPublication) (*browsect.Contract, error) {
			return nil, failed
		}
		if out, err := browseCall(t, a, context.Background(), read, "", browseBody(t, read)); out != nil || err != failed {
			t.Fatal(read, "selection", out, err)
		}
	}
}

func TestBrowseKeepsTheReadsRefusalCode(t *testing.T) {
	for _, read := range browseReads {
		order := []string{}
		a := browsing(&browseOwner{}, &order)
		a.Select = func(context.Context, wire.ComputerAuthorityPublication) (*browsect.Contract, error) {
			return browsect.New(nil), nil
		}
		out, err := browseCall(t, a, context.Background(), read, "", browseBody(t, read))
		if err != nil || out == nil || out.Status != "refused" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || out.Data != nil {
			t.Fatal(read, out, err)
		}
	}
}

// A refusal of the refresh or the selection that claimed nothing is a refused
// outcome: a coded cause keeps its code. The same errors untyped stay unknown.
func TestBrowseDisclosesAnUnclaimedRefusal(t *testing.T) {
	expired := authority.Fail("AUTHORITY_EXPIRED", "computer-approval")
	for _, read := range browseReads {
		for code, cause := range map[string]error{
			"COMPUTER_AUTHORITY_STORE_UNAVAILABLE": workspacect.StoreUnavailable(),
			"AUTHORITY_EXPIRED":                    expired,
		} {
			for _, stage := range []string{"refresh", "selection"} {
				for _, typed := range []bool{true, false} {
					refusal := cause
					if typed {
						refusal = &publicationsvc.Refusal{Cause: cause}
					} else if cause == error(expired) {
						continue // A classified failure is refused either way.
					}
					order := []string{}
					a := browsing(&browseOwner{}, &order)
					if stage == "refresh" {
						a.Refresh = func(context.Context) error { return refusal }
					} else {
						a.Select = func(context.Context, wire.ComputerAuthorityPublication) (*browsect.Contract, error) {
							return nil, refusal
						}
					}
					out, err := browseCall(t, a, context.Background(), read, "", browseBody(t, read))
					if !typed {
						if out != nil || err != refusal {
							t.Fatal(read, stage, "unclassified refusal became known", out, err)
						}
						continue
					}
					if err != nil || out == nil || out.Status != "refused" || out.Code != code || out.Data != nil {
						t.Fatal(read, stage, code, out, err)
					}
				}
			}
		}
	}
}

// An unknown root stays unknown whatever its failure is classified or typed as.
func TestBrowseKeepsAnUncertainRootUnknown(t *testing.T) {
	for _, read := range browseReads {
		for name, cause := range map[string]error{
			"classified": authority.Fail("WORKSPACE_REQUEST_CANCELLED", "authority-store"),
			"browse":     &browsect.Failure{Code: "WORKSPACE_NOT_FOUND"},
		} {
			uncertain := &publicationsvc.Uncertain{Cause: cause}
			order := []string{}
			a := browsing(&browseOwner{}, &order)
			a.Refresh = func(context.Context) error { return uncertain }
			if out, err := browseCall(t, a, context.Background(), read, "", browseBody(t, read)); out != nil || err != error(uncertain) {
				t.Fatal(read, name, out, err)
			}
		}
	}
}

// The route's own checks precede the refresh, so their refusal is typed.
func TestBrowseTypesItsOwnRefusals(t *testing.T) {
	order := []string{}
	a := browsing(&browseOwner{}, &order)
	ctx := context.Background()
	for _, err := range []error{
		second(a.List(ctx, wire.ComputerSettingsListRequest{})), second(a.Snapshot(ctx, wire.ComputerSettingsSnapshotRequest{})),
	} {
		var refusal *publicationsvc.Refusal
		if !errors.As(err, &refusal) || len(order) != 0 {
			t.Fatal("invalid value", err, order)
		}
	}
}

// The route holds its own bounds, whatever the contract returned.
func TestBrowseBoundsSnapshotAndSearch(t *testing.T) {
	for size, accepted := range map[uint64]bool{262144: true, 262145: false} {
		out, err := snapshotResponse(browseReceipt, &browsect.SnapshotResponse{Bytes: size})
		if (err == nil) != accepted || (out != nil) != accepted || accepted && uint64(out.Bytes) != size {
			t.Fatal("snapshot", size, out, err)
		}
	}
	for count, accepted := range map[int]bool{100: true, 101: false} {
		out, err := searchResponse(browseReceipt, &browsect.SearchResponse{Matches: make([]browsect.SearchMatch, count)})
		if (err == nil) != accepted || (out != nil) != accepted {
			t.Fatal("search", count, out, err)
		}
	}
	if _, err := snapshotResponse(browseReceipt, nil); err == nil {
		t.Fatal("missing snapshot accepted")
	}
	if _, err := searchResponse(browseReceipt, nil); err == nil {
		t.Fatal("missing search accepted")
	}
}

func TestBrowseMapsMatchLinesAsDecimalText(t *testing.T) {
	owner, order := &browseOwner{matches: 1}, []string{}
	out, err := browsing(owner, &order).Search(context.Background(), wire.ComputerSettingsSearchRequest{Publication: browseReceipt, WorkspaceId: "work", RelativePath: ".", Pattern: "match"})
	if err != nil || string(out.Matches) != `[{"path":"note.md","line":"12","text":"match","truncated":false}]` {
		t.Fatal(out, err)
	}
}
