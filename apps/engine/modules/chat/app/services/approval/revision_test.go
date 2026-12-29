package approval

import (
	"context"
	"testing"

	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

func TestZeroServicesAreRefused(t *testing.T) {
	for _, s := range []*Service{nil, {}} {
		if g, err := approveOn(s, context.Background(), "id", 0, observation()); g != nil || err != domainapproval.Invalid {
			t.Fatal(err)
		}
		if _, err := revokeOn(s, context.Background(), 0); err != domainapproval.Invalid {
			t.Fatal(err)
		}
		if _, err := revisionOf(s, context.Background()); err != domainapproval.Invalid {
			t.Fatal(err)
		}
	}
}
