package browser

import (
	"fmt"
	"testing"
)

func TestReplySetHoldsFourValueVariants(t *testing.T) {
	seen := map[string]bool{}
	for _, value := range []Reply{PreparedReply{}, VerifiedReply{}, SentReply{}, ObserveResponse{}} {
		value.browserReply()
		seen[fmt.Sprintf("%T", value)] = true
	}
	if len(seen) != 4 {
		t.Fatal(seen)
	}
}
