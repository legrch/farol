package settings

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

func read(t *testing.T, raw string) *document.Object {
	t.Helper()
	value, err := document.Decode([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	object, ok := value.(*document.Object)
	if !ok {
		t.Fatal(raw)
	}
	return object
}

// The pairs of documents the desktop judged, one for every branch of its rule.
func TestOwnRefreshAnswersLikeTheDesktop(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../tests/fixtures/connector-resume-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct {
			Name, Op string
			Own      bool
			Input    struct {
				Before, After        json.RawMessage
				WorkspaceID, BuildID string
			}
		}
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	ran, admitted := 0, 0
	for _, row := range table.Cases {
		if row.Op != "own" {
			continue
		}
		ran++
		if row.Own {
			admitted++
		}
		t.Run(row.Name, func(t *testing.T) {
			got := OwnRefresh(read(t, string(row.Input.Before)), read(t, string(row.Input.After)),
				row.Input.WorkspaceID, row.Input.BuildID)
			if got != row.Own {
				t.Fatalf("own = %v", got)
			}
		})
	}
	if ran < 100 || admitted == 0 || admitted == ran {
		t.Fatalf("%d rows, %d admitted", ran, admitted)
	}
}

func TestRestorableReadsWhatAResumeAsks(t *testing.T) {
	saved, err := Restorable(read(t, `{"revision":4,"nativeHosts":{"taskRoute":null},
		"computer":{"generation":2,"workspaces":[],"pendingEdit":null},
		"setup":{"computer":{"reachable":"reachable","outcomeUnknown":false,"verified":null},"connect":{}},
		"connectors":{"secureMcp":{"generation":3}}}`))
	if err != nil || saved.TaskRoute || saved.PendingEdit || saved.ComputerUnknown ||
		saved.ComputerReachable != connector.Reachable || saved.Settings.Revision != 4 ||
		saved.Settings.Computer.Generation != 2 || saved.Settings.Connector.Generation != 3 {
		t.Fatalf("%+v %v", saved, err)
	}
	held, err := Restorable(read(t, `{"nativeHosts":{"taskRoute":{}},"computer":{"pendingEdit":{}},
		"setup":{"computer":{"outcomeUnknown":true}}}`))
	if err != nil || !held.TaskRoute || !held.PendingEdit || !held.ComputerUnknown {
		t.Fatalf("%+v %v", held, err)
	}
}

func TestADocumentThatCannotBeReadIsNoRefresh(t *testing.T) {
	broken, whole := read(t, `{"revision":"one"}`), read(t, `{"revision":1}`)
	if _, err := Restorable(broken); err == nil {
		t.Fatal("read")
	}
	if OwnRefresh(broken, whole, "a", "b") || OwnRefresh(whole, broken, "a", "b") {
		t.Fatal("admitted")
	}
}

func TestFoldersAreTheComputerSection(t *testing.T) {
	computer, err := Folders(read(t, `{"computer":{"generation":7,"workspaces":[{"workspaceId":"a","root":"/a",
		"rootIdentity":{"device":"1","inode":"2"}}]},"setup":{"computer":{}}}`))
	if err != nil || computer.Generation != 7 || len(computer.Workspaces) != 1 || computer.Workspaces[0].RootIdentity == nil {
		t.Fatalf("%+v %v", computer, err)
	}
}

func TestReverifiedChoosesABoundFolder(t *testing.T) {
	folder := func(id string, access string, checked, bound bool) snapshot.Workspace {
		out := snapshot.Workspace{WorkspaceID: id}
		out.Access = authority.Access(access)
		if checked {
			out.AccessCheck = &snapshot.AccessCheck{}
		}
		if bound {
			out.RootIdentity = &authority.RootIdentity{Device: "1", Inode: "2"}
		}
		return out
	}
	for _, row := range []struct {
		name, written, want string
		folders             []snapshot.Workspace
	}{
		{"none", "", "", nil},
		{"an unbound folder is never chosen", "a", "", []snapshot.Workspace{folder("a", "write", true, false)}},
		{"the written folder first", "a", "a", []snapshot.Workspace{folder("b", "write", true, true), folder("a", "read", false, true)}},
		{"then a checked one", "", "b", []snapshot.Workspace{folder("a", "write", false, true), folder("b", "read", true, true)}},
		{"then a writable one", "", "b", []snapshot.Workspace{folder("a", "read", true, true), folder("b", "write", true, true)}},
		{"the first of equals", "", "a", []snapshot.Workspace{folder("a", "write", true, true), folder("b", "write", true, true)}},
		{"a written folder that left", "gone", "a", []snapshot.Workspace{folder("a", "read", false, true)}},
	} {
		got, ok := Reverified(row.folders, row.written)
		if ok != (row.want != "") || got.WorkspaceID != row.want {
			t.Errorf("%s: %q %v", row.name, got.WorkspaceID, ok)
		}
	}
}
