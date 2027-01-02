package selection

import "github.com/legrch/farol/apps/engine/modules/task/domain/codex"

// WithServer names the server that listens at the selection's socket.
func (s AuthoritySnapshot) WithServer(server codex.ServerIdentity) AuthoritySnapshot {
	return s.rebound(func(x *Selection) { x.Server = server })
}
