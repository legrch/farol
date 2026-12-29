package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// JoinCollectorsCommand joins the original parent's fixed children.
type JoinCollectorsCommand struct{}

// JoinCollectorsResult is empty: every named child's collection ended.
type JoinCollectorsResult struct{}

// JoinCollectors joins the collections of the original parent's fixed
// children before the journal closes: the parent may return unknown after
// cancellation while a child's collector still finishes. It never starts or
// cancels again. The children are those Collectors names for the original
// parent; it joins nothing when it names none.
func (v *Service) JoinCollectors(_ context.Context, _ JoinCollectorsCommand) (*JoinCollectorsResult, error) {
	children := v.collectors(v.s.parent.original())
	if len(children) == 0 {
		return &JoinCollectorsResult{}, nil
	}
	var pending []<-chan struct{}
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		for _, operation := range children {
			if e := h.Entry(operation); !e.Missing && e.Process != nil && e.Process.Collection != nil {
				pending = append(pending, e.Process.Collection)
			}
		}
	})
	for _, done := range pending {
		<-done
	}
	return &JoinCollectorsResult{}, nil
}
