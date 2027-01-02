package claude

import (
	"testing"

	"connectrpc.com/connect/v2"
	claudesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/claude"
)

func TestOnlyObservationIsOpened(t *testing.T) {
	server := connect.NewServer()
	New(claudesvc.New(claudesvc.Deps{})).Register(server)
	if got := Methods(nil); len(got) != 0 {
		t.Fatal(got)
	}
}
