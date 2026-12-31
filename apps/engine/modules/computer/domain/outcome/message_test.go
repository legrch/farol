package outcome

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
)

// The owner is asked to change Commands only where that setting is what keeps
// the tool from working.
func TestUnoffered(t *testing.T) {
	const setting = "ask the owner, who sets Commands"
	for _, test := range []struct {
		family catalogue.Family
		full   bool
		level  authority.Commands
		asks   bool
	}{
		{catalogue.Process, false, authority.NoCommands, true},
		{catalogue.Process, true, authority.VerificationCommands, true},
		{catalogue.Process, true, authority.WorkspaceCommands, true},
		{catalogue.Process, false, authority.WorkspaceCommands, false},
		{catalogue.Process, true, authority.FullCommands, false},
		{catalogue.Tasks, false, authority.WorkspaceCommands, true},
		{catalogue.Tasks, false, authority.FullCommands, false},
		{catalogue.Mutation, false, authority.NoCommands, false},
	} {
		got := Unoffered(test.family, test.full, test.level)
		if !strings.HasPrefix(got, "Nothing was done. ") || strings.Contains(got, setting) != test.asks {
			t.Error(test.family, test.full, test.level, got)
		}
	}
}
