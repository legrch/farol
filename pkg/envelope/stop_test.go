package envelope

import (
	"context"
	"testing"
)

func TestACallAsksTheStopOfItsOwnConnection(t *testing.T) {
	if StopOf(t.Context())(t.Context()) {
		t.Fatal("a Stop stands over a connection that carries none")
	}
	stands := false
	ctx := WithStop(t.Context(), func(context.Context) bool { return stands })
	stopped := StopOf(ctx)
	if stopped(ctx) {
		t.Fatal("a Stop stands before one was raised")
	}
	stands = true
	if !stopped(ctx) {
		t.Fatal("a Stop raised after the call was admitted is not seen")
	}
}
