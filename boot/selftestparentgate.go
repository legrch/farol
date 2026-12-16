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

// selfTestCollectors names the fixed children of an original parent that
// runtime Close joins: the quick and cancel shell checks of its version 1 and
// version 2 identifiers, and none unless the parent has both.
func selfTestCollectors(original string) []string {
	old, oldOK := selfTestIDsV1(original)
	current, currentOK := selfTestIDsV2(original)
	if !oldOK || !currentOK {
		return nil
	}
	return []string{old.Quick, old.Cancel, current.Quick, current.Cancel}
}
