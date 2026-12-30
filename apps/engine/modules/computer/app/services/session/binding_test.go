package session

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestCurrentStopBindingRefusesEveryIncompleteSlot(t *testing.T) {
	h := newHarness(t)
	query := func() error {
		_, err := h.service.CurrentStopBinding(context.Background(), CurrentStopBindingQuery{})
		return err
	}
	if err := query(); !errors.Is(err, errUnavailable) {
		t.Fatal("no slot", err)
	}
	slot := h.service.install(slotSpec[parts]{Guard: guardDouble{h.calls}, Owner: h.owner})
	slot.opened = connector.Opened{Endpoint: h.transport.endpoint}
	if err := query(); !errors.Is(err, errUnavailable) {
		t.Fatal("uncertain startup", err)
	}
	slot.startupUncertain = false
	slot.opened = connector.Opened{}
	if err := query(); !errors.Is(err, errUnavailable) {
		t.Fatal("no runtime", err)
	}
	slot.opened = connector.Opened{Endpoint: h.transport.endpoint}
	out, err := h.service.CurrentStopBinding(context.Background(), CurrentStopBindingQuery{})
	if err != nil || out.Binding != h.binding {
		t.Fatal("current binding", out, err)
	}
	h.service.current.closing = true
	if err := query(); !errors.Is(err, errUnavailable) {
		t.Fatal("closing", err)
	}
}
