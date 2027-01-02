package settings_test

import (
	"context"
	"errors"
	"testing"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

// memory is the settings file in memory. moved replaces what the next reads
// see, as another writer of the file would.
type memory struct {
	saved   *document.Object
	moved   *document.Object
	refuses bool
	broken  bool
	writes  int
}

func (m *memory) LoadDocument() (*document.Object, error) {
	switch {
	case m.broken:
		return nil, errors.New("input/output error")
	case m.moved != nil:
		return m.moved, nil
	}
	return m.saved, nil
}

func (m *memory) SaveDocument(p repoport.SaveDocumentParams) (bool, error) {
	if m.refuses {
		return false, errors.New("disk full")
	}
	for _, check := range []func() error{p.Fence.BeforeWrite, p.Fence.BeforePublication} {
		if check != nil {
			if err := check(); err != nil {
				return false, err
			}
		}
	}
	m.saved, m.writes = p.Document, m.writes+1
	return true, nil
}

func (m *memory) ReplaceDocument(repoport.ReplaceDocumentParams) repoport.DocumentWrite {
	return repoport.DocumentWrite{Written: document.NotWritten}
}

func (m *memory) FenceDocument()   {}
func (m *memory) CheckRoom() error { return nil }

// HasApproval says no approval was ever held: a first run.
func (m *memory) HasApproval(context.Context) (bool, error) { return false, nil }

// owned is the owner of the document that file holds, before it has read it.
func owned(file *memory) *settingscap.Capability {
	return settingscap.New(settingsfixture.Complete(settingscap.Deps{
		Documents: file,
		History:   file,
		IDs:       freshIDs(func() string { return "00000000-0000-4000-8000-000000000001" }),
	}))
}

func TestEveryNeighbourShowsTheOwnersDocument(t *testing.T) {
	ctx := context.Background()
	owner := owned(&memory{})
	if owner.Current(ctx) != nil {
		t.Fatal("shows a document before the owner read the file")
	}
	owner.Initialize(ctx, false)
	if got := owner.Current(ctx); got == nil || got.Count("revision") != owner.Snapshot(ctx).Document.Count("revision") {
		t.Fatal(got)
	}
}
