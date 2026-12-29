package custody

import "testing"

func TestUnknownShowsTheCurrentDocument(t *testing.T) {
	s, _ := service(t)
	got := s.unknown(t.Context(), "unknown")
	if got.Status != Unknown || got.Code != "unknown" || got.Document != s.deps.Records.Current(t.Context()) {
		t.Fatal(got)
	}
}
