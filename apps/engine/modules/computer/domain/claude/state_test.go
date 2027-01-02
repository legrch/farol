package claude

import "testing"

func TestStateNext(t *testing.T) {
	before := State{
		Generation:          8,
		Phase:               Off,
		CommandsUnconfirmed: true,
		Code:                CodeCommandStopUnconfirmed,
	}
	if before.Next(before) != before {
		t.Fatal("duplicate observation advanced")
	}
	after := before.Next(State{Phase: Off})
	if after.Generation != 9 || after.CommandsUnconfirmed || after.Code != "" {
		t.Fatal("late proof was invisible", after)
	}
}
