package access

import (
	"testing"
	"time"

	"github.com/legrch/farol/pkg/fake"
)

func TestStoreClockRefusesTimesOutsideTheSafeMillisecondRange(t *testing.T) {
	for _, ms := range []int64{1, 9007199254740991} {
		at := time.UnixMilli(ms)
		if got, err := (&Store{clock: fake.Clock{At: at}}).now(); err != nil || !got.Equal(at) {
			t.Fatal(ms, got, err)
		}
	}
	for _, ms := range []int64{-1, 0, 9007199254740992} {
		if got, err := (&Store{clock: fake.Clock{At: time.UnixMilli(ms)}}).now(); err == nil || !got.IsZero() {
			t.Fatal("unsafe clock accepted", ms, got, err)
		}
	}
}
