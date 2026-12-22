package boot

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/task/app/services/profile"
	"github.com/legrch/farol/modules/task/contracts/selectedthread"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
)

// PublishedCodexReadSource is trusted Root wiring to an existing publication.
// The publication is a prerequisite, not native qualification. Native startup
// must separately qualify this source and the profile before exposing reads.
type PublishedCodexReadSource struct {
	Current             *ComputerIngress
	HostID, ScratchRoot string
	// The identity the scratch owner qualified for ScratchRoot.
	ScratchDevice, ScratchInode uint64
	Verifier                    codexclient.SelectionVerifier
	Now                         func() time.Time
}

// publishes reports that a publication belongs to this backend and owner.
func (p *TaskProfile) publishes(s *ComputerIngress) bool {
	return p != nil && s != nil && s.peer == p.peer && s.ownerID == p.owner
}

// SelectPublishedCodexRead claims the lifetime's one read over the publication.
func (p *TaskProfile) SelectPublishedCodexRead(ctx context.Context, input PublishedCodexReadSource) (selectedthread.Reader, error) {
	claimed, err := p.service().Claim(ctx, profile.ClaimCommand{Published: p.publishes(input.Current), Source: codexclient.ProfileRead{
		Source: input.Current, HostID: input.HostID, ScratchRoot: input.ScratchRoot,
		ScratchDevice: input.ScratchDevice, ScratchInode: input.ScratchInode,
		Current: input.Current.currentCodexReadAuthority, Verifier: input.Verifier, Now: input.Now,
	}})
	if err != nil {
		return nil, err
	}
	return claimed.Reader.(selectedthread.Reader), nil
}
