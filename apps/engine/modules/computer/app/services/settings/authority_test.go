package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The owner of the authority has a change of the document made once, and is told
// what the document's owner said of it.
func TestAnAppliedChangeAnswersAsItsOwnerDid(t *testing.T) {
	s, w := open(t, verified(t))
	changes := Changes{Settings: s}
	revision := uint64(1)
	apply, err := changes.Applied(capability.AuthorityChange{Kind: "rename", Revision: &revision, Input: []byte(`{"name":"Desk"}`)})
	if err != nil || w.order() != "" {
		t.Fatal("asked before it was admitted", err)
	}
	got, err := apply(t.Context())
	if err != nil || got.Status != capability.RecordDone || got.Document.Text("computer.name") != "Desk" {
		t.Fatal(got, err)
	}
	// The same revision is gone.
	if got, err = apply(t.Context()); err != nil || got.Status != capability.RecordRefused || got.Code == "" {
		t.Fatal(got, err)
	}
	apply, err = changes.Applied(capability.AuthorityChange{Kind: "rename", Input: []byte(`{"name":"Other"}`)})
	if err != nil {
		t.Fatal(err)
	}
	w.submit = errPort
	if got, err := apply(t.Context()); err != nil || got.Status != capability.RecordUnknown || got.Code != "SETTINGS_WRITE_FAILED" {
		t.Fatal(got, err)
	}
	for _, odd := range []capability.AuthorityChange{
		{Kind: "rename", Input: []byte(`{"name":""}`)}, {Kind: "none", Input: []byte(`{}`)},
		{Kind: "recordCredential", Input: []byte(`{"credential":"stored"}`)},
	} {
		if apply, err := changes.Applied(odd); err == nil || apply != nil {
			t.Error(odd.Kind, "is read as a change of the authority")
		}
	}
}

// A change that is announced and then not made is taken back, and one that takes
// something away and may have been made stays held.
func TestAnAnnouncedChangeIsTakenBack(t *testing.T) {
	narrowing := capability.AuthorityChange{Kind: "exclude", Input: []byte(`{"workspaceId":"` + folderID + `","excludedPaths":["/a/b"]}`)}
	for name, row := range map[string]struct {
		change  capability.AuthorityChange
		refused bool
		marked  bool
	}{
		"refused":      {narrowing, true, false},
		"unknown":      {narrowing, false, true},
		"not a change": {capability.AuthorityChange{Kind: "rename", Input: []byte(`{"name":""}`)}, false, false},
	} {
		s, w := open(t, verified(t))
		ctx := ByOwner(t.Context())
		unmade := (Changes{Settings: s}).Announced(row.change)(ctx)
		unmade(row.refused)
		if marked := len(w.mark.held.Reductions) > 0 || w.mark.held.Unknown; marked != row.marked {
			t.Errorf("%s: %+v", name, w.mark.held)
		}
	}
}

// A change changes nothing only over a document that the file is known to have.
func TestWhatLeavesTheSettingsAsTheyAre(t *testing.T) {
	const other = `{"failure":"unsupported","selectedPath":"/y/codex","canonicalPath":"/y/codex"}`
	revision := uint64(1)
	for name, row := range map[string]struct {
		saved     *document.Object
		unread    bool
		input     string
		revision  *uint64
		unchanged bool
	}{
		"another file":             {handedOver(t), false, other, nil, true},
		"the saved file":           {handedOver(t), false, `{"failure":"unsupported","selectedPath":"/x/codex"}`, nil, false},
		"a link to the saved file": {handedOver(t), false, `{"failure":"unsupported","selectedPath":"/y/link","canonicalPath":"/x/codex"}`, nil, false},
		"no saved Codex":           {handedOver(t).With("nativeHosts.codex", nil), false, other, nil, false},
		"a file not read back":     {handedOver(t), true, other, nil, false},
		"no document":              {nil, false, other, nil, false},
		"an input that is none":    {handedOver(t), false, `{"failure":"else"}`, nil, false},
		"asked over a revision":    {handedOver(t), false, other, &revision, false},
	} {
		s := New(Dependencies{})
		s.held, s.unread = row.saved, row.unread
		s.mark()
		got := Changes{Settings: s}.Unchanged(t.Context(), capability.AuthorityChange{Kind: "codexHostFailure", Now: "2026-12-23T00:00:00.000Z",
			Input: []byte(row.input), Revision: row.revision})
		if got != row.unchanged {
			t.Error(name, got)
		}
	}
}
