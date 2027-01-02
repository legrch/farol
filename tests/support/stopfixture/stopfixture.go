// Package stopfixture builds the disposable original Stop requests that the
// tests of the Computer access store share. The stored golden bytes depend on
// these values.
package stopfixture

import (
	"fmt"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// Request is the nth Stop of the workspace at root, for one store's binding.
func Request(profile, owner, computer, root string, n int) journal.StopRequest {
	id := func(offset int) string {
		return fmt.Sprintf("00000000-0000-4000-8000-%012d", n*10+offset)
	}
	return journal.StopRequest{
		OperationID:         id(1),
		RequestDigest:       strings.Repeat("a", 64),
		CommandKind:         "computer.update-access",
		CommandDigest:       strings.Repeat("b", 64),
		Purpose:             "workspace-change",
		ProfileID:           profile,
		OwnerID:             owner,
		ComputerID:          computer,
		WorkspaceID:         "work",
		Root:                root,
		ConsentDigest:       strings.Repeat("c", 64),
		ExpectedRevision:    "1",
		ComputerGeneration:  "3",
		ConnectorGeneration: "2",
		SettingsDigest:      strings.Repeat("d", 64),
		BootUUID:            "22222222-2222-4222-8222-222222222222",
		HostLifetimeID:      "host",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		BuildID:             strings.Repeat("e", 64),
		StopEffectID:        id(2),
		SettingsEffectID:    id(3),
		CleanupEffectID:     id(4),
	}
}
