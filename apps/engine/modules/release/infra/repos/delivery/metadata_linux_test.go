package delivery

import (
	"os"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// What else is in the field then is no time.
func TestADiskThatDoesNotSayTheBirthHasNone(t *testing.T) {
	info := unix.Statx_t{Mask: unix.STATX_BASIC_STATS, Btime: unix.StatxTimestamp{Sec: 7}}
	if got := birth(info); got != "0" {
		t.Error(got)
	}
	info.Mask |= unix.STATX_BTIME
	if got := birth(info); got != "7000000000" {
		t.Error(got)
	}
}

func TestTheBirthIsThatOfTheEntry(t *testing.T) {
	root := updateRoot(t)
	directory, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = directory.Close() }()
	is, _, uid, err := Metadata(int(directory.Fd()), ".")
	birth, parsed := strconv.ParseInt(is.Birth, 10, 64)
	if err != nil || parsed != nil || int(uid) != os.Getuid() || time.Since(time.Unix(0, birth)).Abs() > time.Hour {
		t.Fatal(is, uid, err)
	}
}
