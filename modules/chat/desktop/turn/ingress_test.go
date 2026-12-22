package turn

import (
	"context"
	"slices"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
)

func TestIngressRefusesAnIncompleteConfiguration(t *testing.T) {
	f := newChatFixture(t)
	valid := Config{Facade: f.ingress.facade, Peer: f.ingress.peer, Owner: "owner", Starts: f.ingress.starts, Consent: f.ingress.consent, Clock: f.ingress.clock}
	if s, err := New(valid); err != nil || s.Facade() != valid.Facade || s.Peer() != valid.Peer || s.Owner() != "owner" {
		t.Fatal("valid configuration", err)
	}
	for name, breakIt := range map[string]func(*Config){
		"facade":  func(c *Config) { c.Facade = (*conversation.Facade)(nil) },
		"peer":    func(c *Config) { c.Peer = wire.Context{} },
		"owner":   func(c *Config) { c.Owner = "" },
		"starts":  func(c *Config) { c.Starts = nil },
		"consent": func(c *Config) { c.Consent = nil },
		"clock":   func(c *Config) { c.Clock = nil },
	} {
		c := valid
		breakIt(&c)
		if s, err := New(c); s != nil || err == nil || err.Error() != "chat_ingress_invalid" {
			t.Fatal(name, err)
		}
	}
}

func TestIngressMethodSetAndConcurrency(t *testing.T) {
	var got []string
	for name, method := range newChatFixture(t).ingress.Methods() {
		if method.Handle == nil || method.AfterReply != nil {
			t.Fatal("unexpected method shape", name)
		}
		if method.Concurrent {
			name += " concurrent"
		}
		got = append(got, name)
	}
	slices.Sort(got)
	want := []string{"account.revoke", "cancel concurrent", "create", "events", "frame.ack", "observe concurrent", "prepare concurrent", "result", "result.ack", "resume concurrent", "send concurrent", "start", "state", "submission"}
	for i := range want {
		want[i] = "chat.conversation." + want[i]
	}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

// Every effect method requires an operation identity and every read refuses one.
func TestIngressRefusesEnvelopesAndUnknownHandles(t *testing.T) {
	f := newChatFixture(t)
	h, err := f.ingress.create(context.Background(), "envelope", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	deadline := "1"
	bodies := map[string]func(handle string) any{
		"send":       func(id string) any { return wire.ChatAction{HandleId: id, DeadlineMillis: deadline} },
		"observe":    func(id string) any { return wire.ChatAction{HandleId: id, DeadlineMillis: deadline} },
		"cancel":     func(id string) any { return wire.ChatHandleRequest{HandleId: id} },
		"resume":     func(id string) any { return wire.ChatHandleRequest{HandleId: id} },
		"result.ack": func(id string) any { return wire.ChatResultAck{HandleId: id, ResultId: "result"} },
		"frame.ack":  func(id string) any { return wire.ChatFrameAck{HandleId: id, Sequence: "1"} },
		"state":      func(id string) any { return wire.ChatHandleRequest{HandleId: id} },
		"submission": func(id string) any { return wire.ChatHandleRequest{HandleId: id} },
		"result":     func(id string) any { return wire.ChatHandleRequest{HandleId: id} },
		"events":     func(id string) any { return wire.ChatEventsRequest{HandleId: id, AfterSequence: "0"} },
	}
	reads := []string{"state", "submission", "result", "events"}
	writes, prepares := len(f.journal.entries), f.physical.prepares
	for method, body := range bodies {
		right, wrong := "operation", ""
		if slices.Contains(reads, method) {
			right, wrong = "", "operation"
		}
		for name, c := range map[string]struct {
			operation string
			body      any
		}{"operation": {wrong, body(h.HandleId)}, "handle": {right, body("unowned")}, "shape": {right, map[string]string{"unexpected": "x"}}} {
			out, err := chatStartWireCall(t, f.ingress, "chat.conversation."+method, c.operation, c.body)
			if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || len(out.Data) != 0 {
				t.Fatal(method, name, out, err)
			}
		}
	}
	for _, method := range []string{"start", "account.revoke", "create", "prepare"} {
		out, err := chatStartWireCall(t, f.ingress, "chat.conversation."+method, "", map[string]string{})
		if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatal(method, out, err)
		}
	}
	if len(f.journal.entries) != writes || f.physical.prepares != prepares || f.physical.sends != 0 || f.physical.observes != 0 {
		t.Fatal("a refused envelope had effects")
	}
}
