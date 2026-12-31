package browser

import (
	"fmt"
	"testing"
)

func TestReplySetHoldsSixValueVariants(t *testing.T) {
	seen := map[string]bool{}
	for _, value := range []Reply{PreparedReply{}, VerifiedReply{}, SentReply{}, ObserveResponse{}, CancelledReply{}, DisposedReply{}} {
		value.browserReply()
		seen[fmt.Sprintf("%T", value)] = true
	}
	if len(seen) != 6 {
		t.Fatal(seen)
	}
}
