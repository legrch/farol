package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Without a lifecycle root nothing is encoded or launched, and without write
// composition the policy is read-only.
func TestOpenWithoutALifecycleRootPublishesNoLaunch(t *testing.T) {
	h := newHarness(t)
	out, err := h.openWith(h.openCommand("open"))
	if err != nil || out.Opened.LaunchFile != nil || out.Opened.LaunchSHA256 != nil || out.Opened.CodexRead != nil {
		t.Fatal(out, err)
	}
	requireCalls(t, h.calls.take(), "claim open", "settings 9", "refresh", "gate", "approval 9*", "guard runtime 9 9*", "owner id-4*", "publish*",
		"ceiling*", "route opened id-4*", "start opened runtime*", "reconnect*", "attach renewal opened*", "gate free")
	if h.ports.launch.Participant.MutationOwnership != authority.NoOwnership || h.ports.launch.VerificationChallenge != ([32]byte{}) {
		t.Fatal("read-only launch", h.ports.launch)
	}
}
