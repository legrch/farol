package recovery

import (
	"context"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

func TestPendingPathIsTheRootSibling(t *testing.T) {
	for root, want := range map[string]string{
		"/private/tmp/Farol Dev/farol-state/go-core":    "/private/tmp/Farol Dev/farol-state/go-core.empty-recovery.pending",
		"/a/io.github.legrch.farol/farol-state/go-core": "/a/io.github.legrch.farol/farol-state/go-core.empty-recovery.pending",
		"/go-core": "/go-core.empty-recovery.pending",
	} {
		if got := PendingPath(root); got != want {
			t.Errorf("PendingPath(%q) = %q, want %q", root, got, want)
		}
	}
}

func TestArchiveVerifyRefusesMissingEvidence(t *testing.T) {
	if err := (Archive{}).Verify(context.Background(), recovery.RecoveryProfile{}, recovery.RecoveryRoot{}, recovery.RecoveryRoot{}, nil); err != handoff.Refused {
		t.Fatal(err)
	}
}

func TestPreservedArchiveVerifyRefusesMissingEvidence(t *testing.T) {
	if err := (PreservedArchive{}).Verify(context.Background(), recovery.RecoveryProfile{}, recovery.RecoveryRoot{}, recovery.RecoveryRoot{}, nil); err != handoff.Refused {
		t.Fatal(err)
	}
}

func TestEvidenceCopiesEveryPreservedValue(t *testing.T) {
	p := &Preservation{Archive: profile.Root{Path: "/p/chat-retired-x", Inode: 4}, NewChat: profile.Root{Path: "/p/chat", Inode: 6}, Files: map[string]File{"chat-lifecycle.json": {Inode: 7, SHA256: [32]byte{1}}}, PendingDigest: [32]byte{2}, PendingIdentity: File{Inode: 8}}
	got := evidence(p)
	want := &store.RecoveryPreservation{Archive: recovery.RecoveryRoot{Path: "/p/chat-retired-x", Inode: 4}, NewChat: recovery.RecoveryRoot{Path: "/p/chat", Inode: 6}, Files: map[string]store.RecoveryFile{"chat-lifecycle.json": {Inode: 7, SHA256: [32]byte{1}}}, PendingDigest: [32]byte{2}, PendingIdentity: store.RecoveryFile{Inode: 8}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("evidence = %+v", got)
	}
}
