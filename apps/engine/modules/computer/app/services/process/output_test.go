package process

import (
	"context"
	"testing"
)

func TestFinalDisclosureRevocationAndMalformedOffsets(t *testing.T) {
	s, _, e, _, p := setup(t)
	start(t, s)
	p.child.observation.Stdout = []byte("abc")
	p.child.observation.StdoutBytes = 3
	p.child.observation.StdoutNext = 3
	p.child.afterRead = func() { e.revoked = true }
	out, err := s.Output(context.Background(), OutputCommand{Handle: "owned-child"})
	if err == nil || out != nil {
		t.Fatal("disclosed after revoke")
	}
	e.revoked = false
	p.child.afterRead = nil
	p.child.observation.StdoutNext = 4
	out, err = s.Output(context.Background(), OutputCommand{Handle: "owned-child"})
	if out != nil {
		t.Fatal("malformed bytes disclosed")
	}
	unknown(t, err)
}

func TestOwningHandleCannotDriftOrSelectReplacement(t *testing.T) {
	s, _, _, _, p := setup(t)
	start(t, s)
	p.child.handle = "replacement"
	if out, err := s.Output(context.Background(), OutputCommand{Handle: "owned-child"}); out != nil || err == nil || p.child.reads != 0 {
		t.Fatal("drifting producer was read")
	}
	if out, err := s.Stop(context.Background(), StopCommand{Handle: "replacement"}); out != nil || err == nil || p.child.cancels != 0 {
		t.Fatal("body selected replacement")
	}
	if out, err := s.Dispatch(context.Background(), DispatchCommand{"operation"}); out != nil || err == nil || p.calls != 1 {
		t.Fatal("start reselected owning handle")
	}
	p.child.handle = "owned-child"
	if out, err := s.Dispatch(context.Background(), DispatchCommand{"operation"}); out != nil || err == nil {
		t.Fatal("handle drift unknown was cleared")
	}
}
