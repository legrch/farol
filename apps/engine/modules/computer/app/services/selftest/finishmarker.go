package selftest

import "context"

// FinishMarkerCommand publishes a live marker permit with Publish.
type FinishMarkerCommand struct{ Publish func() }

// FinishMarkerResult reports the permit published and the parent ended.
type FinishMarkerResult struct{ Published bool }

// FinishMarker publishes a live marker permit only while it ends the
// original parent. The cancellation and closed checks and the publication
// are serialized with StopParent and freezeParent.
func (v *Service) FinishMarker(ctx context.Context, cmd FinishMarkerCommand) (*FinishMarkerResult, error) {
	if ctx == nil || cmd.Publish == nil {
		return &FinishMarkerResult{}, nil
	}
	g := v.s.parent
	g.gate.Lock()
	defer g.gate.Unlock()
	if !g.active || g.closed || ctx.Err() != nil {
		return &FinishMarkerResult{}, nil
	}
	done := g.done
	g.active, g.cancel = false, nil
	cmd.Publish()
	close(done)
	return &FinishMarkerResult{Published: true}, nil
}
