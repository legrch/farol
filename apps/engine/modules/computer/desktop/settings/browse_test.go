package settings

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	browsesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	publicationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	browsect "github.com/legrch/farol/apps/engine/modules/computer/contracts/browse"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

var browseNow = time.UnixMilli(1900000000000)

// browseOwner answers the real browsing service: owner approval, clock and a
// native workspace.
type browseOwner struct{ calls []string }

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

func (o *browseOwner) Read(context.Context, store.ReadRequest) (*store.ReadResponse, error) {
	o.calls = append(o.calls, "read")
	return nil, errors.New("a listing reads no file")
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

func browseBody(t *testing.T) json.RawMessage {
	t.Helper()
	body, err := json.Marshal(wire.ComputerSettingsListRequest{Publication: browseReceipt, WorkspaceId: "work", RelativePath: "."})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func browseCall(t *testing.T, a Browse, ctx context.Context, operation string, body json.RawMessage) (*desktop.Outcome, error) {
	t.Helper()
	method := a.Methods()["computer.settings.list"]
	if !method.Concurrent {
		t.Fatal("would block a withdrawal")
	}
	return method.Handle(ctx, desktop.Request{RequestID: "request", OperationID: operation, Body: body})
}

func TestBrowseAnswersTheListingAfterRefreshAndSelection(t *testing.T) {
	const want = `{"publication":{"fence":"1","storeRevision":"4","settingsRevision":"8","generation":"3","approvalDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","publishOperationId":"publication"},"workspaceId":"work",` +
		`"relativePath":".","root":{"path":"/disposable","device":"1","inode":"2"},"entries":[],"truncated":true}`
	owner, order := &browseOwner{}, []string{}
	out, err := browseCall(t, browsing(owner, &order), context.Background(), "", browseBody(t))
	if err != nil || out == nil || out.Status != "ok" || string(out.Data) != want {
		t.Fatalf("%+v %v %s", out, err, out.Data)
	}
	if strings.Join(order, ",") != "refresh,select publication" || len(owner.calls) != 1 {
		t.Fatal("order", order, owner.calls)
	}
}

func TestBrowseRefusesAnInvalidCallBeforeRefresh(t *testing.T) {
	for name, call := range map[string]struct {
		operation string
		body      json.RawMessage
	}{
		"effect key":    {"operation", browseBody(t)},
		"empty":         {"", json.RawMessage(`{}`)},
		"unknown field": {"", json.RawMessage(strings.Replace(string(browseBody(t)), `{`, `{"text":"x",`, 1))},
		"duplicate key": {"", json.RawMessage(strings.Replace(string(browseBody(t)), `{`, `{"workspaceId":"other",`, 1))},
	} {
		order := []string{}
		out, err := browseCall(t, browsing(&browseOwner{}, &order), context.Background(), call.operation, call.body)
		if err != nil || out == nil || out.Status != "refused" || out.Data != nil || len(order) != 0 {
			t.Fatal(name, out, err, order)
		}
	}
}

// List checks the context, the request and the native workspace before it
// refreshes.
func TestBrowseChecksBeforeRefresh(t *testing.T) {
	ctx := context.Background()
	dead, cancel := context.WithCancel(ctx)
	cancel()
	refused := func(err error) bool {
		var failure *workspacect.Failure
		return errors.As(err, &failure) && failure.Code == "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
	}
	order := []string{}
	a := browsing(&browseOwner{}, &order)
	a.Ready = false
	unready, ready := browseCall(t, a, ctx, "", browseBody(t))
	a.Ready = true
	a.Refresh = func(context.Context) error { order = append(order, "refresh"); return workspacect.StoreUnavailable() }
	cancelled, ended := browseCall(t, a, dead, "", browseBody(t))
	// Only the refresh knows whether the root is unknown, so it, and not the
	// route, refuses an ended context.
	if unready == nil || unready.Status != "refused" || unready.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" ||
		cancelled != nil || !refused(ended) || strings.Join(order, ",") != "refresh" {
		t.Fatal(unready, ready, cancelled, ended, order)
	}
	order = []string{}
	a = browsing(&browseOwner{}, &order)
	_, invalid := a.List(ctx, wire.ComputerSettingsListRequest{})
	_, missing := a.List(nil, wire.ComputerSettingsListRequest{Publication: browseReceipt, WorkspaceId: "work", RelativePath: "."})
	// The route's own checks precede the refresh, so their refusal is typed.
	var refusal *publicationsvc.Refusal
	if !refused(invalid) || !refused(missing) || !errors.As(invalid, &refusal) || len(order) != 0 {
		t.Fatal("invalid value refreshed", invalid, missing, order)
	}
}

func TestBrowseStopsAtARefusedRefreshOrSelection(t *testing.T) {
	failed := errors.New("failed")
	order := []string{}
	a := browsing(&browseOwner{}, &order)
	a.Refresh = func(context.Context) error { return failed }
	if out, err := browseCall(t, a, context.Background(), "", browseBody(t)); out != nil || err != failed || len(order) != 0 {
		t.Fatal("refresh", out, err, order)
	}
	a = browsing(&browseOwner{}, &order)
	a.Select = func(context.Context, wire.ComputerAuthorityPublication) (*browsect.Contract, error) {
		return nil, failed
	}
	if out, err := browseCall(t, a, context.Background(), "", browseBody(t)); out != nil || err != failed {
		t.Fatal("selection", out, err)
	}
}

func TestBrowseKeepsTheReadsRefusalCode(t *testing.T) {
	order := []string{}
	a := browsing(&browseOwner{}, &order)
	a.Select = func(context.Context, wire.ComputerAuthorityPublication) (*browsect.Contract, error) {
		return browsect.New(nil), nil
	}
	out, err := browseCall(t, a, context.Background(), "", browseBody(t))
	if err != nil || out == nil || out.Status != "refused" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || out.Data != nil {
		t.Fatal(out, err)
	}
}

// A refusal of the refresh or the selection that claimed nothing is a refused
// outcome: a coded cause keeps its code. The same errors untyped stay unknown.
func TestBrowseDisclosesAnUnclaimedRefusal(t *testing.T) {
	expired := authority.Fail("AUTHORITY_EXPIRED", "computer-approval")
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
				out, err := browseCall(t, a, context.Background(), "", browseBody(t))
				if !typed {
					if out != nil || err != refusal {
						t.Fatal(stage, "unclassified refusal became known", out, err)
					}
					continue
				}
				if err != nil || out == nil || out.Status != "refused" || out.Code != code || out.Data != nil {
					t.Fatal(stage, code, out, err)
				}
			}
		}
	}
}

// An unknown root stays unknown whatever its failure is classified or typed as.
func TestBrowseKeepsAnUncertainRootUnknown(t *testing.T) {
	for name, cause := range map[string]error{
		"classified": authority.Fail("WORKSPACE_REQUEST_CANCELLED", "authority-store"),
		"browse":     &browsect.Failure{Code: "WORKSPACE_NOT_FOUND"},
	} {
		uncertain := &publicationsvc.Uncertain{Cause: cause}
		order := []string{}
		a := browsing(&browseOwner{}, &order)
		a.Refresh = func(context.Context) error { return uncertain }
		if out, err := browseCall(t, a, context.Background(), "", browseBody(t)); out != nil || err != error(uncertain) {
			t.Fatal(name, out, err)
		}
	}
}
