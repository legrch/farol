package delivery

import (
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

// Metadata is which entry the name leads to, its mode and its owner. Only statx
// says here when an entry was made, and not on every disk: then it is 0.
func Metadata(at int, name string) (delivery.Identity, uint32, uint32, error) {
	var info unix.Statx_t
	if err := unix.Statx(at, name, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BASIC_STATS|unix.STATX_BTIME, &info); err != nil {
		return delivery.Identity{}, 0, 0, err
	}
	return delivery.Identity{
		Device: strconv.FormatUint(unix.Mkdev(info.Dev_major, info.Dev_minor), 10), Inode: strconv.FormatUint(info.Ino, 10),
		Birth: birth(info),
	}, uint32(info.Mode), info.Uid, nil
}

func birth(info unix.Statx_t) string {
	if info.Mask&unix.STATX_BTIME == 0 {
		return "0"
	}
	return strconv.FormatInt(info.Btime.Sec*1e9+int64(info.Btime.Nsec), 10)
}

// Leads is whether the opened file is the entry.
func Leads(info unix.Stat_t, is delivery.Identity) bool {
	return strconv.FormatUint(info.Dev, 10) == is.Device && strconv.FormatUint(info.Ino, 10) == is.Inode
}
