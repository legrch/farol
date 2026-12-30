package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// A change without an answer is compared with the saved document: what was saved
// is held for nobody, and what was not is held until he settles it. Nothing
// is written for it.
func TestAChangeWithoutAnAnswerIsComparedWithTheFile(t *testing.T) {
	remove := rules.Ruled(func(s rules.State) (rules.Delta, error) { return rules.Remove(s, folderID) })
	readOnly := rules.Ruled(func(s rules.State) (rules.Delta, error) { return rules.SetAccess(s, folderID, authority.ReadAccess) })
	saved := func(change rules.Change, d *document.Object) *document.Object {
		next, err := change(d)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	writable := saved(allowing("write"), verified(t))
	proven := saved(rules.RecordHost(provenCodex(t), "2026-10-04T09:00:00.000Z"), verified(t))
	for name, row := range map[string]struct {
		file   *document.Object
		change rules.Change
		held   bool
	}{
		"a removal that was saved":        {saved(remove, verified(t)), remove, false},
		"a removal that was not":          {verified(t), remove, true},
		"read only that was saved":        {verified(t), readOnly, false},
		"read only that was not":          {writable, readOnly, true},
		"a change that gives access":      {verified(t), allowing("write"), false},
		"a Codex that was refused":        {proven, codexAt("/y/codex"), false},
		"a change that cannot be decided": {verified(t), func(*document.Object) (*document.Object, error) { return nil, errPort }, true},
	} {
		s, w := open(t, row.file)
		inherit(t, s, WithholdCommand{Changes: []rules.Change{row.change}})
		got, err := s.Publish(t.Context(), PublishCommand{})
		if err != nil || got.Withheld != row.held || w.served == row.held || !document.Same(w.file, row.file) {
			t.Error(name, got, w.served, err)
		}
		if row.held && w.order() != "withdraw" {
			t.Error(name, "what the last engine published was not withdrawn")
		}
	}
	// The change made again ends it, and so does the owner's word for the file.
	for name, command := range map[string]ChangeCommand{
		"again": {Rule: remove},
		"kept":  {Rule: func(d *document.Object) (*document.Object, error) { return d, nil }, SkipUnchanged: true, Keep: true},
	} {
		s, w := open(t, verified(t))
		inherit(t, s, WithholdCommand{Changes: []rules.Change{remove}})
		if got := owned(t, s, command); got.Status != Done || got.Withheld || !w.served {
			t.Error(name, got.Status, got.Code, got.Withheld, w.served)
		}
	}
	// A file that cannot be read says nothing about the change.
	s, w := open(t, verified(t))
	s.unread, w.loads = true, 1
	inherit(t, s, WithholdCommand{Changes: []rules.Change{remove}})
	if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || !got.Withheld || w.served {
		t.Error("an unread file", got, err)
	}
}
