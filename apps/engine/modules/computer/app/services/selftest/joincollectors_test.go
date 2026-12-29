package selftest

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestJoinCollectorsJoinsOnlyTheNamedChildren(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		named, unnamed := make(chan struct{}), make(chan struct{})
		h.l.records["child"] = &recordDouble{process: &ledger.Process{Collection: named}}
		h.l.records["stranger"] = &recordDouble{process: &ledger.Process{Collection: unnamed}}
		h.collect["parent"] = []string{"child", "missing"}
		if !h.parentBegin("parent", func() {}) {
			t.Fatal("parent refused")
		}
		joined := make(chan struct{})
		go func() { _, _ = h.v.JoinCollectors(context.Background(), JoinCollectorsCommand{}); close(joined) }()
		synctest.Wait()
		select {
		case <-joined:
			t.Fatal("join returned before the child's collector")
		default:
		}
		close(named)
		synctest.Wait()
		select {
		case <-joined:
		default:
			t.Fatal("join waited for a child it does not own")
		}
		h.collect["parent"] = nil
		_, _ = h.v.JoinCollectors(context.Background(), JoinCollectorsCommand{})
		close(unnamed)
	})
}
