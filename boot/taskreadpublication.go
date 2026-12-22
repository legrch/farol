package boot

import (
	"context"

	controlct "github.com/legrch/farol/modules/task/contracts/control"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
)

// currentCodexReadAuthority returns only the exact pair in the same guarded
// publication as the snapshot. This metadata does not prove native/provider
// membership or authority and activates no external read route.
func (s *ComputerIngress) currentCodexReadAuthority(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, controlct.Reference, error) {
	a, read, err := s.currentCodexPublication(ctx, hostID, scratch)
	if err != nil {
		return codexclient.AuthoritySnapshot{}, controlct.Reference{}, err
	}
	ref, err := taskpublication.Reference(read)
	if err != nil {
		return codexclient.AuthoritySnapshot{}, controlct.Reference{}, err
	}
	return a, ref, nil
}
