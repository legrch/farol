package workspace

import (
	"context"
	"errors"
	"testing"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestClassifiedFailureRetainsProvenanceAndNeverRetry(t *testing.T) {
	err := failure(&authority.Failure{Code: "AUTHORITY_PATH_DENIED", Source: "owner-restriction", Retry: "later"})
	var out *Failure
	if !errors.As(err, &out) || out.Code != "AUTHORITY_PATH_DENIED" || out.Source != "owner-restriction" || out.Retry != "never" {
		t.Fatalf("wrong classification %v", err)
	}
}
func TestUnknownNativeErrorAndPrivateDiagnosticsCannotEscape(t *testing.T) {
	for _, err := range []error{errors.New("private raw path or environment"), &authority.Failure{Code: "PRIVATE_NATIVE_DETAIL", Source: "native-workspace"}, &authority.Failure{Code: "WORKSPACE_NOT_FOUND", Source: "private-setting"}, nil} {
		converted := failure(err)
		var out *Failure
		if !errors.As(converted, &out) || out.Code != "WORKSPACE_HELPER_FAILED" || out.Source != "native-workspace" || out.Retry != "never" {
			t.Fatalf("unsafe error %v", converted)
		}
	}
}

func TestPathDiagnosticAllowsOnlyBoundedPairs(t *testing.T) {
	for _, tc := range []struct{ code, source, stage, reason, wantStage, wantReason string }{
		{"WORKSPACE_PATH_REFUSED", "native-workspace", "policy", "policy_denied", "policy", "policy_denied"},
		{"WORKSPACE_PATH_REFUSED", "native-workspace", "target", "hardlink_not_supported", "target", "hardlink_not_supported"},
		{"WORKSPACE_PATH_REFUSED", "native-workspace", "target", "/private/secret", "", ""},
		{"WORKSPACE_PATH_REFUSED", "native-workspace", "policy", "unsafe_root", "", ""},
		{"WORKSPACE_PATH_REFUSED", "task-grant", "policy", "policy_denied", "", ""},
		{"WORKSPACE_NOT_FOUND", "native-workspace", "policy", "policy_denied", "", ""},
	} {
		out := failure(&authority.Failure{Code: tc.code, Source: tc.source, Stage: tc.stage, Reason: tc.reason}).(*Failure)
		if out.Stage != tc.wantStage || out.Reason != tc.wantReason || out.Retry != "never" {
			t.Fatalf("unsafe or lost diagnostic: %+v", out)
		}
	}
}

func TestStoreUnavailableNamesTheStoreAndNeverRetry(t *testing.T) {
	var out *Failure
	if err := StoreUnavailable(); !errors.As(err, &out) || *out != (Failure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", Source: "authority-store", Retry: "never"}) {
		t.Fatalf("wrong store failure %#v", out)
	}
	if StoreUnavailable() == StoreUnavailable() {
		t.Fatal("each failure must be its own value")
	}
}

func TestRefusalIsTheBoundaryFailure(t *testing.T) {
	var out *Failure
	if err := Refusal(authority.Fail("WORKSPACE_ROOT_CHANGED", "native-workspace")); !errors.As(err, &out) || *out != (Failure{Code: "WORKSPACE_ROOT_CHANGED", Source: "native-workspace", Retry: "never"}) {
		t.Fatal(err)
	}
	if err := Refusal(errors.New("private")); !errors.As(err, &out) || out.Code != "WORKSPACE_HELPER_FAILED" {
		t.Fatal(err)
	}
}

// held keeps the query each call gave and the results it answers with.
type held struct {
	workspaces
	read  *workspacesvc.ReadResult
	query workspacesvc.ReadQuery
	list  *workspacesvc.ListResult
}

func (h *held) Read(_ context.Context, query workspacesvc.ReadQuery) (*workspacesvc.ReadResult, error) {
	h.query = query
	return h.read, nil
}

func (h *held) List(context.Context, workspacesvc.ListQuery) (*workspacesvc.ListResult, error) {
	return h.list, nil
}

func TestCallerValuesStayApartFromWhatTheServiceHolds(t *testing.T) {
	next := uint64(2)
	owner := &held{
		read: &workspacesvc.ReadResult{Page: &workspacesvc.Page{NextOffset: &next}},
		list: &workspacesvc.ListResult{Entries: []string{"kept"}},
	}
	requested := &Range{Offset: 1, Length: 1}
	read, err := New(owner).Read(context.Background(), ReadRequest{Range: requested})
	if err != nil {
		t.Fatal(err)
	}
	requested.Offset, requested.Length = 9, 9
	if owner.query.Range == nil || *owner.query.Range != (workspacesvc.Range{Offset: 1, Length: 1}) {
		t.Fatalf("held range %+v", owner.query.Range)
	}
	*read.Page.NextOffset = 9
	list, err := New(owner).List(context.Background(), ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	list.Entries[0] = "changed"
	if next != 2 || owner.list.Entries[0] != "kept" {
		t.Fatal("caller changed the held results", next, owner.list.Entries)
	}
}

// An absent service still refuses what the service refuses before it needs a
// dependency.
func TestAbsentServiceKeepsItsEarlyRefusals(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]*Contract{"zero": {}, "nil": New(nil), "typed nil": New((*workspacesvc.Service)(nil))} {
		t.Run(name, func(t *testing.T) {
			var out *Failure
			if _, err := c.Search(context.Background(), SearchRequest{}); !errors.As(err, &out) || out.Code != "WORKSPACE_INVALID_REQUEST" {
				t.Fatalf("search = %v", err)
			}
			if _, err := c.List(cancelled, ListRequest{}); !errors.As(err, &out) || out.Code != "WORKSPACE_REQUEST_CANCELLED" {
				t.Fatalf("list = %v", err)
			}
		})
	}
}
