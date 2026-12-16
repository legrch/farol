package boot

import (
	"context"

	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
)

// The parent may return UNKNOWN after cancellation while its original Shell
// collector is still finishing. Join only the two fixed children of that
// original parent before closing the journal; never start or cancel again.
func (s *SettingsMutationIngress) waitSelfTestCollectors() {
	if s != nil {
		_, _ = s.selftest.JoinCollectors(context.Background(), selftestsvc.JoinCollectorsCommand{})
	}
}
