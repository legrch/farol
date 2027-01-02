package audit

import "testing"

func TestMask(t *testing.T) {
	if Mask(nil) != nil {
		t.Fatal("missing filter projected text")
	}
	f := Mask(func(text string) (string, error) { return "masked " + text, nil })
	if got, err := f.Mask("audit"); err != nil || got != "masked audit" {
		t.Fatal(got, err)
	}
}
