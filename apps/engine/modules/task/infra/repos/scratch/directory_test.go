package scratch

import (
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

func TestTaskReadScratchCPUDirectoryRules(t *testing.T) {
	m := func(uid, mode uint32) profile.Metadata {
		return profile.Metadata{
			Device: 7,
			Inode:  2,
			UID:    uid,
			Mode:   profile.DirectoryType | mode,
		}
	}
	for _, test := range []struct {
		name     string
		meta     profile.Metadata
		ancestor bool
		final    bool
	}{
		{"private", m(501, 0700), true, true},
		{"readable", m(501, 0755), true, true},
		{"root-owned", m(0, 0755), true, false},
		{"root-sticky-shared", m(0, 01777), true, false},
		{"own-sticky", m(501, 01700), true, false},
		{"own-sticky-shared", m(501, 01777), false, false},
		{"foreign", m(502, 0700), false, false},
		{"group-write", m(501, 0720), false, false},
		{"setgid", m(501, 02700), false, false},
		{"setuid", m(501, 04700), false, false},
		{"owner-incomplete", m(501, 0600), true, false},
		{"no-device", profile.Metadata{
			Inode: 2,
			UID:   501,
			Mode:  profile.DirectoryType | 0700,
		}, false, false},
	} {
		if directoryValid(test.meta, 501, false) != test.ancestor || directoryValid(test.meta, 501, true) != test.final {
			t.Fatal("directory rule changed", test.name)
		}
	}
}
