package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

func (l *scriptedLive) Events(ctx context.Context, after uint64) ([]stream.Frame, error) {
	if err := l.run(ctx, "events"); err != nil {
		return nil, err
	}
	return []stream.Frame{{Sequence: after + 1}}, nil
}
