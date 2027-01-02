package log

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/fake"
)

// owner is the engine's log. It answers each request with the next scripted
// answer of its method, or as a log that keeps everything.
type owner struct {
	clientport.Member
	mu       sync.Mutex
	scripted map[string][]reply
	asked    map[string][]*document.Object
	arrived  chan string
	done     chan struct{}
}

type reply struct {
	status string
	code   string
	data   string
	err    error
	hold   chan struct{}
}

func newOwner() *owner {
	return &owner{
		scripted: map[string][]reply{},
		asked:    map[string][]*document.Object{},
		arrived:  make(chan string, 4096),
		done:     make(chan struct{}),
	}
}

func (o *owner) Done() <-chan struct{} { return o.done }

func (o *owner) Call(ctx context.Context, call clientport.MemberCall) (clientport.MemberAnswer, error) {
	value, _ := document.Decode(call.Body)
	next := reply{
		status: "ok",
		data: map[string]string{
			methodLabels: `{"workspaces":[{"id":"w","label":"Mine"},{"id":"w","label":"Second"}]}`,
			methodAppend: kept(value),
			methodFlush:  `{"saved":true,"drained":true}`,
		}[call.Method],
	}
	o.mu.Lock()
	o.asked[call.Method] = append(o.asked[call.Method], value.(*document.Object))
	if script := o.scripted[call.Method]; len(script) > 0 {
		next, o.scripted[call.Method] = script[0], script[1:]
	}
	o.mu.Unlock()
	o.arrived <- call.Method
	if next.hold != nil {
		select {
		case <-next.hold:
		case <-ctx.Done():
			return clientport.MemberAnswer{}, failure.Wrap(failure.Unknown, "gave_up", ctx.Err())
		}
	}
	return clientport.MemberAnswer{
		Status: next.status,
		Code:   next.code,
		Data:   []byte(next.data),
	}, next.err
}

func (o *owner) bodies(method string) []*document.Object {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]*document.Object(nil), o.asked[method]...)
}

// kept is the answer of a log that keeps a whole batch.
func kept(body any) string {
	batch, _ := body.(*document.Object)
	if batch == nil {
		return ""
	}
	words := make([]string, len(batch.List("entries")))
	for i := range words {
		words[i] = `"kept"`
	}
	return `{"entries":[` + strings.Join(words, ",") + `],"saved":true}`
}

type names struct {
	mu   sync.Mutex
	next int
	err  error
}

func (n *names) NewID() (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.next++
	return fmt.Sprintf("id-%d", n.next), n.err
}

var began = time.UnixMilli(1700000000000)

var bound = identity.Binding{
	BuildID:           "build",
	RuntimeID:         "runtime",
	BackendGeneration: "backend",
}

func opened(t *testing.T, o *owner) (*recorder, *fake.Timers, *names) {
	t.Helper()
	timers, ids := &fake.Timers{}, &names{}
	entry := New(Deps{
		IDs:       ids,
		Timers:    timers,
		Clock:     fake.Clock{At: began},
		Deadlines: systemclock.System{},
	})
	j, err := entry.Open(context.Background(), clientport.LogOpenParams{
		Member:  o,
		Binding: bound,
	})
	if err != nil {
		t.Fatal(err)
	}
	return j.(*recorder), timers, ids
}

func ok() *document.Object { return document.New(pair("status", "ok")) }
