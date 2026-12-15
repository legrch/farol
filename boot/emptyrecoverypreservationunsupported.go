//go:build !darwin

package boot

import (
	"context"
	"github.com/legrch/farol/modules/chat/app/services/handoff"
	recoverynative "github.com/legrch/farol/modules/chat/infra/native/recovery"
)

func preserveEmptyRecoveryChat(context.Context, emptyRecoveryInspectionInput, emptyRecoveryInspection, *emptyRecoveryChatClaims) (*recoverynative.Preservation, error) {
	return nil, handoff.Refused
}
