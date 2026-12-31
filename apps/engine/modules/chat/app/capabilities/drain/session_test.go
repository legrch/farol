package drain

import (
	"context"
	"testing"
)

// A fresh session runs the same sequence and tells its failure.
func TestSessionRunsTheRetirementSequence(t *testing.T) {
	o := failing()
	if err := o.capability().Session(context.Background()); err != nil {
		t.Fatal(err)
	}
	o.requireRan(t, retirementOrder...)
	o = failing("publication.freeze")
	if err := o.capability().Session(context.Background()); err == nil || err.Error() != "publication.freeze" {
		t.Fatal(err)
	}
	o.requireRan(t, retirementOrder[:6]...)
}
