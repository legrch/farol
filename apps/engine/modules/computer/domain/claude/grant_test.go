package claude

import (
	"fmt"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

const (
	firstID  = "00000000-0000-4000-8000-000000000001"
	secondID = "00000000-0000-4000-8000-000000000002"
	otherID  = "00000000-0000-4000-8000-000000000003"
)

func TestGrantValid(t *testing.T) {
	g := Default()
	if g.Generation != 1 || g.Enabled || len(g.Folders) != 0 || g.Commands != authority.NoCommands || !g.Valid() {
		t.Fatal(g)
	}
	g.Generation = 1<<53 - 1
	g.Enabled = true
	g.Commands = authority.WorkspaceCommands
	for i := range 64 {
		g.Folders = append(g.Folders, Folder{fmt.Sprintf("00000000-0000-4000-8000-%012d", i), authority.WriteAccess})
	}
	if !g.Valid() {
		t.Fatal("rejected maximum grant")
	}
	g.Folders = append(g.Folders, Folder{"00000000-0000-4000-8000-000000000064", authority.ReadAccess})
	if g.Valid() {
		t.Fatal("accepted 65 folders")
	}
	a, b := Folder{firstID, authority.ReadAccess}, Folder{secondID, authority.WriteAccess}
	for _, bad := range []Grant{
		{Generation: 0, Commands: authority.NoCommands},
		{Generation: 1 << 53, Commands: authority.NoCommands},
		{Generation: 1, Commands: authority.FullCommands},
		{Generation: 1, Commands: authority.VerificationCommands},
		{Generation: 1, Commands: authority.NoCommands, Folders: []Folder{a, a}},
		{Generation: 1, Commands: authority.NoCommands, Folders: []Folder{b, a}},
		{Generation: 1, Commands: authority.NoCommands, Folders: []Folder{{"bad", authority.ReadAccess}}},
		{Generation: 1, Commands: authority.NoCommands, Folders: []Folder{{firstID, "full"}}},
	} {
		if bad.Valid() {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestSameIgnoresOnlyGeneration(t *testing.T) {
	g := Grant{
		Generation: 1,
		Folders:    []Folder{{firstID, authority.ReadAccess}},
		Commands:   authority.NoCommands,
	}
	next := g
	next.Folders = slices.Clone(g.Folders)
	next.Generation++
	if !g.Same(next) {
		t.Fatal("generation changed the choices")
	}
	next.Folders[0].Access = authority.WriteAccess
	if g.Same(next) {
		t.Fatal("ignored access")
	}
	next = g
	next.Enabled = true
	if g.Same(next) {
		t.Fatal("ignored enabled")
	}
	next = g
	next.Commands = authority.WorkspaceCommands
	if g.Same(next) {
		t.Fatal("ignored commands")
	}
}
