package journal

import (
	"context"
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

const (
	// A batch and its frame stay under 32 KiB, so that writing one never makes
	// another request see backpressure.
	batchEntries = 64
	batchBytes   = 28 << 10
	// What waits at most, and the share of it that beginnings leave for ends.
	queueEntries = 1024
	queueBytes   = 1 << 20
	endShare     = 16
	// How soon records that nobody took are sent again, and how soon while a
	// caller waits.
	sendAgain  = 250 * time.Millisecond
	flushAgain = 25 * time.Millisecond
)

// entry is one record and its bytes in a batch.
type entry struct {
	value any
	bytes int
}

// queue is the records that wait, those in flight included.
type queue struct {
	entries []entry
	bytes   int
	// counts are what this process could not record, and saved what the log
	// confirmed of them. changed says that they have to be told.
	counts, saved counts
	changed       bool
	// unkept are the batches that the log owner could not write. It has counted
	// what they held.
	unkept int
}

type counts struct{ failures, dropped int }

func (c counts) document() *document.Object {
	return document.New(pair("unmappedCodes", 0.0), pair("rejectedMetadata", 0.0), pair("recentRejections", []any{}),
		pair("writeFailures", float64(c.failures)), pair("droppedEntries", float64(c.dropped)), pair("unrecordedUncertainEntries", float64(c.dropped)))
}

func (q *queue) lose(entries int) {
	q.counts.dropped += entries
	q.changed = true
}

// put adds one record. A full queue loses what comes in; the last places are for
// ends, so that a burst of beginnings cannot push them out.
func (q *queue) put(record entry, ends bool) {
	entriesRoom, bytesRoom := queueEntries, queueBytes
	if !ends {
		entriesRoom -= queueEntries / endShare
		bytesRoom -= queueBytes / endShare
	}
	if len(q.entries) >= entriesRoom || q.bytes+record.bytes > bytesRoom {
		q.lose(1)
		return
	}
	q.entries = append(q.entries, record)
	q.bytes += record.bytes
}

func (q *queue) waits() bool { return len(q.entries) > 0 || q.changed }

// next is how many records the next batch has.
func (q *queue) next() int {
	count, bytes := 0, 0
	for count < min(len(q.entries), batchEntries) {
		bytes += q.entries[count].bytes
		if count > 0 && bytes > batchBytes {
			break
		}
		count++
	}
	return count
}

func (q *queue) drop(count int) {
	for _, record := range q.entries[:count] {
		q.bytes -= record.bytes
	}
	q.entries = slices.Delete(q.entries, 0, count)
}

func (q *queue) failed() int { return q.counts.failures + q.unkept }

// record puts one record in the queue and has it sent.
func (j *Journal) record(value *document.Object, ends bool) {
	one := entry{value: value, bytes: len(document.Compact(value)) + 1}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		j.queue.lose(1)
		return
	}
	j.queue.put(one, ends)
	j.pump()
}

func (j *Journal) lose() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.queue.lose(1)
	if !j.closed {
		j.pump()
	}
}

// pump has what waits sent by a goroutine that ends when nothing waits.
func (j *Journal) pump() {
	if j.pumping {
		return
	}
	j.pumping = true
	go func() {
		for {
			j.mu.Lock()
			// What is left at the close is sent by the close, and nothing after it.
			if j.closed || !j.queue.waits() {
				j.pumping = false
				j.mu.Unlock()
				return
			}
			j.mu.Unlock()
			if !j.send(j.ctx) && !j.pause(j.ctx, sendAgain) {
				// There is nobody to send to any more.
				return
			}
		}
	}()
}

// pause waits, false where the context or the connection ended first.
func (j *Journal) pause(ctx context.Context, length time.Duration) bool {
	due, stop := j.deps.Timers.Timer(length)
	defer stop()
	select {
	case <-due:
		return true
	case <-ctx.Done():
	case <-j.member.Done():
	}
	return false
}

