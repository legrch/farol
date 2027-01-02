//go:build darwin || linux

package disk

import (
	"crypto/sha256"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/progress"
)

// recordStamp is what a streaming observation keeps of a record once its bytes
// were read: enough to see that the name still holds the same unchanged file.
type recordStamp struct {
	dev   uint64
	ino   uint64
	size  uint64
	mtime unix.Timespec
	ctime unix.Timespec
	// sum is kept of a record that had changed just before it was read: the
	// file system could stamp a later change of it with the same times.
	sum       *[sha256.Size]byte
	confirmed bool
}

// Written is when the record was last written.
func (s recordStamp) Written() time.Time {
	return time.Unix(s.mtime.Unix())
}

// stampMargin is how long before its read a record must have changed for its
// times alone to show a later change: many ticks of the clock that stamps files.
const stampMargin = 100 * time.Millisecond

func stampOf(s unix.Stat_t) recordStamp {
	return recordStamp{
		dev:   uint64(s.Dev),
		ino:   uint64(s.Ino),
		size:  uint64(s.Size),
		mtime: s.Mtim,
		ctime: s.Ctim,
	}
}

// stampRead is the stamp of bytes whose reading began at read. A time that is
// not older than the margin, also one in the future, keeps their digest.
func stampRead(s unix.Stat_t, raw []byte, read time.Time) recordStamp {
	stamp, horizon := stampOf(s), read.Add(-stampMargin)
	if !time.Unix(s.Mtim.Unix()).Before(horizon) || !time.Unix(s.Ctim.Unix()).Before(horizon) {
		sum := sha256.Sum256(raw)
		stamp.sum = &sum
	}
	return stamp
}

// Confirm lists the namespace once more and requires the same names, each still
// the unchanged file it was read as. A writer that ignores the lock is seen by
// that. Only a record whose times could hide a change is read again.
func (o *Observation) Confirm(stamps map[string]recordStamp) error {
	left := len(stamps)
	err := o.listing(func(names []string) error {
		// The stamps are only looked at while the readers run.
		failed := o.together(len(names), func(n int) error {
			stamp, ok := stamps[names[n]]
			if !ok {
				return fault.Unavailable()
			}
			if stamp.sum != nil {
				_, err := o.again(names[n], stamp)
				return err
			}
			var named unix.Stat_t
			if unix.Fstatat(o.disk.dir, names[n], &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !o.unchanged(stamp, named) {
				return fault.Unavailable()
			}
			progress.Add(o.ctx, 1)
			return nil
		})
		if failed != nil {
			return failed
		}
		for _, key := range names {
			stamp := stamps[key]
			if stamp.confirmed {
				return fault.Unavailable()
			}
			stamp.confirmed = true
			stamps[key] = stamp
			left--
		}
		return nil
	})
	if err != nil || left != 0 {
		return fault.Unavailable()
	}
	return o.check()
}

// again reads a record once more: the same unchanged file and, where its times
// could hide a change, the same bytes.
func (o *Observation) again(key string, stamp recordStamp) ([]byte, error) {
	raw, stat, err := o.load(key)
	if err != nil || !o.unchanged(stamp, stat) || stamp.sum != nil && sha256.Sum256(raw) != *stamp.sum {
		return nil, fault.Unavailable()
	}
	return raw, nil
}

// unchanged reports whether named is still the private file the stamp was taken
// of.
func (o *Observation) unchanged(stamp recordStamp, named unix.Stat_t) bool {
	now := stampOf(named)
	now.sum, now.confirmed = stamp.sum, stamp.confirmed
	return now == stamp && descriptor.Private(named, unix.S_IFREG, 0600, o.disk.root.OwnerUID)
}
