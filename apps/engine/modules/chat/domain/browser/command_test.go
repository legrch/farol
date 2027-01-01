package browser

import (
	"fmt"
	"testing"
)

func TestCommandSetHoldsFourValueVariants(t *testing.T) {
	seen := map[string]bool{}
	for _, value := range []Command{PrepareCommand{}, VerifySendCommand{}, SendCommand{}, ObserveCommand{}} {
		value.browserCommand()
		seen[fmt.Sprintf("%T", value)] = true
	}
	if len(seen) != 4 {
		t.Fatal(seen)
	}
}
