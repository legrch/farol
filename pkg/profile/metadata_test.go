package profile

import "testing"

func TestProfileMetadataSameComparesOnlyDeviceAndInode(t *testing.T) {
	a := Metadata{
		Device: 7,
		Inode:  3,
		UID:    501,
		Mode:   DirectoryType | 0700,
	}
	if !Same(a, Metadata{
		Device: 7,
		Inode:  3,
		UID:    0,
		Mode:   0,
	}) {
		t.Fatal("owner and mode must not affect identity")
	}
	if Same(a, Metadata{
		Device: 8,
		Inode:  3,
	}) || Same(a, Metadata{
		Device: 7,
		Inode:  4,
	}) {
		t.Fatal("different device or inode compared equal")
	}
}

func TestProfileDirectoryValidClassifiesPrivateAndAncestor(t *testing.T) {
	const uid = 501
	dir := func(owner, mode uint32) Metadata {
		return Metadata{
			Device: 1,
			Inode:  2,
			UID:    owner,
			Mode:   DirectoryType | mode,
		}
	}
	for _, tc := range []struct {
		name    string
		meta    Metadata
		private bool
		want    bool
	}{
		{"private exact", dir(uid, 0700), true, true},
		{"private wrong owner", dir(0, 0700), true, false},
		{"private group readable", dir(uid, 0750), true, false},
		{"private setgid", dir(uid, 02700), true, false},
		{"ancestor root owned", dir(0, 0755), false, true},
		{"ancestor user owned", dir(uid, 0700), false, true},
		{"ancestor foreign", dir(502, 0755), false, false},
		{"ancestor group writable", dir(0, 0775), false, false},
		{"ancestor world writable", dir(0, 0757), false, false},
		{"ancestor sticky", dir(0, 01755), false, false},
		{"zero device", Metadata{
			Inode: 2,
			UID:   uid,
			Mode:  DirectoryType | 0700,
		}, true, false},
		{"zero inode", Metadata{
			Device: 1,
			UID:    uid,
			Mode:   DirectoryType | 0700,
		}, true, false},
		{"symlink", Metadata{
			Device: 1,
			Inode:  2,
			UID:    uid,
			Mode:   0120700,
		}, true, false},
		{"regular file", Metadata{
			Device: 1,
			Inode:  2,
			UID:    uid,
			Mode:   0100700,
		}, true, false},
	} {
		if got := DirectoryValid(tc.meta, uid, tc.private); got != tc.want {
			t.Fatalf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}
