package intent

import (
	"errors"
	"reflect"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestPolicyNarrowsAnApprovalToReading(t *testing.T) {
	w := newWorld(t)
	approval := w.approval()
	approval.Capabilities = []authority.Capability{authority.Write, authority.Read, authority.List}
	approval.Workspaces[0].Access = authority.WriteAccess
	approval.Workspaces = append(approval.Workspaces, authority.ApprovedWorkspace{WorkspaceID: "more", Root: "/more"})
	approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "secret"}, {WorkspaceID: "more", Path: "other"}}
	valid := func(id string) bool { return id != "" }
	unavailable := func() error { return errRoot }
	for _, files := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		approval.FilePolicy = files
		got, err := narrow(approval, []string{"work"}, valid, unavailable)
		want := authority.Policy{FilePolicy: approval.FilePolicy, Capabilities: []authority.Capability{authority.List, authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: approval.ExpiresAt,
			Workspaces:    []authority.Scope{{WorkspaceID: "work", Root: "/disposable", Mode: authority.Subtree, Access: authority.ReadAccess}},
			ExcludedPaths: []authority.Exclusion{{WorkspaceID: "work", Path: "secret"}}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatal(files, got, err)
		}
	}
	var err error
	many := make([]string, 33)
	for i := range many {
		many[i] = strconv.Itoa(i)
		approval.Workspaces = append(approval.Workspaces, authority.ApprovedWorkspace{WorkspaceID: many[i]})
	}
	if _, err = narrow(approval, many[:32], valid, unavailable); err != nil {
		t.Fatal(err)
	}
	for name, ids := range map[string][]string{"none": nil, "many": many, "invalid": {""}, "duplicate": {"work", "work"}, "unapproved": {"absent"}} {
		if _, err = narrow(approval, ids, valid, unavailable); !errors.Is(err, errRoot) {
			t.Fatal(name, err)
		}
	}
	for _, missing := range []authority.Capability{authority.List, authority.Read} {
		approval.Capabilities = []authority.Capability{missing}
		if _, err = narrow(approval, []string{"work"}, valid, unavailable); !errors.Is(err, errRoot) {
			t.Fatal("capability", missing, err)
		}
	}
}
