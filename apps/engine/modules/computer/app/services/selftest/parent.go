package selftest

import "context"

// parent owns one original diagnostic lifetime from before parent admission
// through terminal Save. An unknown admission or outcome fences every later
// diagnostic start in this lifetime. It grants no workspace authority. Its
// own Gate guards every field; L is taken before it, never after.
type parent struct {
	gate                    Gate
	active, blocked, closed bool
	done                    chan struct{}
	cancel                  context.CancelFunc
	operation               string
}

// disposition is read with L held, to coordinate with a recovery reservation.
func (g *parent) disposition() string {
	g.gate.Lock()
	defer g.gate.Unlock()
	if g.blocked {
		return "operation_unknown"
	}
	if g.active {
		return "pending_operation"
	}
	return "settled"
}

// original is the original parent's operation ID, empty for none.
func (g *parent) original() string {
	g.gate.Lock()
	defer g.gate.Unlock()
	return g.operation
}

// freezeParent closes parent admission before retirement judges the ledger,
// and reports a parent still live or unconfirmed, which cannot retire clean.
func (v *Service) freezeParent() (busy bool) {
	g := v.s.parent
	g.gate.Lock()
	defer g.gate.Unlock()
	g.closed = true
	return g.active || g.blocked
}

// finishMarker publishes a live marker permit only while it ends the
// original parent. The cancellation and closed checks and the publication
// are serialized with StopParent and freezeParent.
func (g *parent) finishMarker(ctx context.Context, publish func()) bool {
	if ctx == nil || publish == nil {
		return false
	}
	g.gate.Lock()
	defer g.gate.Unlock()
	if !g.active || g.closed || ctx.Err() != nil {
		return false
	}
	done := g.done
	g.active, g.cancel = false, nil
	publish()
	close(done)
	return true
}
