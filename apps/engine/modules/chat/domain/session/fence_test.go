package session

import "testing"

func TestRecordsComeDownUnlessTheyAreAllThatHolds(t *testing.T) {
	for name, c := range map[string]struct {
		fence Fence
		want  bool
	}{
		"nothing stood":               {Fence{Status: FenceUntouched}, true},
		"reconciled":                  {Fence{Status: FenceReconciled}, true},
		"held by the sentinel":        {Fence{Status: FenceKept, Held: true}, true},
		"not even the sentinel holds": {Fence{Status: FenceKept}, false},
	} {
		if got := c.fence.Lowers(); got != c.want {
			t.Error(name, got)
		}
	}
}
