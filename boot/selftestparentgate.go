package boot

import (
	"context"

	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
)

// beginSelfTestParent admits the original diagnostic parent through the
// self-test service, which owns its lifetime from before admission through
// terminal Save. An unknown admission or outcome fences every later
// diagnostic start in this lifetime. It grants no workspace authority.
func (s *SettingsMutationIngress) beginSelfTestParent(operation string, cancel context.CancelFunc) bool {
	if s == nil {
		return false
	}
	return beginParent(s.selftest, operation, cancel)
}

// beginParent, finishParent and finishMarker reach the diagnostic parent of
// one self-test service; none of its operations fails.
func beginParent(v *selftestsvc.Service, operation string, cancel context.CancelFunc) bool {
	out, _ := v.BeginParent(context.Background(), selftestsvc.BeginParentCommand{OperationID: operation, Cancel: cancel})
	return out.Admitted
}

func finishParent(v *selftestsvc.Service, uncertain bool) {
	_, _ = v.FinishParent(context.Background(), selftestsvc.FinishParentCommand{Uncertain: uncertain})
}

func finishMarker(v *selftestsvc.Service, ctx context.Context, publish func()) bool {
	out, _ := v.FinishMarker(ctx, selftestsvc.FinishMarkerCommand{Publish: publish})
	return out.Published
}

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
	return []string{old.quick, old.cancel, current.quick, current.cancel}
}
