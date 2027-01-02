package codex

import (
	"context"
	"path/filepath"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// HomeName is the folder of an account's home in which its Codex keeps its
// profile.
const HomeName = ".codex"

// Home is where the Codex of an account keeps its profile.
func Home(accountHome string) string {
	return filepath.Join(accountHome, HomeName)
}

// WorkFolder is the folder below the state directory in which the commands of
// the daemon and the checks and connections of Codex work. They have one of
// their own: the scratch of the clients has to be empty when it is opened.
func WorkFolder(state string) string {
	return filepath.Join(state, "codex-agent")
}

// ProfileClients opens the lifetime's lazy clients. New is the one constructor,
// so composition names the native boundary exactly once.
type ProfileClients struct {
	New func(selectionclient.ProfileSelection, func(context.Context, task.Binding) error, func(context.Context, task.Intent) error) (*Client, error)
}

// Native is what one composition takes from the Codex of its host: the checks
// behind its grants and the clients those grants cover. An executable that one of
// them has read in full is not read again by another while it stays unchanged;
// every start still reads it.
type Native struct {
	// Verifier makes the check of one sealed authority, which keeps what it first
	// saw for as long as it lives.
	Verifier func() selectionclient.SelectionVerifier
	// Clients are inert, each over a boundary of its own.
	Clients *ProfileClients
	// Reads counts the full reads of an executable so far.
	Reads func() int
}

// NewNative is inert.
func NewNative() *Native {
	boundary, reads := boundaryclient.NativeBoundaries()
	return &Native{
		Verifier: func() selectionclient.SelectionVerifier { return boundary() },
		Reads:    reads,
		Clients: &ProfileClients{New: func(s selectionclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*Client, error) {
			return New(Options{
				Selection:       s.Selection,
				Followup:        s.Followup,
				Interrupt:       s.Interrupt,
				Message:         s.Message,
				Measured:        s.Measured,
				Boundary:        boundary(),
				Now:             time.Now,
				Recheck:         grant,
				RecheckDispatch: dispatch,
			})
		}},
	}
}
