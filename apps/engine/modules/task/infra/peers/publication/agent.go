package publication

import (
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

// Agents reads what a publication says to agents. It asks for no route, host
// name or scratch directory.
type Agents struct {
	Publication Client
	Settings    clientport.TaskCurrentSettingsDecoder
	// Now judges whether the approval still lives.
	Now func() time.Time
}

var _ capabilityport.AgentPublication = Agents{}
