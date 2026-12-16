package selftest

import (
	"strings"
	"testing"
)

func TestDeriveIDsAreBoundAndDistinct(t *testing.T) {
	first, ok := DeriveIDs(original, 1, validID)
	second, okAgain := DeriveIDs(original, 1, validID)
	if !ok || !okAgain || first != second || first.Write != first.Run+"-st1-write" {
		t.Fatal("child IDs not deterministic", first)
	}
	if _, ok := DeriveIDs("invalid", 1, validID); ok {
		t.Fatal("invalid parent accepted")
	}
	newIDs, valid := DeriveIDs(first.Run, 2, validID)
	if !valid || newIDs.Write == first.Write || newIDs.Catalogue != first.Run+"-st2-catalogue" || newIDs.Search != first.Run+"-st2-search" {
		t.Fatal("version two identities crossed original plan", newIDs)
	}
	duplicate := newIDs
	duplicate.Read = duplicate.Write
	if duplicate.Valid(validID) {
		t.Fatal("read identity aliases an effect")
	}
	duplicate = newIDs
	duplicate.Search = ""
	if duplicate.Valid(validID) {
		t.Fatal("incomplete read identities accepted")
	}
	ids := IDs{Run: original, Write: "write", WriteCall: "write-call", Edit: "edit", EditCall: "edit-call", Quick: "quick", QuickCall: "quick-call", QuickCancel: "quick-cancel", Cancel: "cancel", CancelCall: "cancel-call", CancelOperation: "cancel-op"}
	if !ids.Valid(validID) {
		t.Fatal("valid IDs refused")
	}
	ids.CancelOperation = ids.Write
	if ids.Valid(validID) {
		t.Fatal("duplicate IDs accepted")
	}
	ids.CancelOperation, ids.Run = "cancel-op", "not-a-scratch-uuid"
	if ids.Valid(validID) {
		t.Fatal("invalid run identity accepted")
	}
}

func TestDeriveIDsVersionThreeAndFourAddTheirChecks(t *testing.T) {
	v3, ok := DeriveIDs(original, 3, validID)
	if !ok || v3.DirectorySearch != original+"-st3-directory-search" || v3.GitVersion != "" {
		t.Fatal("invalid v3 IDs", v3)
	}
	duplicate := v3
	duplicate.DirectorySearch = duplicate.Write
	if duplicate.Valid(validID) {
		t.Fatal("directory identity aliases a mutation")
	}
	v4, ok := DeriveIDs(original, 4, validID)
	if !ok || v4.GitVersion != original+"-st4-git-version" || v4.GitVersionCall != original+"-st4-git-version-call" || v4.GitVersionCancel != original+"-st4-git-version-unused-cancel" {
		t.Fatal("invalid v4 IDs", v4)
	}
	duplicate = v4
	duplicate.GitVersionCall = v4.GitVersion
	if duplicate.Valid(validID) {
		t.Fatal("Git identities overlap")
	}
	duplicate = v4
	duplicate.GitVersionCancel = ""
	if duplicate.Valid(validID) {
		t.Fatal("incomplete Git identities accepted")
	}
}

func TestDeriveIDsFollowTheInjectedSyntax(t *testing.T) {
	short := func(id string) bool { return id != "" && len(id) <= len(original)+24 }
	if _, ok := DeriveIDs(original, 1, short); !ok {
		t.Fatal("version one refused")
	}
	if _, ok := DeriveIDs(original, 4, short); ok {
		t.Fatal("an ID the syntax refuses was accepted")
	}
	if _, ok := DeriveIDs(original, 1, nil); ok {
		t.Fatal("IDs valid without a syntax")
	}
	for _, version := range []uint8{0, 5} {
		if ids, ok := DeriveIDs(original, version, validID); ok || strings.Contains(ids.Write, "-st") {
			t.Fatal("unknown version derived", version)
		}
	}
}

func TestCollectorsAreTheTwoVersionsShellChildren(t *testing.T) {
	valid := func(id string) bool { return id != "" && len(id) <= 80 }
	const parent = "00000000-0000-4000-8000-000000000001"
	old, _ := DeriveIDs(parent, 1, valid)
	current, _ := DeriveIDs(parent, 2, valid)
	got := Collectors(parent, valid)
	if len(got) != 4 || got[0] != old.Quick || got[1] != old.Cancel || got[2] != current.Quick || got[3] != current.Cancel {
		t.Fatal(got)
	}
	if Collectors("", valid) != nil || Collectors(parent, func(string) bool { return false }) != nil {
		t.Fatal("collectors of an invalid parent")
	}
}
