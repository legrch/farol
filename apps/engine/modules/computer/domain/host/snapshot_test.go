package host

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestACloneOfResourcesSharesNothing(t *testing.T) {
	if (*Resources)(nil).Clone() != nil {
		t.Fatal("a clone of nothing")
	}
	original := &Resources{
		Executable: "/run",
		Client:     &tunnel.Executable{Path: "/client"},
	}
	copied := original.Clone()
	original.Executable, original.Client.Path = "/moved", "/moved"
	if copied.Executable != "/run" || copied.Client.Path != "/client" {
		t.Fatal(copied, copied.Client)
	}
}
