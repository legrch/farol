package agent

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// refusing ends a flight at its first step.
type refusing struct{}

func (refusing) Select(context.Context, codex.Expected) (codex.Probed, error) {
	return codex.Probed{}, domain.ErrUnavailable
}

func (refusing) Stopping(context.Context, codex.Expected) (codex.Probed, error) {
	return codex.Probed{}, domain.ErrUnavailable
}

// Close waits only for the flight it finds in a slot, so one that has left its
// slot has to be finished by then.
func TestAFlightThatLeftItsSlotIsFinished(t *testing.T) {
	c := &Capability{
		d: Deps{
			Hosts:     refusing{},
			Deadlines: systemclock.System{},
		},
		life: context.Background(),
		mu:   gate.New(),
	}
	for name, slot := range map[string]**flight{
		"preparation": &c.flight,
		"reach":       &c.reaching,
	} {
		for range 20000 {
			f := &flight{
				reach:  name == "reach",
				budget: time.Minute,
				done:   make(chan struct{}),
			}
			*slot = f
			go c.fly(f)
			for under := true; under; {
				c.mu.Lock()
				if under = *slot != nil; !under {
					select {
					case <-f.done:
					default:
						t.Fatal(name, "left its slot before it was finished")
					}
				}
				c.mu.Unlock()
				runtime.Gosched()
			}
		}
	}
}