// send sends all that waits, in order. False means that nobody takes it now.
func (j *Journal) send(ctx context.Context) bool {
	select {
	case j.turn <- struct{}{}:
		defer func() { <-j.turn }()
	case <-ctx.Done():
		return false
	}
	for {
		j.mu.Lock()
		if !j.queue.waits() {
			j.mu.Unlock()
			return true
		}
		count, told := j.queue.next(), j.queue.counts
		entries := make([]any, count)
		for i, record := range j.queue.entries[:count] {
			entries[i] = record.value
		}
		tell := told != j.queue.saved
		j.queue.changed = false
		j.mu.Unlock()
		if count == 0 && !tell {
			return true
		}
		if !j.transfer(entries, told, tell) {
			return false
		}
	}
}

// transfer sends one batch once. False means that it was provably not taken.
func (j *Journal) transfer(entries []any, told counts, tell bool) bool {
	body := document.New(pair("writer", j.writer))
	if tell {
		body = body.With("diagnostics", told.document())
	}
	// A caller that gave up does not make a batch unknown.
	answer, err := j.member.Call(j.ctx, client.MemberCall{Method: methodAppend, Body: document.Compact(body.With("entries", entries))})
	j.mu.Lock()
	defer j.mu.Unlock()
	if untaken(answer, err) {
		j.queue.changed = j.queue.changed || tell
		return false
	}
	j.queue.drop(len(entries))
	var saved, unkept, fits bool
	if err == nil && answer.Status == statusOK {
		saved, unkept, fits = receipt(answer.Data, len(entries))
	}
	if !fits {
		// Counts alone lose no event, and telling them again at once could go on
		// for ever. The next record or flush takes them.
		j.queue.counts.failures++
		if len(entries) > 0 {
			j.queue.lose(len(entries))
		}
		return true
	}
	if tell && saved {
		j.queue.saved = told
	}
	if unkept {
		j.queue.unkept++
	} else if tell && !saved {
		j.queue.counts.failures++
	}
	return true
}

// What became of one record, as the log owner says it (the audit service).
const (
	entryKept    = "kept"
	entryRefused = "refused"
	entryUnknown = "unknown"
)

// receipt reads the owner's answer to a batch. fits says that it answers every
// record and whether the counts were stored, unkept that a record was not
// written.
func receipt(raw []byte, batch int) (saved, unkept, fits bool) {
	value, _ := document.Decode(raw)
	data, _ := value.(*document.Object)
	if data == nil {
		return false, false, false
	}
	member, _ := data.Member("saved")
	saved, fits = member.(bool)
	listed, _ := data.Member("entries")
	entries, isList := listed.([]any)
	fits = fits && isList && len(entries) == batch
	for _, entry := range entries {
		word, _ := entry.(string)
		fits = fits && (word == entryKept || word == entryRefused || word == entryUnknown)
		unkept = unkept || word == entryUnknown
	}
	return saved, unkept, fits
}

// untaken says that asking again cannot repeat anything: the request was never
// sent, or the engine refused it before any handler ran.
func untaken(answer client.MemberAnswer, err error) bool {
	if err != nil {
		return failure.Of(err) == failure.Unavailable
	}
	return answer.Status == statusUnavailable && (answer.Code == "handler_backpressure" || answer.Code == "capability_unavailable")
}

// Flush has the log owner store every record of this process.
func (j *Journal) Flush(ctx context.Context, within time.Duration) (writer string, diagnostics []byte, ok bool) {
	bounded, stop := j.deps.WithTimeout(ctx, within)
	defer stop()
	ok = j.settled(bounded, false)
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.writer, document.Compact(j.queue.counts.document()), ok
}

// Close stores what is left.
func (j *Journal) Close(ctx context.Context) {
	j.mu.Lock()
	j.closed = true
	j.mu.Unlock()
	j.settled(ctx, true)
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
