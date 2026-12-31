package browser

import (
	"fmt"
	"testing"
)

func TestCommandSetHoldsSixValueVariants(t *testing.T) {
	seen := map[string]bool{}
	for _, value := range []Command{PrepareCommand{}, VerifySendCommand{}, SendCommand{}, ObserveCommand{}, CancelCommand{}, DisposeCommand{}} {
		value.browserCommand()
		seen[fmt.Sprintf("%T", value)] = true
	}
	if len(seen) != 6 {
		t.Fatal(seen)
	}
}
