package registry

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// life is a process whose end the test decides.
type life struct {
	mu                sync.Mutex
	stopping, closing bool
	entered           int
	unknown           int
	overdue           chan struct{}
	left              chan struct{}
}

func newLife() *life { return &life{overdue: make(chan struct{}), left: make(chan struct{}, 8)} }

func (l *life) Enter() func() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		return nil
	}
	l.entered++
	return func() {
		l.mu.Lock()
		l.entered--
		l.mu.Unlock()
		l.left <- struct{}{}
	}
}

func (l *life) set(stopping, closing bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stopping, l.closing = stopping, closing
}

func (l *life) Stopping() bool           { l.mu.Lock(); defer l.mu.Unlock(); return l.stopping }
func (l *life) Closing() bool            { l.mu.Lock(); defer l.mu.Unlock(); return l.closing }
func (l *life) Overdue() <-chan struct{} { return l.overdue }
func (l *life) EffectUnknown()           { l.mu.Lock(); defer l.mu.Unlock(); l.unknown++ }

// The transcripts of a connection that ends under its calls. What the process
// does then is told by the lifecycle; what a call is answered is the registry's.
func TestShutdownTranscripts(t *testing.T) {
	transcripts := object(read(t, golden+"transcripts/shutdown.json"))
	compared := 0
	for _, name := range transcripts.Keys() {
		value, _ := transcripts.Member(name)
		r := recorded(t, object(value))
		if len(r.calls) == 0 {
			continue
		}
		compared++
		t.Run(name, func(t *testing.T) {
			l := newLife()
			s := open(t, r.capabilities, r.exchanges, l)
			s.engine.hold, s.engine.seen = make(chan struct{}), make(chan struct{})
			got := make([]chan []byte, len(r.calls))
			for i, params := range r.calls {
				got[i] = make(chan []byte, 1)
				go func() {
					out, err := s.Call(context.Background(), params.Text("name"), arguments(params))
					if err != nil {
						t.Error(err)
					}
					got[i] <- out
				}()
				<-s.engine.seen
			}
			stop := slices.ContainsFunc(object(value).List("input"), func(entry any) bool { return object(entry).Text("do") == "engine stop" })
			l.set(stop, !stop || !strings.Contains(name, "Stop the engine settles"))
			late := strings.Contains(name, "after the grace") || strings.Contains(name, "never answered")
			if late {
				close(l.overdue)
			} else {
				close(s.engine.hold)
			}
			for i := range r.calls {
				if err := s.engine.compare(r.results[i], string(<-got[i])); err != nil {
					t.Errorf("%s: %v", r.calls[i].Text("name"), err)
				}
			}
			if late {
				// The calls stay under way until the engine lets go of them.
				if l.mu.Lock(); l.entered != len(r.calls) || l.unknown == 0 {
					t.Errorf("%d under way, %d unknown", l.entered, l.unknown)
				}
				l.mu.Unlock()
				close(s.engine.hold)
			}
			for range r.calls {
				<-l.left
			}
		})
	}
	if compared < 5 {
		t.Errorf("%d cases", compared)
	}
}

// A call that its caller gave up gets no answer in the protocol; what the
// registry then says decides what the process tells of its effects.
func TestCancelledCalls(t *testing.T) {
	transcripts := object(read(t, golden+"transcripts/cancellation.json"))
	for name, want := range map[string]struct {
		status, code string
		unknown      int
	}{
		"before dispatch":                         {"refused", codeAbortedBefore, 0},
		"computer_workspace_read after dispatch":  {"unknown", codeAbortedAfter, 0},
		"computer_workspace_write after dispatch": {"unknown", codeAbortedAfter, 1},
	} {
		value, _ := transcripts.Member(name)
		r := recorded(t, object(value))
		for i := range r.exchanges {
			if r.exchanges[i].reply == nil {
				r.exchanges[i].err = failure.New(failure.Refused, "GOLDEN")
			}
		}
		l := newLife()
		s := open(t, r.capabilities, r.exchanges, l)
		ctx, cancel := context.WithCancel(context.Background())
		if len(r.exchanges) == 0 {
			cancel()
		} else {
			s.engine.seen, s.engine.hold = make(chan struct{}, 1), make(chan struct{})
			go func() { <-s.engine.seen; cancel(); close(s.engine.hold) }()
		}
		raw, err := s.Call(ctx, r.calls[0].Text("name"), arguments(r.calls[0]))
		cancel()
		decoded, _ := document.Decode(raw)
		answer := object(decoded).At("structuredContent")
		if err != nil || answer.Text("status") != want.status || answer.Text("code") != want.code || l.unknown != want.unknown || r.results[0] != nil {
			t.Errorf("%s: %s %v, %d unknown", name, raw, err, l.unknown)
		}
	}
}

// The connection ends after the request went out. The recorded server names the
// end by another code; the words and all else are the same.
func TestLostReplies(t *testing.T) {
	transcripts := object(read(t, golden+"transcripts/lost-reply.json"))
	for _, name := range transcripts.Keys() {
		value, _ := transcripts.Member(name)
		r := recorded(t, object(value))
		l := newLife()
		s := open(t, r.capabilities, r.exchanges, l)
		raw, err := s.Call(context.Background(), name, arguments(r.calls[0]))
		got := strings.ReplaceAll(string(raw), "connector_transport_failed", "connector_transport_ended")
		if err != nil || s.engine.compare(r.results[0], got) != nil {
			t.Errorf("%s: %s %v", name, raw, err)
		}
		if want := btoi(name != "computer_workspace_read"); l.unknown != want || len(s.engine.asked) != 1 {
			t.Errorf("%s: %d unknown, asked %v", name, l.unknown, s.engine.asked)
		}
	}
}

func btoi(held bool) int {
	if held {
		return 1
	}
	return 0
}

func TestAStoppingProcessTakesNoCall(t *testing.T) {
	for _, state := range [][2]bool{{true, false}, {false, true}} {
		l := newLife()
		s := open(t, nil, nil, l)
		l.set(state[0], state[1])
		raw, err := s.Call(context.Background(), "computer_workspace_catalogue", nil)
		if err != nil || !strings.Contains(string(raw), `"status":"refused","code":"COMPUTER_MCP_STOPPING"`) || l.entered != 0 {
			t.Errorf("%v: %s %v", state, raw, err)
		}
	}
}

// A label that is no name gives way to the workspace's ID.
func TestReadOnlyNamesTheWorkspace(t *testing.T) {
	r := recorded(t, object(read(t, golden+"transcripts/read-only.json")))
	for label, want := range map[string]string{"": "workspace", "Mine": "Mine", "a\nb": "workspace", strings.Repeat("é", 121): "workspace"} {
		s := r.open(t)
		s.labels["workspace"] = label
		raw, err := s.Call(context.Background(), r.calls[0].Text("name"), arguments(r.calls[0]))
		if err != nil || !strings.Contains(string(raw), "Workspace "+want+" is Read only.") {
			t.Errorf("%q: %s %v", label, raw, err)
		}
	}
}
