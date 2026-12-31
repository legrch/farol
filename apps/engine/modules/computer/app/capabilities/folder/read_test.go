package folder

import (
	"context"
	"errors"
	"testing"
)

func TestAReadAnswersItsFailureAndIsNotMadeOnceItsBoundIsSpent(t *testing.T) {
	_, s := opened(t, "ready")
	failure := errors.New("SYNTHETIC_IO")
	if err := s.Read(context.Background(), context.Background(), hungRoot, func(context.Context) error { return failure }); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	spent, end := context.WithCancel(context.Background())
	end()
	err := s.Read(context.Background(), spent, hungRoot, func(context.Context) error { t.Error("read"); return nil })
	if !unread(err) {
		t.Fatal(err)
	}
}
