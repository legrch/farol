package supervise

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestRunEndsBeforeFirstCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := &updater{ready: 1}
		result, err := run(t, desktop{update.Ended{Code: 79}, time.Second}, u)
		if err != nil || result.Code != 79 || len(u.checks) != 0 || u.installs != 0 {
			t.Fatalf("result %+v, error %v, updater %+v", result, err, u)
		}
	})
}
