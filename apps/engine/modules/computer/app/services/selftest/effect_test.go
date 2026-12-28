package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// enginesDouble is a root's owner of the mutations that authorizes nothing.
type enginesDouble struct {
	capability.SelfTestScratches
	asked []string
	err   error
}

func (e *enginesDouble) Authorize(_ context.Context, operation string, publication connector.Publication) (capability.SelfTestEngines, error) {
	e.asked = append(e.asked, "authorize "+operation+" "+publication.Generation)
	return nil, e.err
}

func (e *enginesDouble) Observe(_ context.Context, operation string, generation uint64, workspace, path string) (*client.SelfTestScratch, error) {
	e.asked = append(e.asked, "observe "+operation+" "+workspace+" "+path)
	return nil, e.err
}

func rootless() []Connector {
	return []Connector{{Boundary: boundary()}, {Boundary: boundary(), Scratch: func() Scratch { return Scratch{Service: &Service{}} }}}
}

func TestConnectorWithoutARootRefusesScratch(t *testing.T) {
	for _, c := range rootless() {
		if out, err := c.CreateScratch(context.Background(), nil, "op", "work", connector.Publication{}); out != nil || !invalidFailure(err) {
			t.Fatal("create", out, err)
		}
		if out, err := c.ObserveScratch(context.Background(), "op", "work", 3); out != nil || !invalidFailure(err) {
			t.Fatal("observe", out, err)
		}
	}
}

func TestCleanupWithoutARootIsUnavailable(t *testing.T) {
	for _, c := range rootless() {
		if out, err := c.CleanupScratch(context.Background(), nil, connector.Publication{}); out != nil || !unavailableFailure(err) {
			t.Fatal(out, err)
		}
	}
}

// The scratch effects ask the owner of the mutations under the operation and
// publication of the request, and hand its error on.
func TestScratchEffectsAskTheOwnerOfTheMutations(t *testing.T) {
	h := newHarness(t, context.Background())
	cause := errors.New("cause")
	engines := &enginesDouble{err: cause}
	c := Connector{Boundary: boundary(), Scratch: func() Scratch {
		return Scratch{Service: h.v, Engines: engines, Native: &stagedNativeDouble{}}
	}}
	if out, err := c.CreateScratch(context.Background(), nil, original, "work", connector.Publication{Generation: "3"}); out != nil || err != cause {
		t.Fatal("create", out, err)
	}
	if out, err := c.ObserveScratch(context.Background(), other, "work", 3); out != nil || err != cause {
		t.Fatal("observe", out, err)
	}
	if len(engines.asked) != 2 || engines.asked[0] != "authorize "+original+" 3" || engines.asked[1] != "observe "+other+" work "+mutation.ScratchPath(other) {
		t.Fatal(engines.asked)
	}
}

func TestMutateFixtureNeedsARootAndASlot(t *testing.T) {
	rooted := func() Scratch { return Scratch{Service: &Service{}, Engines: &enginesDouble{}} }
	absent := guardedSlot()
	absent.present = false
	for name, c := range map[string]Connector{
		"zero":     {},
		"no owner": {Slot: guardedSlot()},
		"no slot":  {Scratch: rooted},
		"absent":   {Scratch: rooted, Slot: absent},
	} {
		c.Boundary = boundary()
		if out, err := c.MutateFixture(context.Background(), nil, "op", "call", false); out != nil || !invalidFailure(err) {
			t.Fatal(name, out, err)
		}
	}
}
