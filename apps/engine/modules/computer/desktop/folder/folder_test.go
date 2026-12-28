package folder

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

const folderA = "00000000-0000-4000-8000-000000000001"

// memory is the settings file in memory.
type memory struct {
	saved  *document.Object
	writes int
}

func (m *memory) Load() (*document.Object, error) { return m.saved, nil }

func (m *memory) Save(next *document.Object, fence repo.DocumentFence) (bool, error) {
	for _, check := range []func() error{fence.BeforeWrite, fence.BeforePublication} {
		if check != nil {
			if err := check(); err != nil {
				return false, err
			}
		}
	}
	m.saved, m.writes = next, m.writes+1
	return true, nil
}

func (m *memory) SaveConditional(_, _ *document.Object, _ repo.DocumentFence) repo.DocumentWrite {
	return repo.DocumentWrite{Publication: repo.DocumentNotWritten}
}

func (m *memory) Fence()      {}
func (m *memory) Room() error { return nil }

// records is the folders' record over the owner of one document of the recorded rows.
func records(t *testing.T, name string) (app.Folders, *memory) {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../tests/fixtures/folder-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct{ Name, Document string }
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	file := &memory{}
	for _, one := range table.Cases {
		if one.Name == "document:"+name {
			value, err := document.Decode([]byte(one.Document))
			if err != nil {
				t.Fatal(err)
			}
			file.saved, _ = value.(*document.Object)
		}
	}
	owner := app.New(app.Dependencies{Documents: file, NewID: func() string { return folderA }})
	out := app.Folders{Settings: owner}
	if out.Current(context.Background()) != nil {
		t.Fatal("nothing is shown before the owner read the file")
	}
	if _, err := owner.Initialize(context.Background(), app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
	return out, file
}
