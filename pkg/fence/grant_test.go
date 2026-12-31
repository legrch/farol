package fence

import (
	"errors"
	"testing"
)

func TestRulesetRefusesAKernelThatCannotEnforceARule(t *testing.T) {
	for _, version := range []int{-1, 0, 1, 2, 3} {
		var refused *Refusal
		if _, err := rulesetFor(version); !errors.As(err, &refused) || refused.Reason != Confined {
			t.Fatal(version, err)
		}
	}
	for version, want := range map[int]ruleset{
		4: {files: 0x7fff, network: 3},
		5: {files: 0xffff, network: 3},
		6: {files: 0xffff, network: 3, scoped: 3, signals: true},
		9: {files: 0xffff, network: 3, scoped: 3, signals: true},
	} {
		if got, err := rulesetFor(version); err != nil || got != want {
			t.Fatal(version, got, err)
		}
	}
}

func TestRightsFollowTheApproval(t *testing.T) {
	const change = fsWriteFile | fsTruncate | fsRemoveDir | fsRemoveFile | fsMakeDir | fsMakeReg | fsMakeFifo | fsMakeSym | fsRefer
	if got := treeRights(Read); got&change != 0 || got != fsExecute|fsReadFile|fsReadDir {
		t.Fatalf("read %x", got)
	}
	if got := treeRights(Write); got&change != change || got&fsExecute == 0 {
		t.Fatalf("write %x", got)
	}
	if got := treeRights(Private); got&fsExecute != 0 || got&change != change {
		t.Fatalf("private %x", got)
	}
	for _, access := range []Access{Read, Write, Private} {
		if treeRights(access)&(fsMakeChar|fsMakeBlock|fsMakeSock|fsIoctlDev) != 0 {
			t.Fatal(access, "makes a device or a socket")
		}
	}
	if treeRights("other") != 0 || fileRights(false) != fsReadFile || fileRights(true)&(fsExecute|fsReadDir) != 0 {
		t.Fatal("rights without an approval")
	}
}
