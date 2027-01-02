package mutation

import (
	"sync"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestConnectorMutationConstructorMismatch(t *testing.T) {
	for name, change := range map[string]func(*mutation.Selection){
		"owner":       func(s *mutation.Selection) { s.OwnerID = "other" },
		"session":     func(s *mutation.Selection) { s.Origin.SessionID = "other" },
		"task":        func(s *mutation.Selection) { s.Origin.TaskID = "other" },
		"epoch":       func(s *mutation.Selection) { s.Origin.TaskEpoch++ },
		"participant": func(s *mutation.Selection) { s.Origin.ParticipantID = "other" },
		"turn":        func(s *mutation.Selection) { s.Origin.TurnID = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newConnectorFixture(t)
			s := f.selection
			change(&s)
			out, err := newForConnectorExecution(s, f.lease, f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock)
			if out != nil {
				t.Fatal("mismatched constructor returned a service")
			}
			requireCode(t, err, "AUTHORITY_TASK_MISMATCH")
			if f.lease.calls != 0 || f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
				t.Fatal("constructor had effects")
			}
		})
	}
	f := newConnectorFixture(t)
	if out, err := newForConnectorExecution(f.selection, nil, f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock); out != nil || err == nil {
		t.Fatal("missing lease accepted")
	}
	if out, err := newConnectorObserver(f.selection.Owner, f.store, nil); out != nil || err == nil {
		t.Fatal("missing trusted current read guard accepted")
	}
	if out, err := f.connector.Observer(nil); out != nil || err == nil {
		t.Fatal("retained observer accepted missing guard")
	}
}

// A refused attempt and a refused observer are nil interfaces, never a nil
// engine inside one: the holder reads them as none.
func TestARefusedAttemptHoldsNoEngine(t *testing.T) {
	f := newConnectorFixture(t)
	c := over(f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock)
	crossed := f.selection
	crossed.Origin.TurnID = "other"
	for name, selected := range map[string]mutation.Selection{
		"unselected": {},
		"crossed":    crossed,
	} {
		if attempt, err := c.Attempt(capabilityport.AttemptParams{
			Selected: selected,
			Lease:    f.lease,
		}); attempt != nil || err == nil {
			t.Error(name, "made an engine", attempt, err)
		}
	}
	f.clock.now = f.lease.deadline
	if attempt, err := c.Attempt(capabilityport.AttemptParams{
		Selected: f.selection,
		Lease:    f.lease,
	}); attempt != nil || err == nil {
		t.Error("an expired lease made an engine", attempt, err)
	}
	if observer, err := c.Observer(capabilityport.MutationEngineObserverParams{
		Owner:   mutation.Owner{},
		Current: f.current(t),
	}); observer != nil || err == nil {
		t.Error("an unnamed owner made an observer", observer, err)
	}
	if observer, err := f.connector.Observer(nil); observer != nil || err == nil {
		t.Error("an unguarded observer", observer, err)
	}
}
