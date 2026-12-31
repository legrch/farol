package settings

import "testing"

// A later measurement is its own to take back.
func TestAMeasurementIsTakenBackOnlyByItself(t *testing.T) {
	s, _ := open(t, verified(t))
	first := s.beside(measuredOf(chosenDigest, true))()
	second := s.beside(measuredOf(otherDigest, true))()
	first()
	if got := provenOf(t, s); got == nil || got.ExecutableSHA256 != otherDigest {
		t.Fatalf("the later one was taken back: %+v", got)
	}
	second()
	if got := provenOf(t, s); got == nil || got.ExecutableSHA256 != chosenDigest {
		t.Fatalf("held %+v", got)
	}
}

// The owner of the tasks reads the last measurement, in a launch without settings
// too.
func TestTheOwnerOfTheTasksReadsTheMeasurement(t *testing.T) {
	if (*Capability)(nil).Measured() != nil || New(Dependencies{}).Measured() != nil {
		t.Fatal("something was invented")
	}
}
