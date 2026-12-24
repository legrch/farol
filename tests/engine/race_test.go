//go:build race

package engine

// A race run builds the engine under test with the detector too: its calls run
// there, not in this process, and it ends with status 66 where it found one.
// Such a binary sleeps a second before it exits, which the bounds on an
// engine's end would count.
func init() {
	engineFlags, engineEnvironment = []string{"-race"}, []string{"GORACE=atexit_sleep_ms=0"}
	// An engine of this build takes many times as long, and every step is still
	// failed by the run without the detector.
	faultSample = 9
}
