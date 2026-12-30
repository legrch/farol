package journal

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Flush has the log owner store every record of this process.
func (j *Journal) Flush(ctx context.Context, within time.Duration) (writer string, diagnostics []byte, ok bool) {
	bounded, stop := j.deps.WithTimeout(ctx, within)
	defer stop()
	ok = j.settled(bounded, false)
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.writer, document.Compact(j.queue.counts.document()), ok
}
