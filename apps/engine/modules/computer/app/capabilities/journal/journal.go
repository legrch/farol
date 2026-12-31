package journal

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

const (
	methodLabels = "operation.log.labels"
	methodAppend = "operation.log.append"
	methodFlush  = "operation.log.flush"

	statusOK          = "ok"
	statusUnavailable = "unavailable"
)

// journal is the log of one connection. It is safe for concurrent use.
type journal struct {
	deps    Dependencies
	member  client.Member
	binding wire.Binding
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

// ask gives the data of an ok answer.
func (j *journal) ask(ctx context.Context, method string, body *document.Object) (*document.Object, bool) {
	answer, err := j.member.Call(ctx, client.MemberCall{Method: method, Body: document.Compact(body)})
	if err != nil || answer.Status != statusOK {
		return nil, false
	}
	value, err := document.Decode(answer.Data)
	data, ok := value.(*document.Object)
	return data, err == nil && ok
}

func pair(key string, value any) document.Pair {
	return document.Pair{Key: key, Value: value}
}

// lock guards state: the one value in it is the right to use that state.
type lock chan struct{}

func newLock() lock {
	return make(lock, 1)
}

func (l lock) Lock() {
	l <- struct{}{}
}

func (l lock) Unlock() {
	<-l
}
