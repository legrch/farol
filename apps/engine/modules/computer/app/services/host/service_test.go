package host

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func push(t *testing.T, s *Service, counter uint64, snapshot Snapshot) bool {
	t.Helper()
	result, err := s.Push(context.Background(), PushCommand{Counter: counter, Snapshot: snapshot})
	if err != nil {
		t.Fatal(err)
	}
	return result.Applied
}

func facts(t *testing.T, s *Service) FactsResult {
	t.Helper()
	result, err := s.Facts(context.Background(), FactsQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return *result
}

// open is an owner the desktop has pushed to, with nothing under way.
func open(t *testing.T) *Service {
	t.Helper()
	s := New(Dependencies{})
	push(t, s, 1, Snapshot{})
	return s
}

func TestBeforeTheFirstPushEveryAnswerIsTheCarefulOne(t *testing.T) {
	s := New(Dependencies{})
	careful := FactsResult{Closed: true, Agent: true, Configuring: true, Editing: true, Task: true}
	if got := facts(t, s); !reflect.DeepEqual(got, careful) {
		t.Fatalf("%+v", got)
	}
	if entered := enter(t, s, "one", ChatTask); entered != Closed {
		t.Fatal(entered)
	}
	if quiet(t, s) != nil {
		t.Fatal("quiet over an unknown desktop")
	}
	// A counter of zero is a first push too.
	if !push(t, s, 0, Snapshot{}) || facts(t, s).Closed {
		t.Fatal(facts(t, s))
	}
}

func TestOnlyANewerPushChangesAnything(t *testing.T) {
	s := New(Dependencies{})
	fence := &connector.FenceRecovery{Status: "recovered"}
	if !push(t, s, 5, Snapshot{Fresh: true, Fence: fence}) {
		t.Fatal("first push")
	}
	fence.Status = "changed by the caller"
	for _, counter := range []uint64{5, 4, 0} {
		if push(t, s, counter, Snapshot{Quit: true, Agent: true, Configuring: true}) {
			t.Fatal("taken", counter)
		}
	}
	got := facts(t, s)
	if got.Closed || got.Agent || got.Configuring || !got.Fresh || got.Fence.Status != "recovered" {
		t.Fatalf("%+v %+v", got, got.Fence)
	}
	if !push(t, s, 6, Snapshot{Agent: true, Configuring: true}) {
		t.Fatal("newer")
	}
	if got := facts(t, s); !got.Agent || !got.Configuring || got.Fresh || got.Fence != nil {
		t.Fatalf("%+v", got)
	}
}

func TestOnlyACalledOffUpdateOpensAgain(t *testing.T) {
	s := open(t)
	push(t, s, 2, Snapshot{Update: true})
	if !facts(t, s).Closed {
		t.Fatal("an update closes")
	}
	push(t, s, 3, Snapshot{})
	if facts(t, s).Closed {
		t.Fatal("a called off update opens")
	}
	push(t, s, 4, Snapshot{Quit: true, Update: true})
	push(t, s, 5, Snapshot{})
	if !facts(t, s).Closed {
		t.Fatal("Quit never opens")
	}
}

func TestTheReleaseOfAnAgentAdmissionIsRecordedAndAPushEndsIt(t *testing.T) {
	s := open(t)
	if _, err := s.Agent(context.Background(), AgentCommand{Running: true}); err != nil {
		t.Fatal(err)
	}
	if !facts(t, s).Agent {
		t.Fatal("not recorded")
	}
	push(t, s, 2, Snapshot{})
	if facts(t, s).Agent {
		t.Fatal("not ended")
	}
}

// Whoever holds the settings turn asks Closed there while the push of a Quit
// arrives: neither waits for the other, whatever else is under way.
func TestAQuitIsPushedWhileADrainAsksInsideItsTurn(t *testing.T) {
	s := open(t)
	release := quiet(t, s)
	var turn sync.Mutex
	turn.Lock()
	defer turn.Unlock()
	done := make(chan bool)
	go func() {
		result, err := s.Push(context.Background(), PushCommand{Counter: 2, Snapshot: Snapshot{Quit: true}})
		done <- err == nil && result.Applied
	}()
	select {
	case applied := <-done:
		if !applied || !facts(t, s).Closed {
			t.Fatal("not taken")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the push waited")
	}
	release()
}
