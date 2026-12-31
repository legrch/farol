package connection

import "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

// Stopper is who asks for a Stop.
type Stopper string

const (
	// Owner: the owner's own Stop. The connection is not owed back.
	Owner Stopper = "owner"
	// Quit: the saved connection stays as it is, for the next launch.
	Quit Stopper = "quit"
	// Renewed: an owner's Stop whose answer was lost, asked anew by the desktop.
	// It is the owner's in all but who the operations log says asked.
	Renewed Stopper = "renewed"
	// Change: the window's folder flow, before it checks the folders. It is no
	// Disconnect: what it ended may be given back.
	Change Stopper = "change"
)

// CodeEarlierClient is the unknown answer of a start or a Stop where a client
// this process does not own holds the client's lock.
const CodeEarlierClient = "CONNECTOR_EARLIER_CLIENT_ENDING"

// Withdrawn reports the code of a start that a Stop can speak for.
func Withdrawn(code string) bool {
	switch code {
	case CodeEarlierClient, string(connector.RefusedUnknown), string(connector.RefusedStart):
		return true
	}
	return false
}
