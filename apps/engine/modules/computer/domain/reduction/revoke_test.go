package reduction

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/tests/support/documentfixture"
)

// Every change of the holds answers a new value: the one before stays as it was.
func TestHoldsNeverChangeTheValueBefore(t *testing.T) {
	d := documentfixture.Rich(t)
	read := documentfixture.Refolded(d, "access", "read")
	taken := Taken(d, read)
	first := Holds{}.With(taken, false)
	owned := first.With(taken, true)
	two := owned.With(Reduction{}, false)
	for name, row := range map[string]struct {
		got  bool
		want bool
	}{
		"zero holds nothing":            {(Holds{}).None(), true},
		"one is held":                   {first.None(), false},
		"a record is not the owner's":   {first.Owned(taken), false},
		"the owner's word is added":     {owned.Owned(taken), true},
		"the same is held once":         {len(owned.reductions) == 1, true},
		"another is held beside it":     {len(two.reductions) == 2 && len(owned.reductions) == 1, true},
		"saved ends it":                 {owned.After(read).None(), true},
		"the old value keeps it":        {owned.None(), false},
		"one not known never ends":      {len(two.After(read).reductions) == 1, true},
		"the file still gives it back":  {owned.Covered(d), false},
		"a lowered file covers nothing": {owned.Covered(read), true},
	} {
		if row.got != row.want {
			t.Error(name)
		}
	}
}

func TestOnlyWhatWasChosenNamesWhatItWasAskedOver(t *testing.T) {
	d := documentfixture.Rich(t)
	read := documentfixture.Refolded(d, "access", "read")
	if got := Taken(d, read); got.Before != d || got.Lowered != read {
		t.Error("a choice")
	}
	if got := Taken(d, d); got.Before != nil || got.Lowered != d {
		t.Error("no choice")
	}
}

func TestWhatWasTakenStaysTakenOverTheNextDocument(t *testing.T) {
	d := documentfixture.Rich(t)
	read := documentfixture.Refolded(d, "access", "read")
	lost := Holds{}.With(Reduction{Lowered: read}, false)
	next := d.With("computer.name", "Desk")
	if got := lost.Rebased(d, next).reductions[0].Lowered; got.Text("computer.name") != "Desk" || lost.reductions[0].Lowered != read {
		t.Error("not rebased", string(document.Compact(got)))
	}
	named := Holds{}.With(Taken(d, read), false)
	if got := named.Rebased(d, next).reductions[0].Lowered; got != read {
		t.Error("one that names what was taken moved")
	}
}

func TestTheMarkHoldsWhatTheOwnerTookAndWhatIsAnnounced(t *testing.T) {
	d := documentfixture.Rich(t)
	read, none := Taken(d, documentfixture.Refolded(d, "access", "read")), Taken(d, d.With("computer.commands", "none"))
	held := Holds{}.With(read, true).With(none, false)
	for name, row := range map[string]struct {
		holds     Holds
		announced *Reduction
		count     int
		unknown   bool
	}{
		"nothing":                     {Holds{}, nil, 0, false},
		"the owner's alone":           {held, nil, 1, false},
		"with the announced one":      {held, &none, 2, false},
		"the announced one held once": {held, &read, 1, false},
		"one nobody knows":            {held.With(Reduction{}, true), nil, 1, true},
	} {
		got := row.holds.Marked(row.announced)
		if len(got.Reductions) != row.count || got.Unknown != row.unknown {
			t.Error(name, len(got.Reductions), got.Unknown)
		}
	}
}

func TestTheOneFolderThatStaysIsNamed(t *testing.T) {
	d := documentfixture.Rich(t)
	removed := Holds{}.With(Taken(d, d.With("computer.workspaces", []any{})), true)
	writing := Holds{}.With(Taken(d, documentfixture.Refolded(d, "access", "read")), true)
	if got := removed.Stays(d); got == nil || got.Allowed != "folder" || got.Folder == "" {
		t.Error("folder", got)
	}
	if got := writing.Stays(d); got == nil || got.Allowed != "writing" {
		t.Error("writing", got)
	}
	if got := writing.With(Reduction{}, true).Stays(d); got != nil {
		t.Error("nobody can name it", got)
	}
	if got := (Holds{}).Stays(d); got != nil {
		t.Error("nothing is held", got)
	}
}

func TestAccessStaysAreTheSameByWhatTheyName(t *testing.T) {
	a := &AccessStays{"folder", "a"}
	for name, row := range map[string]struct {
		one   *AccessStays
		other *AccessStays
		same  bool
	}{
		"neither":      {nil, nil, true},
		"one of them":  {a, nil, false},
		"the other":    {nil, a, false},
		"equal":        {a, &AccessStays{"folder", "a"}, true},
		"another name": {a, &AccessStays{"folder", "b"}, false},
	} {
		if row.one.Same(row.other) != row.same {
			t.Error(name)
		}
	}
}

func TestOnlyAChosenLossIsAnnounced(t *testing.T) {
	d := documentfixture.Rich(t)
	for name, row := range map[string]struct {
		change settings.Change
		lowers bool
	}{
		"nothing": {func(d *document.Object) (*document.Object, error) { return d, nil }, false},
		"refused": {func(*document.Object) (*document.Object, error) { return nil, domain.ErrSettingsInput }, false},
		"read only": {func(d *document.Object) (*document.Object, error) {
			return documentfixture.Refolded(d, "access", "read"), nil
		}, true},
	} {
		got := Lowers(d, row.change, 0)
		if (got != nil) != row.lowers || got != nil && got.Before != d {
			t.Error(name, got)
		}
	}
}
