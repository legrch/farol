package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestCrossedACKAndTerminal(t *testing.T) {
	mutations := map[string]func(*handoff.Publication){
		"profile":       func(p *handoff.Publication) { p.Binding.ProfileID = "other" },
		"parent-device": func(p *handoff.Publication) { p.Binding.ParentRoot.Device++ },
		"parent-inode":  func(p *handoff.Publication) { p.Binding.ParentRoot.Inode++ },
		"parent-uid":    func(p *handoff.Publication) { p.Binding.ParentRoot.OwnerUID++ },
		"chat-device":   func(p *handoff.Publication) { p.Binding.ChatRoot.Device++ },
		"chat-inode":    func(p *handoff.Publication) { p.Binding.ChatRoot.Inode++ },
		"chat-uid":      func(p *handoff.Publication) { p.Binding.ChatRoot.OwnerUID++ },
		"generation":    func(p *handoff.Publication) { p.Binding.BackendGeneration = "other" },
		"build":         func(p *handoff.Publication) { p.Binding.BuildID = "other" },
		"host":          func(p *handoff.Publication) { p.Binding.HostLifetimeID = "other" },
		"child":         func(p *handoff.Publication) { p.Binding.ChildLaunchID = "other" },
		"handoff":       func(p *handoff.Publication) { p.HandoffID = "other" },
		"digest":        func(p *handoff.Publication) { p.ReceiptDigest[0]++ },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			s, m, p := prepared(t)
			bad := p
			mutate(&bad)
			if _, err := acked(s, context.Background(), handoff.ACK{Publication: bad}); err != domain.ErrHandoffRefused || m.calls != 1 {
				t.Fatal("crossed ACK", err)
			}
			d, err := acked(s, context.Background(), handoff.ACK{Publication: p})
			if err != nil {
				t.Fatal(err)
			}
			if err = observe(context.Background(), s, terminal(bad, d)); err != domain.ErrHandoffRefused || m.calls != 2 {
				t.Fatal("crossed child", err)
			}
		})
	}
}
