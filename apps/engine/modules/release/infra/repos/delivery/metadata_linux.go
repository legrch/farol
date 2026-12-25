package delivery

import (
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

// metadata is which entry the name leads to, its mode and its owner. Only statx
// says here when an entry was made.
func metadata(at int, name string) (delivery.Identity, uint32, uint32, error) {
	var info unix.Statx_t
	if err := unix.Statx(at, name, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BASIC_STATS|unix.STATX_BTIME, &info); err != nil {
		return delivery.Identity{}, 0, 0, err
	}
	return delivery.Identity{
		Device: strconv.FormatUint(unix.Mkdev(info.Dev_major, info.Dev_minor), 10), Inode: strconv.FormatUint(info.Ino, 10),
		Birth: strconv.FormatInt(info.Btime.Sec*1e9+int64(info.Btime.Nsec), 10),
	}, uint32(info.Mode), info.Uid, nil
}

func leads(info unix.Stat_t, is delivery.Identity) bool {
	return strconv.FormatUint(info.Dev, 10) == is.Device && strconv.FormatUint(info.Ino, 10) == is.Inode
}
