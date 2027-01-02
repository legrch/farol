//go:build darwin || linux

package result

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
)

func TestNativeResultCreateOpenExclusiveClaimAndHistoricalRead(t *testing.T) {
	root := nativeResultRoot(t)
	child := filepath.Join(root.Path, resultChild)
	if n, err := NewNative(context.Background(), context.Background(), root, scopeFixture(), TextLimits(), "open"); n != nil || !errors.Is(err, Refused) {
		t.Fatal("open created missing storage", err)
	}
	if _, err := os.Lstat(child); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("open changed missing child", err)
	}
	n := nativeResultOwner(t, root, scopeFixture(), TextLimits(), "create")
	q := conversationResultFixture()
	r := nativeResultRetain(t, n, q)
	if !r.Publication.Valid() || r.Publication.Root != root.Identity {
		t.Fatal("native publication invalid")
	}
	var s unix.Stat_t
	if err := unix.Lstat(child, &s); err != nil {
		t.Fatal(err)
	}
	if !resultQualified(s, r.Publication.StorageRoot) {
		t.Fatal("physical storage root differs")
	}
	for _, mode := range []string{"create", "open"} {
		if other, err := NewNative(context.Background(), context.Background(), root, scopeFixture(), TextLimits(), mode); other != nil || !errors.Is(err, Refused) {
			t.Fatal("existing/live child admitted", mode, err)
		}
	}
	duplicate, err := n.RetainResult(context.Background(), q)
	if err != nil || *duplicate != *r {
		t.Fatal("live exact duplicate", err)
	}
	entries, err := os.ReadDir(child)
	if err != nil || len(entries) != 3 {
		t.Fatal("unexpected native inventory", err)
	}
	for _, entry := range entries {
		if entry.Name() != resultClaim && (!strings.HasPrefix(entry.Name(), resultKey(q)+".") || strings.Contains(entry.Name(), q.Binding.OperationID)) {
			t.Fatal("raw ID/content entered filename")
		}
		var meta unix.Stat_t
		if err := unix.Lstat(filepath.Join(child, entry.Name()), &meta); err != nil || !descriptor.Private(meta, unix.S_IFREG, 0600, root.Identity.OwnerUID) {
			t.Fatal("record/claim physical mode", err)
		}
	}
	request, err := n.ReadResult(context.Background(), resultReadFixture(r))
	if err != nil || request.Conversation != q.Conversation || !bytes.Equal(request.Payload, q.Payload) {
		t.Fatal("native readback", err)
	}
	request.Payload[0] = 'X'
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	nextScope := scopeFixture()
	nextScope.BackendGeneration = "successor"
	next := nativeResultOwner(t, root, nextScope, TextLimits(), "open")
	original, err := next.ReadResult(context.Background(), resultReadFixture(r))
	if err != nil || original.Binding != q.Binding || !bytes.Equal(original.Payload, q.Payload) {
		t.Fatal("historical exact read lost", err)
	}
	if _, err := next.RetainResult(context.Background(), q); !errors.Is(err, Mismatch) {
		t.Fatal("old scope retained", err)
	}
	newQ := q
	newQ.Binding.BackendGeneration = nextScope.BackendGeneration
	newQ.Binding.OperationID = "new-operation"
	nativeResultRetain(t, next, newQ)
	if err := next.Close(); err != nil {
		t.Fatal(err)
	}
	// Reloading even the same scope cannot mint a known successful retry.
	reload := nativeResultOwner(t, root, scopeFixture(), TextLimits(), "open")
	if _, err := reload.RetainResult(context.Background(), q); !errors.Is(err, Unknown) {
		t.Fatal("reload promoted valid bytes into success", err)
	}
	if err := reload.Close(); err != nil {
		t.Fatal(err)
	}
	if reopened, err := NewNative(context.Background(), context.Background(), root, nextScope, TextLimits(), "open"); reopened != nil || !errors.Is(err, Unknown) {
		t.Fatal("unknown marker failed across reopen", err)
	}
}

