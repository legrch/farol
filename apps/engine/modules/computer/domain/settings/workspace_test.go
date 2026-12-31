package settings

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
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
	named := authority.RootIdentity{Device: "1", Inode: "2"}
	d, err := Add(State{}, AddCommand{WorkspaceID: "new", Root: "/new", Access: authority.ReadAccess, Home: "/home/owner", RootIdentity: &named})
	if err != nil {
		t.Fatal(err)
	}
	named.Inode = "9"
	if d.Added.RootIdentity.Inode != "2" {
		t.Fatal("the answer aliases the caller's identity")
	}
}

func TestARefusalCarriesNoChange(t *testing.T) {
	d, err := Remove(bound(3), "absent")
	if !errors.Is(err, domain.ErrFolderMissing) || d.Revision != nil || d.Removed != "" {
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
		if d, err := add(full, "/new"); !errors.Is(err, domain.ErrFoldersFull) || d.Revision != nil {
			t.Fatal(len(full), d, err)
		}
		if d, err := add(full, "/w0"); err != nil || d.Added != nil {
			t.Fatal("a folder of the list", d, err)
		}
	}
}

// A publication holds 32 excluded paths in all, so no change makes more. A list
// may still shrink, or keep its length, while the document holds more.
func TestExclusionsAreBoundedInAll(t *testing.T) {
	paths := func(root string, n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("%s/p%d", root, i)
		}
		return out
	}
	exclude := func(mine, others, asked int) (Delta, error) {
		state := State{Computer: snapshot.Computer{Workspaces: []snapshot.Workspace{
			{WorkspaceID: "a", Root: "/a", ExcludedPaths: paths("/a", mine)},
			{WorkspaceID: "b", Root: "/b", ExcludedPaths: paths("/b", others)},
		}}}
		return Exclude(state, "a", paths("/a", asked))
	}
	for name, row := range map[string]struct {
		mine, others, asked int
		refused             bool
	}{
		"up to the limit":                 {0, 20, 12, false},
		"past the limit":                  {0, 20, 13, true},
		"one folder alone":                {0, 0, 32, false},
		"grown past the limit":            {12, 20, 13, true},
		"shrunk while still over it":      {12, 30, 11, false},
		"as long as before while over it": {12, 30, 12, false},
		"grown while over it":             {1, 32, 2, true},
	} {
		if _, err := exclude(row.mine, row.others, row.asked); errors.Is(err, domain.ErrSettingsInput) != row.refused || !row.refused && err != nil {
			t.Error(name, err)
		}
	}
}

// An older profile may hold a folder without its identity. Binding it, by a
// bind or by the owner's verification, adds it to what is served, so both are
// held to the limits of a publication.
func TestAFolderIsNotBoundPastWhatAPublicationHolds(t *testing.T) {
	named := authority.RootIdentity{Device: "1", Inode: "2"}
	paths := func(n int) []string {
		return slices.Repeat([]string{"/p"}, n)
	}
	for name, row := range map[string]struct {
		// bound folders, the excluded paths of the first, and those of the
		// folder without identity.
		bound, others, own int
		want               error
	}{
		"the last place":                     {31, 0, 0, nil},
		"a full list":                        {32, 0, 0, domain.ErrFoldersFull},
		"an over-long list":                  {40, 0, 0, domain.ErrFoldersFull},
		"exclusions up to the limit":         {1, 30, 2, nil},
		"exclusions past the limit":          {1, 30, 3, domain.ErrSettingsInput},
		"a folder that adds none while over": {1, 40, 0, nil},
		"a folder that adds some while over": {1, 40, 1, domain.ErrSettingsInput},
	} {
		folders := make([]snapshot.Workspace, row.bound)
		for i := range folders {
			folders[i] = snapshot.Workspace{WorkspaceID: fmt.Sprint("w", i), Root: fmt.Sprint("/w", i), RootIdentity: &named}
		}
		folders[0].ExcludedPaths = paths(row.others)
		folders = append(folders, snapshot.Workspace{WorkspaceID: "old", Root: "/old", ExcludedPaths: paths(row.own)})
		state := State{Computer: snapshot.Computer{Workspaces: folders}}
		_, bind := Bind(state, BindCommand{WorkspaceID: "old", ExpectedRoot: "/old", RootIdentity: named})
		_, verify := Verify(state, VerifyCommand{WorkspaceID: "old", RootIdentity: named})
		if bind != row.want || verify != row.want {
			t.Error(name, bind, verify)
		}
		// A folder that is bound already is judged as before.
		if _, err := Verify(state, VerifyCommand{WorkspaceID: "w0", RootIdentity: named}); err != nil {
			t.Error(name, "a bound folder", err)
		}
	}
}

func TestHistoryNeedsExplicitApprovalAfterChangingCommands(t *testing.T) {
	for _, commands := range []authority.Commands{authority.NoCommands, authority.VerificationCommands, authority.WorkspaceCommands, authority.FullCommands} {
		for _, generation := range []uint64{2, 3} {
			state := bound(generation)
			state.Computer.Commands = commands
			d, err := SetHistory(state, "work", true)
			want := generation == state.Computer.Generation && (commands == authority.WorkspaceCommands || commands == authority.FullCommands)
			if want {
				if err != nil || len(d.Folders) != 1 || d.Folders[0].GitHistoryApproved == nil || !*d.Folders[0].GitHistoryApproved {
					t.Fatal(commands, generation, d, err)
				}
			} else if !errors.Is(err, domain.ErrSettingsInput) || d.Revision != nil {
				t.Fatal(commands, generation, d, err)
			}
		}
	}
}

func TestOnlyAVerifiedFolderIsUsableAndWritable(t *testing.T) {
	id := "w"
	state := State{Computer: snapshot.Computer{Generation: 3, Workspaces: []snapshot.Workspace{
		{WorkspaceID: id, Access: authority.WriteAccess, RootIdentity: &authority.RootIdentity{Device: "1", Inode: "2"}}}}}
	if _, code := state.Usable("other"); code != folder.CodeNotFound {
		t.Fatal(code)
	}
	if _, code := state.Usable(id); code != folder.CodeUnverified || state.Unready(id, 3) != folder.CodeUnverified {
		t.Fatal(code)
	}
	state.Step.Verified = &snapshot.Verification{WorkspaceID: &id, ConfigRevision: 3}
	if found, code := state.Usable(id); code != "" || found.WorkspaceID != id || state.Unready(id, 3) != "" {
		t.Fatal(code)
	}
	if state.Unready(id, 4) != folder.CodeUnverified || state.Unready("other", 3) != folder.CodeUnverified {
		t.Fatal("a moved approval is writable")
	}
	state.Computer.Workspaces[0].Access = authority.ReadAccess
	if state.Unready(id, 3) != folder.CodeUnverified {
		t.Fatal("a read-only folder is writable")
	}
}
