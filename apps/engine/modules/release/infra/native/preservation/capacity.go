//go:build darwin || linux

package preservation

import (
	"errors"
	"math"
	"os"

	"golang.org/x/sys/unix"
)

// capacityRequired mirrors the supervised backup's conservative estimate.
// This is an estimate, not a reservation.
func capacityRequired(block uint64, b budget) (uint64, error) {
	if block < 512 || block > 1024*1024 || b.entries < 0 || b.entries > inventoryEntries || b.bytes < 0 || b.bytes > inventoryTotalBytes {
		return 0, errInventory
	}
	bytes := uint64(b.bytes)
	if bytes > math.MaxInt64-(block-1) {
		return 0, errInventory
	}
	payload := ((bytes + block - 1) / block) * block
	perEntry := 4*block + 4096
	entries := uint64(b.entries) + 4
	if entries > math.MaxInt64/perEntry {
		return 0, errInventory
	}
	overhead := entries * perEntry
	if overhead > math.MaxInt64-1024*1024 || payload > math.MaxInt64-overhead-1024*1024 {
		return 0, errInventory
	}
	return payload + overhead + 1024*1024, nil
}

func capacityEnough(block, available uint64, b budget) error {
	required, err := capacityRequired(block, b)
	if err != nil || available > math.MaxInt64 || available > math.MaxInt64/block || available*block < required {
		return errInventory
	}
	return nil
}

func capacityParent(actual, expected unix.Stat_t) bool {
	return actual.Dev == expected.Dev && actual.Ino == expected.Ino && actual.Mode == expected.Mode &&
		actual.Uid == expected.Uid && actual.Gid == expected.Gid && actual.Uid == uint32(os.Geteuid()) &&
		actual.Mode&unix.S_IFMT == unix.S_IFDIR && actual.Mode&07777 == 0700
}

func preflightSpace(parent *os.File, expected unix.Stat_t, b budget) error {
	if parent == nil {
		return errInventory
	}
	fd := int(parent.Fd())
	var before, after unix.Stat_t
	var space unix.Statfs_t
	if unix.Fstat(fd, &before) != nil || !capacityParent(before, expected) ||
		unix.Fstatfs(fd, &space) != nil || unix.Fstat(fd, &after) != nil || !capacityParent(after, expected) {
		return errInventory
	}
	if capacityEnough(uint64(space.Bsize), uint64(space.Bavail), b) != nil {
		return errors.Join(errInventory, unix.ENOSPC)
	}
	return nil
}
