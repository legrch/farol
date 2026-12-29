package host

import (
	"context"
	"testing"
)

func enter(t *testing.T, s *Service, operation string, kind Kind) Admission {
	t.Helper()
	result, err := s.Enter(context.Background(), EnterCommand{Operation: operation, Kind: kind})
	if err != nil {
		t.Fatal(err)
	}
	return result.Admission
}

func leave(t *testing.T, s *Service, operation string) {
	t.Helper()
	if _, err := s.Leave(context.Background(), LeaveCommand{Operation: operation}); err != nil {
		t.Fatal(err)
	}
}

func quiet(t *testing.T, s *Service) func() {
	t.Helper()
	result, err := s.Quiet(context.Background(), QuietCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return result.Release
}

func TestQuietStandsOnlyOverNothingUnderWay(t *testing.T) {
	for name, under := range map[string]func(*Service){
		"a task":    func(s *Service) { enter(t, s, "one", ChatTask) },
		"an edit":   func(s *Service) { enter(t, s, "one", Edit) },
		"configure": func(s *Service) { push(t, s, 2, Snapshot{Configuring: true}) },
		"Quit":      func(s *Service) { push(t, s, 2, Snapshot{Quit: true}) },
		"an update": func(s *Service) { push(t, s, 2, Snapshot{Update: true}) },
	} {
		s := open(t)
		under(s)
		if quiet(t, s) != nil {
			t.Fatal(name)
		}
	}
}

// asked is the quiet of an update; its release is nil where it has to wait.
func asked(t *testing.T, s *Service) func() {
	t.Helper()
	result, err := s.Quiet(context.Background(), QuietCommand{Update: true})
	if err != nil {
		t.Fatal(err)
	}
	return result.Release
}
