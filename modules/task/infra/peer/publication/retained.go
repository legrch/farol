package publication

import (
	"slices"
	"sync"
	"time"

	"github.com/legrch/farol/modules/task/domain/task"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
)

// retainedRoutes bounds what one run remembers.
const retainedRoutes = 64

// Retained holds, for one run, the last read of each binding a grant was made
// for, so that its owner can still stop a turn once the route expired or was
// withdrawn. Nothing of it is saved: a restart forgets it.
type Retained struct {
	mu     sync.Mutex
	routes []route
}

type route struct {
	read codexclient.AuthoritySnapshot
	// from begins the window of the stop's selection, zero until one is asked.
	from time.Time
}

// retain replaces what was held of the binding. The oldest goes when it is full.
func (k *Retained) retain(read codexclient.AuthoritySnapshot) {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	entry := route{read: read}
	if at := k.at(read.Selection.Binding); at >= 0 {
		entry.from = k.routes[at].from
		k.routes = slices.Delete(k.routes, at, at+1)
	}
	if len(k.routes) == retainedRoutes {
		k.routes = slices.Delete(k.routes, 0, 1)
	}
	k.routes = append(k.routes, entry)
}

// of is the read held of the binding and the beginning of its window. A
// selection lives 12 hours at most, so the window moves on before it ends, and
// stays put meanwhile: the clients of a lifetime are of one equal selection.
func (k *Retained) of(binding task.Binding, now time.Time) (codexclient.AuthoritySnapshot, time.Time, bool) {
	var none codexclient.AuthoritySnapshot
	if k == nil {
		return none, time.Time{}, false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	at := k.at(binding)
	if at < 0 {
		return none, time.Time{}, false
	}
	if from := k.routes[at].from; from.IsZero() || now.Before(from) || !now.Before(from.Add(stopWindow-stopMargin)) {
		k.routes[at].from = now
	}
	return k.routes[at].read, k.routes[at].from, true
}

// at is under the lock.
func (k *Retained) at(binding task.Binding) int {
	return slices.IndexFunc(k.routes, func(r route) bool { return r.read.Selection.Binding.Same(binding) })
}
