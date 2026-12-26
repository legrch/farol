package delivery

import (
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

// Metadata is which entry the name leads to, its mode and its owner.
func Metadata(at int, name string) (delivery.Identity, uint32, uint32, error) {
	var info unix.Stat_t
	if err := unix.Fstatat(at, name, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return delivery.Identity{}, 0, 0, err
	}
	return delivery.Identity{
		Device: strconv.FormatUint(uint64(info.Dev), 10), Inode: strconv.FormatUint(info.Ino, 10),
		Birth: strconv.FormatInt(info.Btim.Nano(), 10),
	}, uint32(info.Mode), info.Uid, nil
}

// Leads is whether the opened file is the entry.
func Leads(info unix.Stat_t, is delivery.Identity) bool {
	return strconv.FormatUint(uint64(info.Dev), 10) == is.Device && strconv.FormatUint(info.Ino, 10) == is.Inode
}
