package resume

import "testing"

func TestBeforeTheLaunchACommandLeavesNothing(t *testing.T) {
	w := compose(t, marked(ready()))
	w.answered()
	w.expect("")
}

// answered is one product command's end, with the run it leaves.
func (w *world) answered() {
	w.t.Helper()
	w.service.Answered()
	w.idle()
}
