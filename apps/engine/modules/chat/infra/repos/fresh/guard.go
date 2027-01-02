//go:build darwin || linux

package fresh

import clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"

// Guard is the claim that the close of a session verifies: the held one of repo,
// or, for a start that claimed no session, one that never confirms.
func Guard(repo *Repo) clientport.SessionGuard {
	if repo == nil {
		return unclaimed{}
	}
	return repo
}

type unclaimed struct{}

func (unclaimed) Verify() error {
	return errClaimUnconfirmed
}
