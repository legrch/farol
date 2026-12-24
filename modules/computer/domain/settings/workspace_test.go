package settings

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/snapshot"
)

func TestAddDoesNotWriteIntoTheSavedList(t *testing.T) {
	saved := make([]snapshot.Workspace, 1, 2)
	saved[0] = snapshot.Workspace{WorkspaceID: "work", Root: "/work"}
	state := State{Computer: snapshot.Computer{Workspaces: saved}}
	d, err := Add(state, AddCommand{WorkspaceID: "new", Root: "/new", Access: authority.ReadAccess, Home: "/home/owner"})
	if err != nil || d.Added == nil || d.Added.WorkspaceID != "new" {
		t.Fatal(d, err)
	}
	if saved[:2][1].WorkspaceID != "" {
		t.Fatal("the saved list's spare capacity was written")
	}
}

func TestExcludeKeepsItsOwnCopy(t *testing.T) {
	state := bound(3)
	paths := []string{"/work/private"}
	d, err := Exclude(state, "work", paths)
	if err != nil {
		t.Fatal(err)
	}
	paths[0] = "/elsewhere"
	if (*d.Folders[0].ExcludedPaths)[0] != "/work/private" {
		t.Fatal("the answer aliases the caller's list")
	}
}

func TestAddKeepsItsOwnIdentity(t *testing.T) {
	identity := authority.RootIdentity{Device: "1", Inode: "2"}
	d, err := Add(State{}, AddCommand{WorkspaceID: "new", Root: "/new", Access: authority.ReadAccess, Home: "/home/owner", RootIdentity: &identity})
	if err != nil {
		t.Fatal(err)
	}
	identity.Inode = "9"
	if d.Added.RootIdentity.Inode != "2" {
		t.Fatal("the answer aliases the caller's identity")
	}
}

func TestARefusalCarriesNoChange(t *testing.T) {
	d, err := Remove(bound(3), "absent")
	if !errors.Is(err, FolderMissing) || d.Revision != nil || d.Removed != "" {
		t.Fatal(d, err)
	}
}

// A publication serves 32 folders, so no add makes a longer list. A folder that
// is already in it is still added without a change.
func TestAFullListOfFoldersRefusesAnother(t *testing.T) {
	saved := make([]snapshot.Workspace, authority.ApprovedWorkspaces)
	for i := range saved {
		saved[i] = snapshot.Workspace{WorkspaceID: fmt.Sprint("w", i), Root: fmt.Sprint("/w", i)}
	}
	add := func(folders []snapshot.Workspace, root string) (Delta, error) {
		return Add(State{Computer: snapshot.Computer{Workspaces: folders}},
			AddCommand{WorkspaceID: "new", Root: root, Access: authority.ReadAccess, Home: "/home/owner"})
	}
	if d, err := add(saved[1:], "/new"); err != nil || d.Added == nil {
		t.Fatal("the last place was refused", err)
	}
	for _, full := range [][]snapshot.Workspace{saved, append(slices.Clone(saved), snapshot.Workspace{WorkspaceID: "more", Root: "/more"})} {
		if d, err := add(full, "/new"); !errors.Is(err, InputInvalid) || d.Revision != nil {
			t.Fatal(len(full), d, err)
		}
		if d, err := add(full, "/w0"); err != nil || d.Added != nil {
			t.Fatal("a folder of the list", d, err)
		}
	}
}
