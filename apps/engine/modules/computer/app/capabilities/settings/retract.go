package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Retract says that the announced change was not made. Unknown says that nobody
// knows what became of what was asked before it, such as a Stop. It takes the
// announced change off the mark, or holds it where the answer to it is unknown.
// What was not saved before it stays.
//
// The code is what the answer to the command has to say instead of its own code:
// what the owner took away is held by this engine alone, so that a restart of
// Farol may give it back. It is empty where the mark holds it, or nothing does.
func (s *Capability) Retract(ctx context.Context, unknown bool) string {
	defer s.enter(context.WithoutCancel(ctx))()
	announced := s.announced
	if !unknown || announced == nil {
		s.finish()
		// A lost writer took it as missed when it was announced. As there, the
		// loss may have withdrawn nothing yet.
		if unknown && byOwner(ctx) && s.lost() {
			_ = s.fence(ctx)
			if s.heldAlone() {
				return heldHere[Unknown]
			}
		}
		return ""
	}
	s.announced = nil
	s.retain(ctx, *announced)
	if s.unkept(announced) {
		return heldHere[Unknown]
	}
	return ""
}

// retain holds a change of the owner that did not reach the writer, and
// withdraws what is published, which grants what he took away. The approval is
// owed, so that the next reading of the file judges it.
func (s *Capability) retain(ctx context.Context, taken reduction.Reduction) {
	s.asked = s.asked.With(taken, true)
	s.settleMark()
	s.inherited = true
	s.mu.Lock()
	s.owed, s.heldBack = true, false
	s.mu.Unlock()
	if current := s.current(); s.lost() {
		// The state says what came of it.
		_ = s.fence(ctx)
	} else if current != nil && !s.asked.Covered(s.floored(current)) && s.doubted == nil && s.authority != nil {
		// Also while a Stop restricts: that refuses every read by itself, but only
		// for as long as it lasts, and what is shown as served goes at once.
		_ = s.unpublish(ctx)
	}
	s.judge()
}

// miss keeps a change of the owner that a lost writer refused, for the next
// start: compared with the file, which may still be read.
func (s *Capability) miss(ctx context.Context, change settings.Change) {
	saved, err := s.deps.Documents.LoadDocument()
	if err != nil || saved == nil {
		s.asked = s.asked.With(reduction.Reduction{}, true)
		s.holdBack()
		return
	}
	s.inherit(ctx, saved, change)
}
