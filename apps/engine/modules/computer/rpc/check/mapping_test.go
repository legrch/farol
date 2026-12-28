package check

import "testing"

func TestAnEmptyTextIsNoField(t *testing.T) {
	if optional("") != nil {
		t.Fatal("an empty text is a field")
	}
	if held := optional("x"); held == nil || *held != "x" {
		t.Fatal(held)
	}
}
