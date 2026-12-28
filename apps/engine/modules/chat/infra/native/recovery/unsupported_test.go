//go:build !darwin && !linux

package recovery

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	recoverydomain "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

func TestNamespacesAndTaskAreUnsupported(t *testing.T) {
	if err := Namespaces(context.Background(), profile.Root{}, profile.Root{}, profile.Root{}, 1); !errors.Is(err, profile.Unsupported) {
		t.Fatal(err)
	}
	if err := WithTask(context.Background(), profile.Root{}, func() error { t.Fatal("visited"); return nil }); !errors.Is(err, profile.Unsupported) {
		t.Fatal(err)
	}
}

func TestPreservationIsRefusedOffDarwin(t *testing.T) {
	if err := Verify(context.Background(), profile.Binding{}, profile.Root{}, profile.Root{}, &Preservation{}); err != handoff.Refused {
		t.Fatal(err)
	}
	if err := RefusePending(profile.Binding{}); err != handoff.Refused {
		t.Fatal(err)
	}
}

func TestPreparedEvidenceIsRefusedOffDarwin(t *testing.T) {
	if _, err := pending(recoverydomain.PreparedEmptyInput{}); err != handoff.Refused {
		t.Fatal(err)
	}
	if files, err := archived(context.Background(), recoverydomain.PreparedEmptyInput{}, nil); files != nil || err != handoff.Refused {
		t.Fatal(files, err)
	}
}

func TestPreserveIsRefusedOffDarwin(t *testing.T) {
	if p, err := preserve(context.Background(), recoverydomain.EmptyRecoveryInput{}, recoverydomain.EmptyRecoveryInspection{}, store.RecoveryRechecks{}); p != nil || err != handoff.Refused {
		t.Fatal(p, err)
	}
}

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
	if p, err := preserveNonempty(context.Background(), recoverydomain.PreservedRecoveryInput{}, recoverydomain.PreservedRecoveryInspection{}, store.PreservedRechecks{}); p != nil || err != recoverydomain.Refused {
		t.Fatal(p, err)
	}
}
