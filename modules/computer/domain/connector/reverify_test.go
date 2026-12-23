package connector

import "testing"

func TestTwoFailedChecksSpendAMark(t *testing.T) {
	var mark Reverify
	for at, want := range []bool{false, true} {
		mark.Failed("WORKSPACE_DENIED", true)
		if mark.Spent() != want {
			t.Fatalf("after %d: %+v", at+1, mark)
		}
	}
}

func TestACheckThatLostToAnotherWriteCostsNothingThreeTimes(t *testing.T) {
	var mark Reverify
	for range 3 {
		mark.Failed(movedCode, true)
	}
	if mark.Attempts != 0 || mark.Moved != 3 {
		t.Fatalf("%+v", mark)
	}
	mark.Failed(movedCode, true)
	mark.Failed(movedCode, true)
	if !mark.Spent() || mark.Moved != 3 {
		t.Fatalf("%+v", mark)
	}
}

// The refusal alone is also the held reservation's, over an unmoved document.
func TestARefusalOverAnUnmovedDocumentIsAnAttempt(t *testing.T) {
	var mark Reverify
	mark.Failed(movedCode, false)
	if mark.Attempts != 1 || mark.Moved != 0 {
		t.Fatalf("%+v", mark)
	}
}

func TestSpendEndsTheAttempts(t *testing.T) {
	var mark Reverify
	mark.Spend()
	if !mark.Spent() {
		t.Fatalf("%+v", mark)
	}
}

func TestOnlyAFailedCheckOrAnUnconfirmedStopIsOver(t *testing.T) {
	for check, over := range map[FolderCheck]bool{
		"": false, CheckingFolder: false, WaitingFolder: false, FailedFolder: true, StopUnconfirmed: true,
	} {
		if (Reverify{Check: check}).Over() != over {
			t.Fatalf("%q", check)
		}
	}
}
