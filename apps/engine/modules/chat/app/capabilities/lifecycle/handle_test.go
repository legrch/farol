package lifecycle

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	admissioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	admissioncontract "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
)

// contendedGate reports a Lock that has to wait for the current holder.
type contendedGate struct {
	mu      sync.Mutex
	blocked chan struct{}
}

func (g *contendedGate) Lock() {
	if g.mu.TryLock() {
		return
	}
	select {
	case g.blocked <- struct{}{}:
	default:
	}
	g.mu.Lock()
}

func (g *contendedGate) Unlock() { g.mu.Unlock() }

func TestCurrentCallbackSerializesEntireDisclosureAgainstCancel(t *testing.T) {
	s, j, _, _ := owner(t)
	gate := &contendedGate{blocked: make(chan struct{}, 1)}
	s.deps.Gate = gate
	h := admit(t, s, "1")
	service, _ := admissioncap.New(h)
	contract := admissioncontract.New(service)
	entered, release := make(chan struct{}), make(chan struct{})
	releaseReader := sync.OnceFunc(func() { close(release) })
	defer releaseReader()
	readDone := make(chan error, 1)
	go func() {
		readDone <- contract.WithCurrent(context.Background(), func(b *admissioncontract.TaskBinding) error {
			if b == nil {
				return errors.New("missing current")
			}
			close(entered)
			<-release
			return nil
		})
	}()
	bound := time.After(5 * time.Second)
	select {
	case <-entered:
	case err := <-readDone:
		t.Fatal("disclosure never ran", err)
	case <-bound:
		t.Fatal("disclosure never ran")
	}
	cancelDone := make(chan error, 1)
	go func() { _, err := cancelOn(s, context.Background(), h, "cancel"); cancelDone <- err }()
	select {
	case <-gate.blocked:
	case err := <-cancelDone:
		t.Fatal("cancel crossed gate", err)
	case <-bound:
		t.Fatal("cancel never reached the gate")
	}
	if j.count() != 1 {
		t.Fatal("cancel persisted inside final disclosure")
	}
	releaseReader()
	for _, done := range []chan error{readDone, cancelDone} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-bound:
			t.Fatal("disclosure or cancel never returned")
		}
	}
	expectCurrent(t, h, false)
	if _, err := admitOn(s, context.Background(), route("1"), intentDigest); !errors.Is(err, turn.Conflict) {
		t.Fatal("closed handle rebound", err)
	}
}

func TestKnownCurrentEntryHasNoPortIOAndPreservesConsumerError(t *testing.T) {
	s, j, b, r := owner(t)
	h := admit(t, s, "1")
	j.hook = func(repo.JournalWrite) { t.Fatal("journal IO in current gate") }
	b.prepareHook = func(client.PrepareRequest) { t.Fatal("browser IO in current gate") }
	r.hook = func(store.RetainRequest) { t.Fatal("retention IO in current gate") }
	consumer := errors.New("consumer policy")
	if err := h.WithCurrent(context.Background(), func(c *capability.CurrentTurn) error {
		if c == nil {
			t.Fatal("missing current")
		}
		return consumer
	}); !errors.Is(err, consumer) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := h.WithCurrent(ctx, func(*capability.CurrentTurn) error { t.Fatal("cancelled inspection"); return nil }); !errors.Is(err, domainlifecycle.Cancelled) {
		t.Fatal(err)
	}
}
