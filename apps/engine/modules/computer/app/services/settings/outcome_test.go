package settings

import "testing"

func TestUnknownOutcomeShowsTheLastSnapshot(t *testing.T) {
	s, _ := open(t, verified(t))
	before, err := s.Snapshot(t.Context(), SnapshotQuery{})
	if err != nil {
		t.Fatal(err)
	}
	got := s.unknown(codeUncertain)
	if got.Status != Unknown || got.Code != codeUncertain || got.Sequence != before.Sequence || got.Document.Text("computer.computerId") != computerID {
		t.Fatal(got)
	}
}
