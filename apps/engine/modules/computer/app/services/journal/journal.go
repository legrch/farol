// Package journal is the recording side of the operations log in a process that
// serves a connector. The engine alone reads and writes the log and decides
// every row; this process hands it events. Recording never waits and never
// fails the call it records: events wait in a bounded queue and are sent in
// order, one batch at a time. A batch whose answer is not known is counted as
// lost and is never sent again.
package journal

import (
	"context"
	"fmt"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

const (
	methodLabels = "operation.log.labels"
	methodAppend = "operation.log.append"
	methodFlush  = "operation.log.flush"

	statusOK          = "ok"
	statusUnavailable = "unavailable"
)

// labelsWithin is how long a call waits for the names of the workspaces.
const labelsWithin = 100 * time.Millisecond

// Clock is the time that records carry.
type Clock interface{ Now() time.Time }

// Dependencies are what a journal needs. All are required.
type Dependencies struct {
	IDs    client.IDs
	Timers client.Timers
	Clock  Clock
	// WithTimeout is context.WithTimeout.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// Entry opens a journal for each connection.
type Entry struct{ dependencies Dependencies }

// NewEntry returns the entry over its dependencies.
func NewEntry(dependencies Dependencies) *Entry { return &Entry{dependencies: dependencies} }

// Journal is the log of one connection. It is safe for concurrent use.
type Journal struct {
	deps    Dependencies
	member  client.Member
	binding connector.Binding
	// writer names this process in the log.
	writer string
	ctx    context.Context

	// turn holds one value while somebody sends records.
	turn lock

	mu lock
	// labels are the last names known, nil before the first answer; asked counts
	// the questions, of which the last one's answer is kept.
	labels map[string]string
	asked  int
	queue  queue
	// pumping says that a goroutine sends what waits. closed drops every further
	// record.
	pumping, closed bool
}

// Open starts the log of a connection and asks for the names of the workspaces.
func (e *Entry) Open(ctx context.Context, member client.Member, binding connector.Binding) (client.MemberJournal, error) {
	id, err := e.dependencies.IDs.NewID()
	if err != nil {
		return nil, err
	}
	j := &Journal{deps: e.dependencies, member: member, binding: binding, ctx: context.WithoutCancel(ctx), turn: newLock(), mu: newLock(),
		writer: fmt.Sprintf("%013d-%s", e.dependencies.Clock.Now().UnixMilli(), id)}
	j.queue.saved = j.queue.counts
	j.labels = j.named(ctx)
	return j, nil
}

// Label asks for the names again and gives the one of a workspace.
func (j *Journal) Label(ctx context.Context, workspaceID string) string {
	j.mu.Lock()
	j.asked++
	question := j.asked
	j.mu.Unlock()
	labels := j.named(ctx)
	j.mu.Lock()
	defer j.mu.Unlock()
	if labels != nil && question == j.asked && !j.closed {
		j.labels = labels
	}
	return j.labels[workspaceID]
}

// named is nil where the log did not answer in time, which is not the same as no
// workspaces.
func (j *Journal) named(ctx context.Context) map[string]string {
	bounded, stop := j.deps.WithTimeout(ctx, labelsWithin)
	defer stop()
	data, ok := j.ask(bounded, methodLabels, document.New())
	if !ok {
		return nil
	}
	labels := map[string]string{}
	for _, value := range data.List("workspaces") {
		workspace, _ := value.(*document.Object)
		if _, known := labels[workspace.Text("id")]; !known {
			labels[workspace.Text("id")] = workspace.Text("label")
		}
	}
	return labels
}

// call sends one request and waits for its answer no longer than ctx. A caller
// that gives up leaves the request to its own end: a context that ends in the
// middle of a frame ends the connection, and with it every call of the model.
func (j *Journal) call(ctx context.Context, method string, body *document.Object) (client.MemberAnswer, error) {
	if ctx.Err() != nil {
		return client.MemberAnswer{}, ctx.Err()
	}
	type said struct {
		answer client.MemberAnswer
		err    error
	}
	answered := make(chan said, 1)
	go func() {
		answer, err := j.member.Call(j.ctx, client.MemberCall{Method: method, Body: document.Compact(body)})
		answered <- said{answer, err}
	}()
	select {
	case got := <-answered:
		return got.answer, got.err
	case <-ctx.Done():
		return client.MemberAnswer{}, ctx.Err()
	}
}

// ask gives the data of an ok answer.
func (j *Journal) ask(ctx context.Context, method string, body *document.Object) (*document.Object, bool) {
	answer, err := j.call(ctx, method, body)
	if err != nil || answer.Status != statusOK {
		return nil, false
	}
	value, err := document.Decode(answer.Data)
	data, ok := value.(*document.Object)
	return data, err == nil && ok
}

// Begin records that a call began.
func (j *Journal) Begin(call client.JournalCall) func(*document.Object) {
	began := j.deps.Clock.Now()
	id, err := j.deps.IDs.NewID()
	if err != nil {
		j.lose()
		return func(*document.Object) {}
	}
	event := lifecycle{id: id, call: call, binding: j.binding, began: began}
	j.record(event.started(), false)
	return func(answer *document.Object) { j.record(event.observed(answer, j.deps.Clock.Now()), true) }
}

func pair(key string, value any) document.Pair { return document.Pair{Key: key, Value: value} }

// lock guards state: the one value in it is the right to use that state.
type lock chan struct{}

func newLock() lock { return make(lock, 1) }

func (l lock) Lock()   { l <- struct{}{} }
func (l lock) Unlock() { <-l }
