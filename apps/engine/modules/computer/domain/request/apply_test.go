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

func TestAChangeAppliedOverOneDocument(t *testing.T) {
	d := first(t)
	revision, generation := d.Count("revision"), d.Count("computer.generation")
	wrong := revision + 7
	other := generation + 7
	same := func(before *document.Object) (*document.Object, error) { return before, nil }
	refusing := func(*document.Object) (*document.Object, error) { return nil, domain.ErrFolderMissing }
	for name, row := range map[string]struct {
		change Change
		code   string
		next   uint64
	}{
		"a rule":             {Change{Rule: same}, "", revision},
		"an edit":            {Change{Edit: same}, "", revision},
		"over":               {Change{Edit: same}.Over(revision), "", revision},
		"superseding":        {Change{Rule: same, Supersedes: true}, "", revision + 1},
		"of no one kind":     {Change{Rule: same, Edit: same}, "SETTINGS_INPUT_INVALID", 0},
		"of nothing":         {Change{}, "SETTINGS_INPUT_INVALID", 0},
		"another revision":   {Change{Edit: same, Revision: &wrong}, "AUTHORITY_CHANGE_IN_PROGRESS", 0},
		"another approval":   {Change{Edit: same, Generation: &other}, "AUTHORITY_CHANGE_IN_PROGRESS", 0},
		"not held":           {Change{Edit: same, Require: func(*document.Object) bool { return false }}, "SETTINGS_INPUT_INVALID", 0},
		"the rule refuses":   {Change{Rule: refusing, Closed: true}, "WORKSPACE_NOT_FOUND", 0},
		"closed":             {Change{Rule: same, Closed: true}, "AUTHORITY_CHANGE_IN_PROGRESS", 0},
		"not the answer":     {Change{Rule: same, Holds: func(_, _ *document.Object) bool { return false }, Closed: true}, "SETTINGS_UNAVAILABLE", 0},
		"the edit's refusal": {Change{Edit: refusing}, "WORKSPACE_NOT_FOUND", 0},
	} {
		next, err := row.change.Applied(d)
		if row.code == "" {
			if err != nil || next.Count("revision") != row.next {
				t.Error(name, err)
			}
		} else if err == nil || settings.RuleCode(err) != row.code {
			t.Error(name, err)
		}
	}
	if _, err := (Change{Rule: same}).Applied(nil); settings.RuleCode(err) != settings.CodeUnavailable {
		t.Error("over no document", err)
	}
	if _, err := (Change{Edit: func(*document.Object) (*document.Object, error) { return nil, errors.New("x") }}).Applied(d); err == nil {
		t.Error("an edit's failure is lost")
	}
}

// The desktop records six kinds by itself. An unknown kind and a change of the
// authority are none of them.
func TestOnlySixKindsAreRecordable(t *testing.T) {
	permitted := map[string]bool{
		"general": true, "visitStep": true, "journey": true, "observeChatGpt": true,
		"selectClient": true, "selectApp": true,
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
