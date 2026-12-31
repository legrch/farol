package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestUncertainPublicationAtEveryStepIsSticky(t *testing.T) {
	for _, fault := range []string{"error", "nil", "digest", "record", "crossed-digest", "prefix", "cancel"} {
		for _, stage := range []string{"capture", "ACK", "terminal", "consume"} {
			t.Run(fault+"/"+stage, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				ctx = context.WithValue(ctx, cancelKey{}, context.CancelFunc(cancel))
				m := &memoryStore{}
				s, _ := New(m)
				b := binding()
				p := handoff.Publication{}
				d := [32]byte{}
				if stage != "capture" {
					v, e := captured(s, ctx, b, "handoff-1", &fixtureOrigin{receipt: receipt(b)})
					if e != nil {
						t.Fatal(e)
					}
					p = *v
				}
				if stage == "terminal" || stage == "consume" {
					var e error
					d, e = acked(s, ctx, handoff.ACK{Publication: p})
					if e != nil {
						t.Fatal(e)
					}
				}
				if stage == "consume" {
					if e := observe(ctx, s, terminal(p, d)); e != nil {
						t.Fatal(e)
					}
				}
				m.fault = fault
				var err error
				switch stage {
				case "capture":
					_, err = captured(s, ctx, b, "handoff-1", &fixtureOrigin{receipt: receipt(b)})
				case "ACK":
					_, err = acked(s, ctx, handoff.ACK{Publication: p})
				case "terminal":
					err = observe(ctx, s, terminal(p, d))
				case "consume":
					var proof *successor
					proof, err = consumeOnce(s, ctx, p, consumption())
					if proof != nil {
						t.Fatal("unknown consumption minted proof")
					}
				}
				if err != Unknown {
					t.Fatal("unknown upgraded", err)
				}
				calls := m.calls
				m.fault = ""
				fresh, _ := New(m)
				if _, e := consumeOnce(fresh, context.Background(), p, consumption()); e != Unknown {
					t.Fatal("uncertain bytes reopened", e)
				}
				if _, e := captured(s, context.Background(), b, "new", &fixtureOrigin{receipt: receipt(b)}); e != Unknown || m.calls != calls {
					t.Fatal("sticky uncertainty retried", e)
				}
			})
		}
	}
}
