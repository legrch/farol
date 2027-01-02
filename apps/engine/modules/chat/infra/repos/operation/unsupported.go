//go:build !darwin && !linux

package operation

import repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"

// Other systems have no private directory to keep the ledger in.
func openFolder(string) (folder, error) {
	return nil, repoport.ErrOperationUnreadable
}
