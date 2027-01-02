package folder

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestDriftIsNamed(t *testing.T) {
	bound := &authority.RootIdentity{
		Device: "1",
		Inode:  "2",
	}
	for name, one := range map[string]struct {
		bound    *authority.RootIdentity
		measured *authority.RootIdentity
		want     Drift
	}{
		"same": {bound, &authority.RootIdentity{
			Device: "1",
			Inode:  "2",
		}, Same},
		"renumbered": {bound, &authority.RootIdentity{
			Device: "9",
			Inode:  "2",
		}, Renumbered},
		"replaced": {bound, &authority.RootIdentity{
			Device: "1",
			Inode:  "3",
		}, Different},
		"gone":    {bound, nil, Unmeasured},
		"unbound": {nil, bound, Unmeasured},
	} {
		if got := Classify(one.bound, one.measured); got != one.want {
			t.Error(name, got)
		}
	}
}

func TestAVerificationIsNamed(t *testing.T) {
	build := strings.Repeat("a", 64)
	root := authority.RootIdentity{
		Device: "1",
		Inode:  "2",
	}
	longest := strings.Repeat("r", 160-1-len(build))
	for name, one := range map[string]struct {
		access  authority.Access
		runtime string
		git     *authority.GitMetadata
		want    Verification
		ok      bool
	}{
		"offline, read": {authority.ReadAccess, "", nil,
			Verification{"computer.local.read/1", "readonly-workspace/1", "runtime-offline:" + build}, true},
		"a runtime, write": {authority.WriteAccess, "desktop", &authority.GitMetadata{
			GitDirectory:    "/r/.git",
			CommonDirectory: "/r/.git",
		},
			Verification{"computer.local.write/1", "mutable-workspace/1", "desktop:" + build}, true},
		"160 bytes": {authority.ReadAccess, longest, nil,
			Verification{"computer.local.read/1", "readonly-workspace/1", longest + ":" + build}, true},
		"161 bytes": {access: authority.ReadAccess, runtime: longest + "r"},
		"a Git directory that is not canonical": {access: authority.ReadAccess,
			git: &authority.GitMetadata{
				GitDirectory:    "/r/../.git",
				CommonDirectory: "/r/.git",
			}},
		"a common directory that is not canonical": {access: authority.ReadAccess,
			git: &authority.GitMetadata{
				GitDirectory:    "/r/.git",
				CommonDirectory: ".git",
			}},
	} {
		got, ok := VerificationOf(one.access, one.runtime, build, "", root, one.git)
		if got != one.want || ok != one.ok {
			t.Error(name, got, ok)
		}
	}
	if _, ok := VerificationOf(authority.ReadAccess, "", build, "x", root, nil); ok {
		t.Error("check id")
	}
	if _, ok := VerificationOf(authority.ReadAccess, "", "x", "", root, nil); ok {
		t.Error("build")
	}
	if _, ok := VerificationOf(authority.ReadAccess, "", build, "", authority.RootIdentity{}, nil); ok {
		t.Error("identity")
	}
}
