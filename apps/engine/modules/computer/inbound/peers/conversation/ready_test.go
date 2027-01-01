package conversation

import (
	"context"
	"testing"
)

func (o observation) Ready(context.Context) bool {
	return o.err == nil
}

func TestReadyRequiresAnOwner(t *testing.T) {
	ctx := context.Background()
	if New(nil).Ready(ctx) || (*Server)(nil).Ready(ctx) || !New(observation{}).Ready(ctx) {
		t.Fatal("readiness did not follow the owner")
	}
}
