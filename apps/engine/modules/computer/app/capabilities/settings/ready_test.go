package settings

import (
	"context"
	"testing"
)

func TestReadyUsesTheCurrentChatGPTAssessment(t *testing.T) {
	ctx := context.Background()
	d := finished(t).With("setup.chatgpt.configured", true)
	s, _ := open(t, d)
	if !s.Ready(ctx) {
		t.Fatal("verified setup refused")
	}
	for path, value := range map[string]any{
		"setup.chatgpt.reachable":      "unreachable",
		"setup.chatgpt.configured":     false,
		"setup.chatgpt.outcomeUnknown": true,
		"setup.chatgpt.verified":       nil,
	} {
		if !s.adopt(d.With(path, value)) || s.Ready(ctx) {
			t.Error(path)
		}
	}
	if !s.adopt(d) || !s.Ready(ctx) {
		t.Fatal("restored setup refused")
	}
}

func TestReadyNeedsALiveOwnerAndAReadDocument(t *testing.T) {
	ctx := context.Background()
	if (*Capability)(nil).Ready(ctx) || New(Deps{}).Ready(ctx) {
		t.Fatal("missing document")
	}
	d := finished(t).With("setup.chatgpt.configured", true)
	for name, end := range map[string]func(*Capability){
		"unread":   func(s *Capability) { s.reread(ctx, d, nil, true) },
		"fenced":   func(s *Capability) { s.lose() },
		"retiring": func(s *Capability) { s.Quiesce(ctx) },
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := open(t, d)
			if !s.Ready(ctx) {
				t.Fatal("setup was already unavailable")
			}
			end(s)
			if s.Ready(ctx) {
				t.Fatal("unavailable setup admitted")
			}
		})
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	s, _ := open(t, d)
	if s.Ready(cancelled) {
		t.Fatal("cancelled call admitted")
	}
}
