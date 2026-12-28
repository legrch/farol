//go:build darwin || linux

package launch

import "testing"

// The wire of the drain over the real owners: its behaviour is held beside them.
func TestTheDesktopTakesOneDrain(t *testing.T) {
	p := compose(t)
	methods := p.methods(t)
	for _, step := range []struct{ name, want, data string }{
		{"computer.launch.drain", "ok", "{}"},
		{"computer.launch.drain", "refused EXECUTION_FENCE_ACTIVE_COMPUTER_WORK", ""},
		{"computer.launch.release", "ok", "{}"},
		{"computer.launch.drain", "ok", "{}"},
		{"computer.launch.release", "ok", "{}"},
	} {
		if got, data := ask(t, methods, step.name); got != step.want || data != step.data {
			t.Fatal(step.name, got, data)
		}
	}
}
