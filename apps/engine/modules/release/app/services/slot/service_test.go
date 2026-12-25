package slot

import (
	"context"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/store"
	"testing"
)

type publisher struct {
	calls    int
	decision store.SlotBindingDecision
	err      error
}

func (p *publisher) Publish(_ context.Context, b []byte) (store.SlotBindingResult, error) {
	p.calls++
	b[0] = 'x'
	return store.SlotBindingResult{Decision: p.decision}, p.err
}
func TestServiceBoundary(t *testing.T) {
	for _, kind := range []string{"nil", "oversized", "cancelled", "confirmed", "refused", "unknown", "invalid", "error"} {
		t.Run(kind, func(t *testing.T) {
			p := &publisher{decision: store.SlotBindingConfirmed}
			s := New(p)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			data := []byte("fixture")
			want := store.SlotBindingRefused
			calls := 0
			switch kind {
			case "nil":
				s = New(nil)
			case "oversized":
				data = make([]byte, 8193)
			case "cancelled":
				cancel()
			case "confirmed":
				want = store.SlotBindingConfirmed
				calls = 1
			case "refused":
				p.decision = store.SlotBindingRefused
				calls = 1
			case "unknown":
				p.decision = store.SlotBindingUnknown
				want = store.SlotBindingUnknown
				calls = 1
			case "invalid":
				p.decision = 0
				want = store.SlotBindingUnknown
				calls = 1
			case "error":
				p.err = errors.New("lost response")
				want = store.SlotBindingUnknown
				calls = 1
			}
			original := append([]byte(nil), data...)
			r, err := s.Publish(ctx, PublishCommand{Bytes: data})
			if err != p.err {
				t.Fatal("port error not returned", err)
			}
			if r.Result.Decision != want || p.calls != calls {
				t.Fatal(r, p.calls)
			}
			if string(data) != string(original) {
				t.Fatal("caller bytes changed")
			}
		})
	}
}
