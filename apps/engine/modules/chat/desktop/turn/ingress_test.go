package turn

import (
	"testing"

	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestIngressRefusesAnIncompleteConfiguration(t *testing.T) {
	f := newChatFixture(t)
	valid := Config{Facade: f.ingress.facade, Peer: f.ingress.peer, Owner: "owner", Turns: f.ingress.turns}
	if s, err := New(valid); err != nil || s.Facade() != valid.Facade || s.Peer() != valid.Peer || s.Owner() != "owner" {
		t.Fatal("valid configuration", err)
	}
	for name, breakIt := range map[string]func(*Config){
		"facade": func(c *Config) { c.Facade = (*conversation.Facade)(nil) },
		"peer":   func(c *Config) { c.Peer = wire.Context{} },
		"owner":  func(c *Config) { c.Owner = "" },
		"turns":  func(c *Config) { c.Turns = nil },
	} {
		c := valid
		breakIt(&c)
		if s, err := New(c); s != nil || err == nil || err.Error() != "chat_ingress_invalid" {
			t.Fatal(name, err)
		}
	}
}

func TestAnAbsentIngressHasNoIdentity(t *testing.T) {
	var s *Ingress
	if s.Peer() != (wire.Context{}) || s.Owner() != "" || s.Facade() != nil {
		t.Fatal("an absent ingress named an identity")
	}
}
