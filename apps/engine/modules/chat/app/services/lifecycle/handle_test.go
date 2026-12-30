package lifecycle

import (
	"context"
	"errors"
	"testing"

	admissioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	admissioncontract "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
)

func TestCurrentCallbackSerializesEntireDisclosureAgainstCancel(t *testing.T) {
	s, j, _, _ := owner(t)
	h := admit(t, s, "1")
	service, _ := admissioncap.New(h)
	contract := admissioncontract.New(service)
	entered, release := make(chan struct{}), make(chan struct{})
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
	<-entered
	started, cancelDone := make(chan struct{}), make(chan error, 1)
	go func() { close(started); _, err := cancelOn(s, context.Background(), h, "cancel"); cancelDone <- err }()
	<-started
	if j.count() != 1 {
		t.Fatal("cancel persisted inside final disclosure")
	}
	select {
	case err := <-cancelDone:
		t.Fatal("cancel crossed gate", err)
	default:
	}
	close(release)
	if err := <-readDone; err != nil {
		t.Fatal(err)
	}
	if err := <-cancelDone; err != nil {
		t.Fatal(err)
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
	if err := h.WithCurrent(ctx, func(*capability.CurrentTurn) error { t.Fatal("cancelled inspection"); return nil }); !errors.Is(err, errCancelled) {
		t.Fatal(err)
	}
}
