package publication

import "testing"

func TestNamesRequiresTheCurrentBinding(t *testing.T) {
	source, selection := selected()
	p := New(source, admitted)
	binding := selection.Codex.Selection.Binding
	binding.HostID = "host"
	if !p.Names(t.Context(), "host", binding) || p.Names(t.Context(), "other", binding) {
		t.Fatal(binding)
	}
}
