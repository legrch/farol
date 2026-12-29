package registry

import (
	"context"
	"testing"
	"time"
)

// How a look at a running command waits, by the test's own clock.
func TestLooksAtACommand(t *testing.T) {
	transcripts := object(read(t, golden+"sessions/shell-read.json"))
	for _, name := range transcripts.Keys() {
		value, _ := transcripts.Member(name)
		r := recorded(t, object(value))
		s := r.open(t)
		for i, params := range r.calls {
			s.engine.again = r.waits[i] != "< 1 s"
			began := s.clock.Now()
			s.call(t, params.Text("name"), arguments(params), r.results[i])
			waited := s.clock.Now().Sub(began)
			within := map[string]bool{"< 1 s": waited < time.Second, "1 to 8 s": waited >= time.Second && waited < lookTime, "8 s or more": waited == lookTime}
			if !within[r.waits[i]] {
				t.Errorf("%s: waited %v, recorded %s", name, waited, r.waits[i])
			}
		}
	}
}

// A look ends with the answer it has when nobody waits for it any more.
func TestALookEndsWithItsConnection(t *testing.T) {
	transcripts := object(read(t, golden+"sessions/shell-read.json"))
	tried := 0
	for i, wait := range []string{"8 s or more"} {
		for _, name := range transcripts.Keys() {
			value, _ := transcripts.Member(name)
			r := recorded(t, object(value))
			if r.waits[0] != wait || len(r.calls) != 1 {
				continue
			}
			tried++
			s := r.open(t)
			s.engine.again = true
			close(s.gate.over)
			if _, err := s.Call(context.Background(), r.calls[0].Text("name"), arguments(r.calls[0])); err != nil || len(s.engine.asked) != 1 {
				t.Errorf("%d %s: asked %d times, %v", i, name, len(s.engine.asked), err)
			}
		}
	}
	if tried == 0 {
		t.Error("no recorded look lasts")
	}
}
