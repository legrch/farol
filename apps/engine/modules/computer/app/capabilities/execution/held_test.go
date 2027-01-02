package execution

import (
	"reflect"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// An unknown root serves no route even while one is installed. The route and the
// uncertainty are read under the root's state gate, so a poison and a selection
// are one serialized decision; Install runs with it already held.
func TestHolderServesOnlyAKnownInstalledRoute(t *testing.T) {
	var gate sync.Mutex
	unknown, held := false, false
	holder := NewHolder(&gate, uncertaintyDouble(func() bool {
		held = !gate.TryLock()
		return unknown
	}))
	refused := func(step string) {
		t.Helper()
		if out, err := holder.Selected(); out != nil || !reflect.DeepEqual(err, unavailable()) {
			t.Fatal(step, out, err)
		}
	}
	refused("none")
	first, second := &Capability{}, &Capability{}
	for _, installed := range []*Capability{first, second} {
		gate.Lock()
		holder.Install(installed)
		kept := holder.route
		gate.Unlock()
		if out, err := holder.Selected(); out != installed || kept != installed || err != nil || !held {
			t.Fatal(out, err, held)
		}
	}
	unknown = true
	refused("unknown")
	if holder.route != second {
		t.Fatal("a refusal dropped the route")
	}
	// A selection waits while the gate is held, as during a commit.
	unknown = false
	gate.Lock()
	selected := make(chan capabilityport.ReadRoute, 1)
	go func() {
		out, _ := holder.Selected()
		selected <- out
	}()
	select {
	case <-selected:
		t.Fatal("selected without the state gate")
	case <-time.After(50 * time.Millisecond):
	}
	holder.Install(first)
	gate.Unlock()
	if out := <-selected; out != first {
		t.Fatal("selection missed the committed route", out)
	}
}

type absentRoot struct {
	read bool
}

func (r *absentRoot) Access() repoport.AccessRepository {
	r.read = true
	return nil
}
func (*absentRoot) Files() clientport.Files { return nil }

func TestAdmissionReadsTheRootOnlyWhenAsked(t *testing.T) {
	root := &absentRoot{}
	routes := Routes{Root: root}
	if root.read {
		t.Fatal("read during construction")
	}
	if got, err := routes.Route(capabilityport.ComposeParams{}); err == nil || got.Install != nil || !root.read {
		t.Fatal(got, err)
	}
}
