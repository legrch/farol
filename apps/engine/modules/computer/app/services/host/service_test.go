package host

import (
	"context"
	"testing"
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

func TestOnlyANewerPushChangesAnything(t *testing.T) {
	s := New(Dependencies{})
	if !push(t, s, 5, Snapshot{Fresh: true}) {
		t.Fatal("first push")
	}
	for _, counter := range []uint64{5, 4, 0} {
		if push(t, s, counter, Snapshot{Quit: true, Configuring: true}) {
			t.Fatal("taken", counter)
		}
	}
	got := facts(t, s)
	if got.Closed || got.Configuring || !got.Fresh {
		t.Fatalf("%+v", got)
	}
	if !push(t, s, 6, Snapshot{Configuring: true}) {
		t.Fatal("newer")
	}
	if got := facts(t, s); !got.Configuring || got.Fresh {
		t.Fatalf("%+v", got)
	}
}
