//go:build !darwin && !linux

package recovery

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/pkg/profile"
)

func TestUnsupportedStartupRefusesPendingCheck(t *testing.T) {
	if err := RefusePending(profile.Binding{}); err != domain.ErrHandoffRefused {
		t.Fatal(err)
	}
}
