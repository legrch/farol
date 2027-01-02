package publication

import "testing"

func TestSourceTakesOnlyTheMeasurementOfItsOwnExecutable(t *testing.T) {
	source := Source{ExecutableSHA256: "own"}
	message := &Control{Kind: messageKind}
	if got := source.With(nil); got.Measured || got.Message != nil {
		t.Fatal(got)
	}
	if got := source.With(&Controls{
		ExecutableSHA256: "other",
		Message:          message,
		MessageLacking:   true,
	}); got.Measured || got.Message != nil {
		t.Fatal("another executable's measurement", got)
	}
	if got := source.With(&Controls{
		ExecutableSHA256: "own",
		Message:          message,
		MessageLacking:   true,
	}); !got.Measured || got.Message != message {
		t.Fatal(got)
	}
	if source.WellFormed(false) || source.WellFormed(true) {
		t.Fatal("an empty source is well formed")
	}
}
