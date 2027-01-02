package registry

import (
	"slices"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// kept bounds what is remembered of the operations of one connection. One that
// fell out is taken for new, as after a reconnect.
const kept = 1024

// ledger remembers a value for each of the last operations, the oldest first.
type ledger[T any] struct {
	held  map[string]*T
	order []string
}

func (l *ledger[T]) get(id string) *T {
	return l.held[id]
}

// add remembers a value for an ID that has none.
func (l *ledger[T]) add(id string, value *T) *T {
	if l.held == nil {
		l.held = map[string]*T{}
	}
	if len(l.order) >= kept {
		delete(l.held, l.order[0])
		l.order = l.order[1:]
	}
	l.held[id] = value
	l.order = append(l.order, id)
	return value
}

// drop forgets an ID that still has this very value.
func (l *ledger[T]) drop(id string, value *T) {
	if l.held[id] != value {
		return
	}
	delete(l.held, id)
	l.order = slices.DeleteFunc(l.order, func(held string) bool { return held == id })
}

// start is one command, without its text or its input.
type start struct {
	asked  string
	handle string
	target clientport.JournalTarget
}

// locked runs one step on the commands that were started.
func (r *connection) locked(step func(*ledger[start])) {
	held := <-r.state
	step(held)
	r.state <- held
}
