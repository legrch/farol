package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

func (l *scriptedLive) AcknowledgeFrame(ctx context.Context, _ uint64) (stream.AckStatus, error) {
	return "taken", l.run(ctx, "frame")
}
