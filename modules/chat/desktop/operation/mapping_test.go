package operation

import "testing"

func TestAnAbsentAttemptIsTheSharedJournal(t *testing.T) {
	attempt := one
	if journal(nil).Deep() || journal(&attempt).Attempt != one {
		t.Fatal("journal")
	}
}

func TestAnAbsentTextIsEmpty(t *testing.T) {
	if value(nil) != "" || optional("") != nil {
		t.Fatal("mapping")
	}
}
