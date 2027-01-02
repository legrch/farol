package process

import "testing"

func TestOwnedCommandsOrderAndLimit(t *testing.T) {
	all := []OwnedCommand{{
		OperationID: "z",
		State:       OwnedExited,
	}, {
		OperationID: "b",
		StartedAt:   2,
		State:       OwnedRequested,
	}, {
		OperationID: "a",
		StartedAt:   2,
		State:       OwnedUnknown,
	}, {
		OperationID: "c",
		StartedAt:   1,
		State:       OwnedRunning,
	}}
	shown, more := OwnedCommands(all)
	if more || len(shown) != 4 || shown[0].OperationID != "c" || shown[1].OperationID != "a" || shown[2].OperationID != "b" || shown[3].OperationID != "z" {
		t.Fatal(shown, more)
	}
	for len(all) < 50 {
		all = append(all, OwnedCommand{
			State:     OwnedExited,
			StartedAt: int64(len(all)),
		})
	}
	if page, more := OwnedCommands(all); more || len(page) != 50 {
		t.Fatal(len(page), more)
	}
	page, more := OwnedCommands(append(all, OwnedCommand{
		State:     OwnedStopping,
		StartedAt: 100,
	}))
	if !more || len(page) != 50 || page[3].State != OwnedStopping || page[49].StartedAt != 48 {
		t.Fatal(page, more)
	}
}

// Rows nobody can act on must not hide the one command that can be stopped.
func TestOwnedCommandsKeepsEveryStop(t *testing.T) {
	var all []OwnedCommand
	for i := range 50 {
		all = append(all, OwnedCommand{
			StartedAt: int64(i),
			State:     OwnedUnknown,
		})
	}
	shown, more := OwnedCommands(append(all, OwnedCommand{
		OperationID: "live",
		StartedAt:   100,
		State:       OwnedRunning,
		CanStop:     true,
	}))
	if !more || len(shown) != 50 || shown[49].OperationID != "live" || shown[0].StartedAt != 0 || shown[48].StartedAt != 48 {
		t.Fatal(shown, more)
	}
}
