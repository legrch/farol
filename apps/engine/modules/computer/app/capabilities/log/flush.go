package log

import (
	"context"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Flush has the log owner store every record of this process.
func (j *recorder) Flush(ctx context.Context, within time.Duration) *clientport.FlushResult {
	bounded, stop := j.deps.Deadlines.WithTimeout(ctx, within)
	defer stop()
	ok := j.settled(bounded, false)
	j.mu.Lock()
	defer j.mu.Unlock()
	return &clientport.FlushResult{
		Writer:      j.writer,
		Diagnostics: document.Compact(j.queue.counts.document()),
		OK:          ok,
	}
}
