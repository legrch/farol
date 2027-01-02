package request

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/tests/support/kinds"
)

func TestAChangeJudgedOverOneDocument(t *testing.T) {
	d := first(t)
	revision, generation := d.Count("revision"), d.Count("computer.generation")
	wrong := revision + 7
	other := generation + 7
	same := func(before *document.Object) (*document.Object, error) { return before, nil }
	refusing := func(*document.Object) (*document.Object, error) { return nil, domain.ErrFolderMissing }
	for name, row := range map[string]struct {
		change   Change
		formed   bool
		current  bool
		required bool
	}{
		"a rule":  {Change{Rule: same}, true, true, true},
		"an edit": {Change{Edit: same}, true, true, true},
		"over":    {Change{Edit: same}.Over(revision), true, true, true},
		"of no one kind": {Change{
			Rule: same,
			Edit: same,
		}, false, true, true},
		"of nothing": {Change{}, false, true, true},
		"another revision": {Change{
			Edit:     same,
			Revision: &wrong,
		}, true, false, true},
		"another approval": {Change{
			Edit:       same,
			Generation: &other,
		}, true, false, true},
		"not held": {Change{
			Edit:    same,
			Require: func(*document.Object) bool { return false },
		}, true, true, false},
	} {
		if row.change.Formed() != row.formed || row.change.Current(d) != row.current || row.change.Required(d) != row.required {
			t.Error(name, row.change.Formed(), row.change.Current(d), row.change.Required(d))
		}
	}
	for name, row := range map[string]struct {
		change Change
		code   string
	}{
		"holds": {Change{Rule: same}, ""},
		"the rule refuses": {Change{
			Rule:   refusing,
			Closed: true,
		}, "WORKSPACE_NOT_FOUND"},
		"closed": {Change{
			Rule:   same,
			Closed: true,
		}, "AUTHORITY_CHANGE_IN_PROGRESS"},
		"not the answer": {Change{
			Rule:   same,
			Holds:  func(_, _ *document.Object) bool { return false },
			Closed: true,
		}, "SETTINGS_UNAVAILABLE"},
	} {
		next, err := row.change.Ruled(d)
		if row.code == "" {
			if err != nil || next != d {
				t.Error(name, err)
			}
		} else if err == nil || settings.RuleCode(err) != row.code {
			t.Error(name, err)
		}
	}
	for name, row := range map[string]struct {
		change Change
		next   uint64
	}{
		"as written":  {Change{}, revision},
		"superseding": {Change{Supersedes: true}, revision + 1},
	} {
		next, err := row.change.Superseded(same)(d)
		if err != nil || next.Count("revision") != row.next {
			t.Error(name, err)
		}
		failing := func(*document.Object) (*document.Object, error) { return nil, errors.New("x") }
		if _, err := row.change.Superseded(failing)(d); err == nil {
			t.Error(name, "an edit's failure is lost")
		}
	}
}

// The desktop records seven kinds by itself. An unknown kind and a change of the
// authority are none of them.
func TestOnlySevenKindsAreRecordable(t *testing.T) {
	permitted := map[string]bool{
		"general":        true,
		"visitStep":      true,
		"journey":        true,
		"observeChatGpt": true,
		"selectClient":   true,
		"selectApp":      true,
		"claude":         true,
	}
	for kind := range permitted {
		if !(Change{Kind: kind}).Recordable() {
			t.Error(kind, "is not recordable")
		}
	}
	for _, kind := range slices.Concat(kinds.Settings, []string{"", "forget", "access"}) {
		if (Change{Kind: kind}).Recordable() != permitted[kind] {
			t.Errorf("%q: recordable %v", kind, !permitted[kind])
		}
	}
}
