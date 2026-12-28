package settings_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// memory is the settings file in memory. moved replaces what the next reads
// see, as another writer of the file would.
type memory struct {
	saved, moved    *document.Object
	refuses, broken bool
	writes          int
}

func (m *memory) Load() (*document.Object, error) {
	switch {
	case m.broken:
		return nil, errors.New("input/output error")
	case m.moved != nil:
		return m.moved, nil
	}
	return m.saved, nil
}

func (m *memory) Save(next *document.Object, fence repo.DocumentFence) (bool, error) {
	if m.refuses {
		return false, errors.New("disk full")
	}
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
	return repo.DocumentWrite{Publication: settings.DocumentNotWritten}
}

func (m *memory) Fence()      {}
func (m *memory) Room() error { return nil }

// Approved says no approval was ever held: a first run.
func (m *memory) Approved(context.Context) (bool, error) { return false, nil }

// owned is the owner of the document that file holds, before it has read it.
func owned(file *memory) *app.Service {
	return app.New(app.Dependencies{Documents: file, History: file, NewID: func() string { return "00000000-0000-4000-8000-000000000001" }})
}

func TestEveryNeighbourShowsTheOwnersDocument(t *testing.T) {
	ctx := context.Background()
	owner := owned(&memory{})
	current := []func(context.Context) *document.Object{
		app.Starts{Settings: owner}.Current, app.Resumes{Settings: owner}.Current, app.Credentials{Settings: owner}.Current,
		app.Folders{Settings: owner}.Current, app.Authorities{Settings: owner}.Current,
	}
	for i, shown := range current {
		if shown(ctx) != nil {
			t.Fatal(i, "shows a document before the owner read the file")
		}
	}
	if _, err := owner.Initialize(ctx, app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
	for i, shown := range current {
		if got := shown(ctx); got == nil || got.Count("revision") != current[0](ctx).Count("revision") {
			t.Fatal(i, got)
		}
	}
}
