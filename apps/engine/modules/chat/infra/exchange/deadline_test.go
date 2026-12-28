package exchange

import (
	"testing"
	"time"
)

func TestDeadlineAdmitsOnlyTheNearFuture(t *testing.T) {
	ahead := uint64(time.Now().Add(10 * time.Second).UnixMilli())
	if got, err := instant(ahead); err != nil || uint64(got.UnixMilli()) != ahead {
		t.Fatal(got, err)
	}
	for _, millis := range []uint64{0, uint64(time.Now().Add(-time.Second).UnixMilli()), uint64(time.Now().Add(16 * time.Second).UnixMilli()), ^uint64(0)} {
		if got, err := instant(millis); err == nil || err.Error() != "browser_deadline_invalid" || !got.IsZero() {
			t.Fatal(millis, got, err)
		}
	}
}