func TestNativeResultInvalidModesAndPhysicalRootRefuseWithoutRepair(t *testing.T) {
	root := nativeResultRoot(t)
	for _, mode := range []string{"", "OPEN", "repair"} {
		if n, err := NewNative(context.Background(), context.Background(), root, scopeFixture(), TextLimits(), mode); n != nil || !errors.Is(err, Invalid) {
			t.Fatal("invalid mode accepted", err)
		}
	}
	wrong := root
	wrong.Identity.Inode++
	if n, err := NewNative(context.Background(), context.Background(), wrong, scopeFixture(), TextLimits(), "create"); n != nil || !errors.Is(err, Refused) {
		t.Fatal("wrong root admitted", err)
	}
	alias := filepath.Join(filepath.Dir(root.Path), "alias")
	if err := os.Symlink(root.Path, alias); err != nil {
		t.Fatal(err)
	}
	wrong = root
	wrong.Path = alias
	if n, err := NewNative(context.Background(), context.Background(), wrong, scopeFixture(), TextLimits(), "create"); n != nil || !errors.Is(err, Refused) {
		t.Fatal("symlink root admitted", err)
	}
	if err := os.Chmod(root.Path, 0755); err != nil {
		t.Fatal(err)
	}
	if n, err := NewNative(context.Background(), context.Background(), root, scopeFixture(), TextLimits(), "create"); n != nil || !errors.Is(err, Refused) {
		t.Fatal("public root admitted", err)
	}
	meta, err := os.Lstat(root.Path)
	if err != nil || meta.Mode().Perm() != 0755 {
		t.Fatal("mode repaired", err)
	}
	if _, err := os.Lstat(filepath.Join(root.Path, resultChild)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid root changed storage", err)
	}
}

func TestNativeResultOpenNeverRepairsClaimOrStorage(t *testing.T) {
	for _, kind := range []string{"missing-child", "missing-claim", "empty-claim", "claim-mode", "claim-link", "child-mode", "child-symlink", "profile"} {
		t.Run(kind, func(t *testing.T) {
			root := nativeResultRoot(t)
			n := nativeResultOwner(t, root, scopeFixture(), TextLimits(), "create")
			if err := n.Close(); err != nil {
				t.Fatal(err)
			}
			child := filepath.Join(root.Path, resultChild)
			claim := filepath.Join(child, resultClaim)
			scope := scopeFixture()
			switch kind {
			case "missing-child":
				if err := os.Rename(child, child+"-preserved"); err != nil {
					t.Fatal(err)
				}
			case "missing-claim":
				if err := os.Rename(claim, claim+"-preserved"); err != nil {
					t.Fatal(err)
				}
			case "empty-claim":
				if err := os.WriteFile(claim, nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "claim-mode":
				if err := os.Chmod(claim, 0644); err != nil {
					t.Fatal(err)
				}
			case "claim-link":
				if err := os.Link(claim, filepath.Join(filepath.Dir(root.Path), "claim-link")); err != nil {
					t.Fatal(err)
				}
			case "child-mode":
				if err := os.Chmod(child, 0755); err != nil {
					t.Fatal(err)
				}
			case "child-symlink":
				if err := os.Rename(child, child+"-preserved"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(child+"-preserved", child); err != nil {
					t.Fatal(err)
				}
			case "profile":
				root.ProfileID = "other"
				scope.ProfileID = "other"
			}
			if opened, err := NewNative(context.Background(), context.Background(), root, scope, TextLimits(), "open"); opened != nil || err == nil {
				t.Fatal("broken/rebound store admitted", err)
			}
			switch kind {
			case "missing-child":
				if _, err := os.Lstat(child); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("child recreated", err)
				}
			case "missing-claim":
				if _, err := os.Lstat(claim); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("claim recreated", err)
				}
			case "empty-claim":
				raw, err := os.ReadFile(claim)
				if err != nil || len(raw) != 0 {
					t.Fatal("claim repaired", err)
				}
			case "claim-mode":
				meta, err := os.Lstat(claim)
				if err != nil || meta.Mode().Perm() != 0644 {
					t.Fatal("claim mode repaired", err)
				}
			case "child-mode":
				meta, err := os.Lstat(child)
				if err != nil || meta.Mode().Perm() != 0755 {
					t.Fatal("child mode repaired", err)
				}
			}
		})
	}
}
