package process

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type storedDouble struct {
	journalDouble
	result *TerminalResult
	err    error
	loads  []mutation.Identity
}

func (s *storedDouble) LoadProcessTerminal(_ context.Context, id mutation.Identity) (*TerminalResult, error) {
	s.loads = append(s.loads, id)
	return s.result, s.err
}

type observedFake struct {
	ObservationWorkspace
	original ObservedWorkspace
}

func TestObserverOpensOverTheSealsWorkspace(t *testing.T) {
	refusal := errors.New("unobservable")
	observe := ObserveOver(func(original ObservedWorkspace) (*observedFake, error) {
		return &observedFake{original: original}, refusal
	})
	out, err := observe(Seal{WorkspaceID: "work", Root: "/work", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}})
	got := out.(*observedFake).original
	if err != refusal || got.WorkspaceID != "work" || got.Root != "/work" || got.RootIdentity != (authority.RootIdentity{Device: "1", Inode: "2"}) {
		t.Fatal(got, err)
	}
}
