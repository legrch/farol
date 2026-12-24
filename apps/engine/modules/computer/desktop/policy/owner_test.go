package policy

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestChangeAppliesARuleToTheDocument(t *testing.T) {
	before, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	rename, err := Change([]byte(`{"kind":"rename","now":"","input":{"name":"Desk"}}`))
	if err != nil {
		t.Fatal(err)
	}
	after, err := rename(before)
	if err != nil || after.Text("computer.name") != "Desk" || after.Count("revision") != 2 || before.Text("computer.name") != "This Mac" {
		t.Fatalf("%v %s", err, document.Compact(after))
	}
	same, _ := Change([]byte(`{"kind":"commands","now":"","input":{"commands":"none"}}`))
	if got, err := same(before); err != nil || got != before {
		t.Fatalf("an unchanged choice must answer the given document: %v", err)
	}
	for _, raw := range []string{`{}x`, `{"kind":"rename","extra":1}`} {
		if _, err := Change([]byte(raw)); err == nil {
			t.Fatalf("%q was read", raw)
		}
	}
}
