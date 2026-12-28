package settings

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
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
		ctx := (Changes{Settings: s}).ByOwner(t.Context())
		if !byOwner(ctx) {
			t.Fatal("not the owner's")
		}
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

// memory is the settings file in memory. lose makes a written replacement
// unknown.
type memory struct {
	saved *document.Object
	lose  bool
}

func (m *memory) Load() (*document.Object, error) { return m.saved, nil }

func (m *memory) Save(next *document.Object, _ repo.DocumentFence) (bool, error) {
	m.saved = next
	return true, nil
}

func (m *memory) SaveConditional(_, next *document.Object, fence repo.DocumentFence) repo.DocumentWrite {
	for _, ask := range []func() error{fence.BeforeWrite, fence.BeforePublication} {
		if ask != nil && ask() != nil {
			return repo.DocumentWrite{Publication: repo.DocumentNotWritten}
		}
	}
	m.saved = next
	if m.lose {
		return repo.DocumentWrite{Publication: repo.DocumentUnknown}
	}
	return repo.DocumentWrite{Publication: repo.DocumentCommitted, Document: next}
}

func (m *memory) Fence()      {}
func (m *memory) Room() error { return nil }

// ready is the saved document of a running connector, as the recorded rows
// hold it.
func ready(t *testing.T) *document.Object {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/authority-change-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct{ Cases []struct{ Name, Text string } }
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	for _, c := range table.Cases {
		if c.Name != "document:ready" {
			continue
		}
		value, err := document.Decode([]byte(c.Text))
		if err != nil {
			t.Fatal(err)
		}
		object, _ := value.(*document.Object)
		parsed, err := document.Parse(object)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	t.Fatal("no document")
	return nil
}

func TestTheStoppedDocumentIsOneTurnOfTheSettingsOwner(t *testing.T) {
	for name, row := range map[string]struct {
		current bool
		lose    bool
		status  capability.RecordStatus
	}{
		"written":     {current: true, status: capability.RecordDone},
		"not current": {status: capability.RecordRefused},
		"lost":        {current: true, lose: true, status: capability.RecordUnknown},
	} {
		ctx := context.Background()
		file := &memory{saved: ready(t), lose: row.lose}
		owner := New(Dependencies{Documents: file, NewID: func() string { return "00000000-0000-4000-8000-000000000001" }})
		out := Authorities{Settings: owner}
		if out.Current(ctx) != nil {
			t.Fatal("nothing is shown before the owner read the file")
		}
		if _, err := owner.Initialize(ctx, InitializeCommand{}); err != nil {
			t.Fatal(err)
		}
		before := out.Current(ctx)
		var intent journal.StopSettingsPlan
		recorded, receipt := out.Stop(ctx, capability.StoppedPublication{
			Selection: settings.Selection{EffectID: "effect", ExpectedRevision: before.Count("revision"),
				ExpectedDigest:      settings.DocumentDigest(before),
				ComputerGeneration:  before.Count("computer.generation"),
				ConnectorGeneration: before.Count("connectors.secureMcp.generation"),
				ConsentDigest:       settings.ConsentDigest(before)},
			At:      time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC),
			Admit:   func(_ context.Context, plan journal.StopSettingsPlan) error { intent = plan; return nil },
			Current: func() bool { return row.current },
		})
		if recorded.Status != row.status {
			t.Fatal(name, recorded.Status, recorded.Code)
		}
		if row.status != capability.RecordDone {
			if receipt.EffectID != "" || recorded.Code != "SETTINGS_WRITE_FAILED" {
				t.Fatal(name, receipt, recorded.Code)
			}
			continue
		}
		// The stopped document the desktop wrote over the same one at the same
		// time, as the recorded rows hold its digest.
		const written = "042da07092553cd76d8a39c04a40ffe2ca6c9f62380f18546fcf92516ff444c3"
		if receipt.EffectID != "effect" || receipt.DocumentDigest != intent.NextDigest ||
			receipt.DocumentDigest != written || settings.DocumentDigest(file.saved) != written {
			t.Fatal(name, receipt, intent)
		}
	}
}
