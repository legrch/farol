package operation

import "testing"

func TestAnAbsentAttemptIsTheSharedJournal(t *testing.T) {
	attempt := one
	if journal(nil).Deep() || journal(&attempt).Attempt != one {
		t.Fatal("journal")
	}
}

func TestATooLargeCountIsNotClipped(t *testing.T) {
	if count("18446744073709551615") >= 0 || count("9") != 9 || value(nil) != "" || optional("") != nil {
		t.Fatal("mapping")
	}
}
