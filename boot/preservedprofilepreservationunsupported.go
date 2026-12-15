//go:build !darwin

package boot

import (
	"context"
	archivepolicy "github.com/legrch/farol/modules/chat/app/capabilities/archive"
	recoverynative "github.com/legrch/farol/modules/chat/infra/native/recovery"
)

func preserveNonemptyRecoveryChat(context.Context, preservedProfileInspectionInput, preservedProfileInspection, *preservedProfileChatClaims) (*recoverynative.Preservation, error) {
	return nil, archivepolicy.Refused
}
