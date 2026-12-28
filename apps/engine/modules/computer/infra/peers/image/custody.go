package image

import (
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"golang.org/x/sys/unix"
)

// object is the physical identity and shape of one directory or file. A
// directory's link count moves when a child directory is made, so it is kept of
// a file alone.
type object struct {
	device, inode, mode, uid, gid, links uint64
}

// held is the copy as it was looked at: what was told, and what stands there.
// The private directory above the captures, the capture of this digest, the app
// and the executable keep their identity for the life of this process.
type held struct {
	told                             capability.Image
	private, capture, app, execution object
}

func look(path string) (unix.Stat_t, bool) {
	var stat unix.Stat_t
	if unix.Lstat(path, &stat) != nil {
		return stat, false
	}
	// A name reached through a link is another place.
	resolved, err := filepath.EvalSymlinks(path)
	return stat, err == nil && resolved == path
}

func identity(stat unix.Stat_t) object {
	return object{device: uint64(stat.Dev), inode: uint64(stat.Ino), mode: uint64(stat.Mode),
		uid: uint64(stat.Uid), gid: uint64(stat.Gid)}
}

// private is a directory of this user which nobody else can enter or change.
func private(path string) (object, bool) {
	stat, ok := look(path)
	ok = ok && uint32(stat.Mode)&unix.S_IFMT == unix.S_IFDIR && stat.Uid == uint32(os.Geteuid()) && uint32(stat.Mode)&0o077 == 0
	return identity(stat), ok
}

// kept reports that no other account can replace a directory on the way to
// path: each belongs to this user or to root and only its owner writes it, save
// for a sticky one of root.
func kept(path string) bool {
	for name := path; ; name = filepath.Dir(name) {
		stat, ok := look(name)
		mode := uint32(stat.Mode)
		if !ok || mode&unix.S_IFMT != unix.S_IFDIR || stat.Uid != 0 && stat.Uid != uint32(os.Geteuid()) ||
			mode&0o022 != 0 && !(stat.Uid == 0 && mode&unix.S_ISVTX != 0) {
			return false
		}
		if name == filepath.Dir(name) {
			return true
		}
	}
}

// executable is a file of this user with one name, which it may run and no one
// else may change.
func executable(path string) (object, bool) {
	stat, ok := look(path)
	mode := uint32(stat.Mode)
	ok = ok && mode&unix.S_IFMT == unix.S_IFREG && stat.Uid == uint32(os.Geteuid()) && uint64(stat.Nlink) == 1 &&
		mode&0o022 == 0 && mode&0o111 != 0
	seen := identity(stat)
	seen.links = uint64(stat.Nlink)
	return seen, ok
}

// observe looks at the directories and the executable of the copy at app.
func observe(app string, told capability.Image) (held, bool) {
	capture := filepath.Dir(app)
	root := filepath.Dir(capture)
	seen := held{told: told}
	ok := kept(filepath.Dir(root))
	var one bool
	seen.private, one = private(filepath.Dir(root))
	ok = ok && one
	_, one = private(root)
	ok = ok && one
	seen.capture, one = private(capture)
	ok = ok && one
	seen.app, one = private(app)
	ok = ok && one
	seen.execution, one = executable(told.Executable)
	return seen, ok && one
}
