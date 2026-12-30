package handoff

import (
	"context"
	"testing"
)

func TestEachMissingEvidence(t *testing.T) {
	s, m, p := prepared(t)
	if err := observe(context.Background(), s, terminal(p, [32]byte{9})); err != Refused {
		t.Fatal("omitted ACK allowed", err)
	}
	if _, err := consumeOnce(s, context.Background(), p, consumption()); err != Refused {
		t.Fatal("missing ACK/terminal allowed", err)
	}
	if m.calls != 1 {
		t.Fatal("refused operation performed IO")
	}
	s, m, p, d := acknowledged(t)
	if _, err := consumeOnce(s, context.Background(), p, consumption()); err != Refused {
		t.Fatal("missing terminal allowed", err)
	}
	if d == ([32]byte{}) || m.calls != 2 {
		t.Fatal("ACK missing")
	}
	m.head.Record.Origin = ""
	m.head.Digest = [32]byte{8}
	if err := observe(context.Background(), s, terminal(p, d)); err != Unknown {
		t.Fatal("omitted origin allowed", err)
	}
}
