package host

import "testing"

func TestLeavingAnUnknownOperationIsNoError(t *testing.T) {
	serve(t).ok("computer.desktop.leave", `{"operationId":"never"}`, `{}`)
}
