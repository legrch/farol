package publication

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// WithdrawForContinuityCommand names the original continuity intent and
// its planned receipt.
type WithdrawForContinuityCommand struct {
	Original string
	Planned  journal.Receipt
}

// WithdrawForContinuityResult is the acknowledgement receipt.
type WithdrawForContinuityResult struct {
	Receipt journal.Receipt
}

// WithdrawForContinuity is an internal native effect of the trusted
// continuity owner, which holds the original handles and consumed its
// one-shot admission before reaching here; no desktop method reaches it,
// and a persisted operation ID alone never replays it.
//
// The only Store read permitted is the exact original intent's protected
// snapshot, never an ordinary status. The native effect is reserved by a
// claim before the fence moves; an uncertain withdrawal poisons the root.
// The acknowledgement binds the reached fence revision to the protected
// pre-withdrawal Store state and the planned intent, so it cannot be
// fabricated from equal Settings bytes or a later Store observation.
func (s *Service) WithdrawForContinuity(ctx context.Context, cmd WithdrawForContinuityCommand) (*WithdrawForContinuityResult, error) {
	if ctx == nil || ctx.Err() != nil || cmd.Original == "" || cmd.Planned.EffectID == "" || cmd.Planned.Digest == "" {
		return nil, s.unavailable()
	}
	s.effects.Lock()
	defer s.effects.Unlock()
	if s.retiring {
		return nil, s.unavailable()
	}
	current, err := s.store.TransitionEffectSnapshot(ctx, cmd.Original, journal.WithdrawIntent, cmd.Planned)
	if err != nil || !current.ApprovalPresent || ctx.Err() != nil {
		return nil, s.unavailable()
	}
	if err := s.claims.Claim("continuity_" + cmd.Original); err != nil {
		return nil, err
	}
	fence, err := s.withdraw()
	if err != nil || ctx.Err() != nil {
		s.poison()
		return nil, s.unavailable()
	}
	data := fmt.Sprintf("farol.continuity-withdraw/1\x00%s\x00%s\x00%s\x00%d\x00%d\x00%d", cmd.Original, cmd.Planned.EffectID, cmd.Planned.Digest, current.Revision, current.Generation, fence)
	h := sha256.Sum256([]byte(data))
	return &WithdrawForContinuityResult{Receipt: journal.Receipt{EffectID: cmd.Planned.EffectID, Digest: hex.EncodeToString(h[:])}}, nil
}
