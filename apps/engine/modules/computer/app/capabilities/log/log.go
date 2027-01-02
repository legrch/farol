package log

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

const (
	methodLabels = "operation.log.labels"
	methodAppend = "operation.log.append"
	methodFlush  = "operation.log.flush"

	statusOK          = "ok"
	statusUnavailable = "unavailable"
)

// recorder is the log of one connection. It is safe for concurrent use.
type recorder struct {
	deps    Deps
	member  clientport.Member
	binding identity.Binding
	// writer names this process in the log.
	writer string
	ctx    context.Context

	// turn holds one value while somebody sends records.
	turn gate.Lock

	mu gate.Lock
	// labels are the last names known, nil before the first answer; asked counts
	// the questions, of which the last one's answer is kept.
	labels map[string]string
	asked  int
	queue  queue
	// pumping says that a goroutine sends what waits. closed drops every further
	// record.
	pumping bool
	closed  bool
}

// ask gives the data of an ok answer.
func (j *recorder) ask(ctx context.Context, method string, body *document.Object) (*document.Object, bool) {
	answer, err := j.member.Call(ctx, clientport.MemberCall{
		Method: method,
		Body:   document.Compact(body),
	})
	if err != nil || answer.Status != statusOK {
		return nil, false
	}
	value, err := document.Decode(answer.Data)
	data, ok := value.(*document.Object)
	return data, err == nil && ok
}

func pair(key string, value any) document.Pair {
	return document.Pair{
		Key:   key,
		Value: value,
	}
}
