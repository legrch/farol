package task_test

import (
	"context"
	"sync"
	"testing"
	"time"

	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/tests/support/mapping"
)

// The effects gate's membership. Every root entry that may publish, admit,
// renew, retire or hold connector publication IO
// takes the gate first, so each waits while another holder has it and makes
// no claim. Deactivate, the Settings and Task reads, route selection, the
// renewal and connector currentness checks and a claim never take it.
func TestRootEffectsGateMembership(t *testing.T) {
	ctx := context.Background()
	p := newTaskPublicationFixture(t)
	receipt := p.publish(t, nil)
	root := p.ingress
	host := connector.Host{
		Client:              identity.ChatGPT,
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		ConnectorGeneration: 1,
	}
	guard := publicationcap.NewGuard(root.root, &sync.Mutex{}, ctx, host, mapping.PublicationFromWire(*receipt), 2)
	serialized := map[string]func() error{
		"publish": func() error {
			_, err := root.Publish(ctx, "gate-publish", publishing{})
			return err
		},
		"admit": func() error { _, err := root.Admit(ctx, "gate-admit", readIntentAdmission{}); return err },
		"refresh": func() error {
			return root.root.Refresh(ctx)
		},
		"hold": func() error {
			return (publicationcap.Session[*connectorParts]{Publications: root.root}).HoldPublication(func() error { return nil })
		},
		"promote": func() error {
			_, err := root.promoteRead(ctx, "gate-promote", readPromotion{})
			return err
		},
		"withdraw": func() error {
			_, err := root.withdrawRead(ctx, "gate-withdraw", readWithdrawal{})
			return err
		},
		"freeze": func() error { return root.freezeForRetirement(ctx) },
	}
	free := []func() error{
		func() error { _, err := root.Deactivate(ctx, "gate-deactivate"); return err },
		func() error {
			_, _ = root.root.Approval(ctx, mapping.PublicationFromWire(*receipt))
			return nil
		},
		func() error { _, _ = root.currentCodexAuthority(ctx, p.input.HostID, p.input.ScratchRoot); return nil },
		func() error { _, _ = root.route.Selected(); return nil },
		func() error {
			return guard.WithConnectorCurrent(ctx, capabilityport.WithConnectorCurrentParams{
				Host:    host,
				Inspect: func(bool) error { return nil },
			})
		},
		func() error { return root.claim("gate-claim") },
	}
	root.effects.Lock()
	done := make(chan string, len(serialized))
	for name, call := range serialized {
		go func() { _ = call(); done <- name }()
	}
	for i, call := range free {
		finished := make(chan error, 1)
		go func() { finished <- call() }()
		select {
		case err := <-finished:
			if err != nil {
				root.effects.Unlock()
				t.Fatal("a read or withdrawal refused beside a held effects gate", i, err)
			}
		case <-time.After(10 * time.Second):
			root.effects.Unlock()
			t.Fatal("a read or withdrawal waited for the effects gate", i)
		}
	}
	claims := operationClaims(root)
	select {
	case name := <-done:
		root.effects.Unlock()
		t.Fatal("entry crossed a held effects gate", name)
	case <-time.After(20 * time.Millisecond):
	}
	// The admission claims through the set itself, so it is asked by name; it
	// claims nothing after the release either way.
	if operationClaims(root) != claims || operationClaimed(root, "gate-admit") {
		root.effects.Unlock()
		t.Fatal("a waiting entry claimed")
	}
	root.effects.Unlock()
	var finished []string
	for range serialized {
		select {
		case name := <-done:
			finished = append(finished, name)
		case <-time.After(10 * time.Second):
			t.Fatal("entries never finished after the gate was released", finished)
		}
	}
	if !operationClaimed(root, "gate-deactivate") || !operationClaimed(root, "gate-claim") {
		t.Fatal("the free entries did not claim")
	}
}
