package folder

import (
	"context"
	"testing"
)

// The resume's measurement ends with its caller and leaves the root as one that
// hangs until the read returns.
func TestAMeasurementEndsWithItsCaller(t *testing.T) {
	w, s := opened(t, "ready")
	entered, mounted := make(chan struct{}, 1), make(chan struct{})
	w.onMeasurement(entered, mounted)
	ctx, leave := context.WithCancel(context.Background())
	measured := make(chan *IdentifyResult, 1)
	go func() { measured <- must[*IdentifyResult](t)(s.Identify(ctx, IdentifyQuery{Root: hungRoot})) }()
	receive(t, entered, "read")
	leave()
	if got := receive(t, measured, "answer"); !got.Unread {
		t.Fatal(got)
	}
	if got := must[*IdentifyResult](t)(s.Identify(context.Background(), IdentifyQuery{Root: hungRoot})); !got.Unread {
		t.Fatal(got)
	}
	close(mounted)
	returned(t, s)
	if got := must[*IdentifyResult](t)(s.Identify(context.Background(), IdentifyQuery{Root: hungRoot})); got.Unread {
		t.Fatal(got)
	}
}
