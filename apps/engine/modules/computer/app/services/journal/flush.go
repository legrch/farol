package journal

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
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

// settled waits no longer than its context, also for a batch under way.
func (j *Journal) settled(ctx context.Context, closing bool) bool {
	stored := make(chan bool, 1)
	go func() { stored <- j.store(ctx, closing) }()
	select {
	case ok := <-stored:
		return ok
	case <-ctx.Done():
		return false
	}
}

func (j *Journal) store(ctx context.Context, closing bool) bool {
	j.mu.Lock()
	before := j.queue.failed()
	j.mu.Unlock()
	for !j.send(ctx) {
		if !j.pause(ctx, flushAgain) {
			return false
		}
	}
	for {
		j.mu.Lock()
		told := j.queue.counts
		tell := told != j.queue.saved
		j.mu.Unlock()
		body := document.New(pair("writer", j.writer))
		if tell {
			body = body.With("diagnostics", told.document())
		}
		if closing {
			body = body.With("closing", true)
		}
		answer, err := j.member.Call(ctx, client.MemberCall{Method: methodFlush, Body: document.Compact(body)})
		if untaken(answer, err) {
			if !j.pause(ctx, flushAgain) {
				return false
			}
			continue
		}
		if err != nil || answer.Status != statusOK {
			return false
		}
		value, _ := document.Decode(answer.Data)
		data, _ := value.(*document.Object)
		j.mu.Lock()
		defer j.mu.Unlock()
		if tell && data.Flag("saved") {
			j.queue.saved = told
		}
		return data.Flag("saved") && data.Flag("drained") && j.queue.failed() == before
	}
}
