//go:build darwin || linux

package descriptor

import "golang.org/x/sys/unix"

// Fingerprint is what a stat says about an entry, in the same types on both
// systems, so that two observations compare with ==. A reader that hashes it
// depends on the order of the fields.
type Fingerprint struct {
	Device, Inode                                  uint64
	Mode, UID, GID                                 uint32
	Links                                          uint64
	Size, MtimeSec, MtimeNano, CtimeSec, CtimeNano int64
}

// Describe takes the fingerprint out of a stat.
func Describe(s unix.Stat_t) Fingerprint {
	return Fingerprint{
		Device: uint64(s.Dev), Inode: uint64(s.Ino), Mode: uint32(s.Mode), UID: s.Uid, GID: s.Gid,
		Links: uint64(s.Nlink), Size: int64(s.Size),
		MtimeSec: int64(s.Mtim.Sec), MtimeNano: int64(s.Mtim.Nsec),
		CtimeSec: int64(s.Ctim.Sec), CtimeNano: int64(s.Ctim.Nsec),
	}
}
