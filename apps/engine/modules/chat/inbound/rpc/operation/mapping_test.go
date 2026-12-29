package operation

import "testing"

func TestAnAbsentTextIsEmpty(t *testing.T) {
	if optional("") != nil {
		t.Fatal("mapping")
	}
}
