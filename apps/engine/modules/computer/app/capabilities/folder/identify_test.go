package folder

import (
	"context"
	"testing"
)

// unreadOf measures the root that may hang and reports that nothing was found out.
func unreadOf(ctx context.Context, t *testing.T, s *Capability) bool {
	result, err := s.Identify(ctx, hungRoot)
	if err != nil {
		t.Error(err)
	}
	return result != nil && result.Unread
}

// The resume's measurement ends with its caller and leaves the root as one that
// hangs until the read returns.
func TestAMeasurementEndsWithItsCaller(t *testing.T) {
	w, s := opened(t, "ready")
	entered, mounted := make(chan struct{}, 1), make(chan struct{})
	w.onMeasurement(entered, mounted)
	ctx, leave := context.WithCancel(context.Background())
	measured := make(chan bool, 1)
	go func() { measured <- unreadOf(ctx, t, s) }()
	receive(t, entered, "read")
	leave()
	if got := receive(t, measured, "answer"); !got {
		t.Fatal(got)
	}
	if got := unreadOf(context.Background(), t, s); !got {
		t.Fatal(got)
	}
	close(mounted)
	returned(t, s)
	if got := unreadOf(context.Background(), t, s); got {
		t.Fatal(got)
	}
}
