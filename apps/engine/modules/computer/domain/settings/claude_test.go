package settings

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestClaudeChoices(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	first, err := document.Default(id)
	if err != nil {
		t.Fatal(err)
	}
	before := document.File(first)
	if !reflect.DeepEqual(Claude(first), claude.Default()) || !bytes.Equal(before, document.File(first)) {
		t.Fatal("missing choices must stay off and absent")
	}
	value, err := document.Decode([]byte(`{"generation":2,"enabled":true,"folders":[{"workspaceId":"` + id + `","access":"write"}],"commands":"workspace"}`))
	if err != nil {
		t.Fatal(err)
	}
	saved, err := document.Parse(first.With("connectors.claude", value))
	if err != nil {
		t.Fatal(err)
	}
	want := claude.Grant{
		Generation: 2,
		Enabled:    true,
		Folders: []claude.Folder{{
			WorkspaceID: id,
			Access:      authority.WriteAccess,
		}},
		Commands: authority.WorkspaceCommands,
	}
	got := Claude(saved)
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	got.Folders[0].Access = authority.ReadAccess
	if !reflect.DeepEqual(Claude(saved), want) {
		t.Fatal("grant shares its folders with settings")
	}
}
