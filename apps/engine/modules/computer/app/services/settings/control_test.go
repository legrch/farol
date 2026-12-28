package settings

import "testing"

// The owner of the tasks reads the last measurement, in a launch without settings
// too.
func TestTheOwnerOfTheTasksReadsTheMeasurement(t *testing.T) {
	if (Measurements{}).Last() != nil || (Measurements{Settings: New(Dependencies{})}).Last() != nil {
		t.Fatal("something was invented")
	}
}
