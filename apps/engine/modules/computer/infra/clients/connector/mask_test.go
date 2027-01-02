package connector

import "testing"

func TestAudit(t *testing.T) {
	if Audit(nil) != nil {
		t.Fatal("missing filter projected text")
	}
	f := Audit(func(text string) (string, error) { return "masked " + text, nil })
	if got, err := f.Mask("audit"); err != nil || got != "masked audit" {
		t.Fatal(got, err)
	}
}
