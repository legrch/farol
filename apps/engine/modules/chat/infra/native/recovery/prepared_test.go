//go:build darwin || linux

package recovery

import (
	"context"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	handoffpolicy "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

func TestPendingReadsOnlyTheSelectedIntent(t *testing.T) {
	parent := recoveryRoot(t, "", "state")
	root := filepath.Join(parent.Path, "go-core")
	original := recovery.EmptyRecoveryInput{Profile: recovery.RecoveryProfile{ProfileID: "p1", Root: root, Device: 1, Inode: 2}, OwnerID: "owner"}
	raw, err := EncodeIntent(original)
	if err != nil {
		t.Fatal(err)
	}
	in := recovery.PreparedEmptyInput{Original: original, PendingSHA: sha256.Sum256(raw)}
	if _, err := pending(in); err != handoff.Refused {
		t.Fatal("absent intent", err)
	}
	writePrivate(t, PendingPath(root), string(raw))
	got, err := pending(in)
	if want := fileOf(t, PendingPath(root), string(raw)); err != nil || got != want {
		t.Fatalf("pending = %+v, %v, want %+v", got, err, want)
	}
	if converted, err := (Archive{}).Pending(in); err != nil || converted != store.RecoveryFile(got) {
		t.Fatalf("Archive.Pending = %+v, %v", converted, err)
	}
	other := in
	other.Original.OwnerID = "other"
	// The intent's close joins the refusal, as it always did.
	if _, err := pending(other); !errors.Is(err, handoff.Refused) || err.Error() != string(handoff.Refused) {
		t.Fatal("another selection matched", err)
	}
}

func TestArchivedRefusesAnAbsentOrForeignArchive(t *testing.T) {
	parent := recoveryRoot(t, "", "go-core")
	in := recovery.PreparedEmptyInput{Original: recovery.EmptyRecoveryInput{Profile: recovery.RecoveryProfile{ProfileID: "p1", Root: parent.Path}, Selection: recovery.EmptyRecoverySelection{OperationID: "op", Current: handoff.Binding{ChatRoot: journal.Root{Device: 1, Inode: 2}}}}, OriginalSteps: 1}
	if files, err := archived(context.Background(), in, handoffpolicy.RecordValidator{}); files != nil || err == nil {
		t.Fatal(files, err)
	}
	recoveryRoot(t, parent.Path, "chat-retired-op")
	if files, err := NewArchive(handoffpolicy.RecordValidator{}).Archived(context.Background(), in); files != nil || err == nil {
		t.Fatal("foreign archive accepted", files, err)
	}
}
