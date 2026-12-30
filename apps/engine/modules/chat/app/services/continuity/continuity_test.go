package continuity

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// engine is the provider of continuity.
type engine struct {
	effects []string
	fail    map[string]error
}

func newEngine() *engine { return &engine{fail: map[string]error{}} }

func (e *engine) Known(context.Context, session.SummaryAsk, session.Original) (session.SummaryReceipt, bool, error) {
	e.effects = append(e.effects, "known")
	return session.SummaryReceipt{}, false, nil
}

func (e *engine) Conclude(context.Context, session.SummaryAsk) error {
	e.effects = append(e.effects, "conclude")
	return e.fail["conclude"]
}

func refused(t *testing.T, err error, want failureCode) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("%v want %s", err, want)
	}
}

func TestContinuityNeedsAnOwnerAndAProfile(t *testing.T) {
	for _, deps := range []ContinuityDependencies{{Owner: "o"}, {Profile: "p"}} {
		_, err := NewContinuity(deps)
		refused(t, err, optionsInvalid)
	}
}

// The mode is the last segment of the model, as earlier versions named the
// contexts that are still on disk.
func TestNamesBindingsAsEarlierVersionsDid(t *testing.T) {
	c, err := NewContinuity(ContinuityDependencies{Owner: "owner-1", Profile: "profile-1", Gate: &sync.Mutex{}})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.binding("thread-1", binding.ModelID); got != binding {
		t.Errorf("%+v", got)
	}
	for model, mode := range map[string]string{"plain": "plain", "a/": "default"} {
		if got := c.binding("thread-1", model); got.Mode != mode {
			t.Errorf("%s: %s", model, got.Mode)
		}
	}
}

func TestOneTaskDoesNotWaitForAnother(t *testing.T) {
	c, err := NewContinuity(ContinuityDependencies{Owner: "owner-1", Profile: "profile-1", Store: newMemory(),
		Tasks: stored{}, Fences: &fences{}, Engine: newEngine(), Gate: &sync.Mutex{}})
	if err != nil {
		t.Fatal(err)
	}
	end, err := c.turn(bg, "thread-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Delete(bg, DeleteCommand{TaskID: "thread-2"}); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(bg)
	cancel()
	if _, err := c.Delete(canceled, DeleteCommand{TaskID: "thread-1"}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	waiting, stop := context.WithCancel(bg)
	done := make(chan error)
	go func() { _, err := c.Delete(waiting, DeleteCommand{TaskID: "thread-1"}); done <- err }()
	select {
	case err := <-done:
		t.Fatal("ran beside the other call", err)
	default:
	}
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	end()
	if _, err := c.Delete(bg, DeleteCommand{TaskID: "thread-1"}); err != nil {
		t.Error(err)
	}
}
