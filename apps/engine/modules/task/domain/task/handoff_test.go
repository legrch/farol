package task

import "testing"

func TestHandoffRightsSelectTheMethods(t *testing.T) {
	for name, c := range map[string]struct {
		rights   HandoffRights
		creates  bool
		controls bool
		starts   bool
	}{
		"none":          {HandoffRights{}, false, false, false},
		"see":           {HandoffRights{See: true}, false, false, false},
		"create alone":  {HandoffRights{Create: true}, true, false, false},
		"control alone": {HandoffRights{Control: true}, true, true, false},
		"start": {HandoffRights{
			See:    true,
			Create: true,
		}, true, false, true},
		"control": {HandoffRights{
			See:     true,
			Control: true,
		}, true, true, true},
	} {
		r := c.rights
		if r.Creates() != c.creates || r.Controls() != c.controls || r.Starts() != c.starts {
			t.Error(name, r.Creates(), r.Controls(), r.Starts())
		}
	}
}

func TestASelectedCodexServesEveryMethod(t *testing.T) {
	if r := SelectedRights(); !r.See || !r.Creates() || !r.Controls() || !r.Starts() {
		t.Fatal(r)
	}
}
