package check

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/check"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

const (
	one   = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	other = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"
)

var (
	ctx     = context.Background()
	refused = failure.New(failure.Refused, "NO")
	unknown = failure.New(failure.Unknown, "LOST")
)

var running = peer.Connection{App: "Farol", Runtime: "live", Connector: 1, Computer: 1}

// effects is the ledger and Computer's connection: it keeps the order of the
// ledger's steps and fails the named one.
type effects struct {
	previous operation.Record
	done     []string
	fail     map[string]error
	ungiven  bool
	intended bool
	result   operation.Result
	over     peer.Connection
	cause    error
}

func (e *effects) Current(context.Context) (peer.Connection, error) { return e.over, e.cause }

func (e *effects) step(name string) error {
	e.done = append(e.done, name)
	return e.fail[name]
}

func (e *effects) Shared(context.Context) (operation.Record, bool, error) {
	return e.previous, e.previous.ID != "", e.fail["read"]
}

func (e *effects) Prepare(context.Context, string) error { return e.step("prepare") }
func (e *effects) Intent(context.Context, string) (bool, error) {
	if err := e.step("intent"); err != nil {
		return false, err
	}
	return !e.ungiven, nil
}

func (e *effects) Retain(_ context.Context, id string, intended bool, result operation.Result) (operation.Record, error) {
	e.intended, e.result = intended, result
	return operation.Record{ID: id}, e.step("retain")
}

func made(t *testing.T) (*Service, *effects) {
	t.Helper()
	e := &effects{fail: map[string]error{}, over: running}
	s, err := New(Dependencies{Gate: &sync.Mutex{}, Ledger: e, Connections: e})
	if err != nil {
		t.Fatal(err)
	}
	return s, e
}

func begin(s *Service, id string) error {
	_, err := s.Begin(ctx, BeginCommand{ID: id, Kind: check.Deep, App: "Farol"})
	return err
}

func begun(t *testing.T) (*Service, *effects) {
	t.Helper()
	s, e := made(t)
	if err := begin(s, one); err != nil {
		t.Fatal(err)
	}
	e.done = nil
	return s, e
}

func did(t *testing.T, e *effects, want ...string) {
	t.Helper()
	if !slices.Equal(e.done, want) {
		t.Fatalf("did %v, want %v", e.done, want)
	}
	e.done = nil
}

func TestEveryPortIsNeeded(t *testing.T) {
	for _, parts := range []Dependencies{
		{Ledger: &effects{}, Connections: &effects{}},
		{Gate: &sync.Mutex{}, Connections: &effects{}},
		{Gate: &sync.Mutex{}, Ledger: &effects{}},
	} {
		if s, err := New(parts); s != nil || !errors.Is(err, ErrDependencies) {
			t.Fatal(s, err)
		}
	}
}

func TestACallerThatLeftChangesNothing(t *testing.T) {
	s, e := begun(t)
	gone, cancel := context.WithCancel(ctx)
	cancel()
	_, begun := s.Begin(gone, BeginCommand{ID: one, Kind: check.Deep, App: "Farol"})
	_, sent := s.Intent(gone, IntentCommand{ID: one})
	_, ended := s.Finish(gone, FinishCommand{ID: one})
	if begun != ErrUnavailable || sent != ErrUnavailable || ended != ErrUnavailable {
		t.Fatal(begun, sent, ended)
	}
	did(t, e)
}
