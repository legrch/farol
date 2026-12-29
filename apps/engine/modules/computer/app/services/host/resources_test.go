package host

import (
	"context"
	"errors"
	"testing"
)

func TestResourcesAreCheckedAgainBeforeUse(t *testing.T) {
	plain := New(Dependencies{})
	push(t, plain, 1, Snapshot{Resources: &Resources{Executable: "/app/run", Directory: "/app/code"}})
	if got, err := plain.Resources(t.Context(), ResourcesQuery{}); err != nil || *got != (ResourcesResult{Executable: "/app/run", Directory: "/app/code"}) {
		t.Fatal(got, err)
	}
	var moved bool
	s := New(Dependencies{Recheck: func(context.Context, string, string) error {
		if moved {
			return errors.New("changed")
		}
		return nil
	}})
	if _, err := s.Resources(t.Context(), ResourcesQuery{}); !errors.Is(err, errResources) {
		t.Fatal(err)
	}
	push(t, s, 1, Snapshot{Resources: &Resources{Executable: "/app/run", Directory: "/app/code"}})
	if got, err := s.Resources(t.Context(), ResourcesQuery{}); err != nil || *got != (ResourcesResult{Executable: "/app/run", Directory: "/app/code"}) {
		t.Fatal(got, err)
	}
	moved = true
	if got, err := s.Resources(t.Context(), ResourcesQuery{}); !errors.Is(err, errResources) || got != nil {
		t.Fatal(got, err)
	}
}

func TestFactsAnswerWhileResourcesAreChecked(t *testing.T) {
	var s *Service
	s = New(Dependencies{Recheck: func(_ context.Context, directory, executable string) error {
		if directory != "/app/code" || executable != "/app/run" {
			t.Fatal(directory, executable)
		}
		push(t, s, 2, Snapshot{Quit: true})
		if !facts(t, s).Closed {
			t.Error("not closed")
		}
		return nil
	}})
	push(t, s, 1, Snapshot{Resources: &Resources{Executable: "/app/run", Directory: "/app/code"}})
	if _, err := s.Resources(t.Context(), ResourcesQuery{}); err != nil {
		t.Fatal(err)
	}
}
