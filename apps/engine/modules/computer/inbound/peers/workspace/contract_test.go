package workspace

import (
	"context"
	"errors"
	"testing"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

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
			var out *workspace.Failure
			if _, err := c.Search(context.Background(), SearchRequest{}); !errors.As(err, &out) || out.Code != "WORKSPACE_INVALID_REQUEST" {
				t.Fatalf("search = %v", err)
			}
			if _, err := c.List(cancelled, ListRequest{}); !errors.As(err, &out) || out.Code != "WORKSPACE_REQUEST_CANCELLED" {
				t.Fatalf("list = %v", err)
			}
		})
	}
}
