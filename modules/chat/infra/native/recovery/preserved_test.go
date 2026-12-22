//go:build !darwin

package recovery

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	recoverydomain "github.com/legrch/farol/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

func TestPreservedRecoveryIsRefusedOffDarwin(t *testing.T) {
	if inventory, err := capturePreserved(context.Background(), profile.Binding{}, "op", profile.Root{}); inventory != nil || err != handoff.Refused {
		t.Fatal(inventory, err)
	}
	if err := (&preservedInventory{}).Verify(context.Background(), nil); err != handoff.Refused {
		t.Fatal(err)
	}
	if err := preservedNamespaces(context.Background(), profile.Root{}, profile.Root{}, profile.Root{}, 0); !errors.Is(err, profile.Unsupported) {
		t.Fatal(err)
	}
	if p, err := preserveNonempty(context.Background(), store.PreservedRecoveryInput{}, store.PreservedRecoveryInspection{}, store.PreservedRechecks{}); p != nil || err != recoverydomain.Refused {
		t.Fatal(p, err)
	}
}
