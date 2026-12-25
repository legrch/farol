package publication

import (
	"slices"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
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

// retain keeps the read of a route that is live at now: one first read after its
// end, or before its approval, gives nobody a way. It replaces what was held of
// the binding, unless that is of a newer route: a read may arrive late. The
// oldest goes when it is full.
func (k *Retained) retain(read codexclient.AuthoritySnapshot, now time.Time) {
	if k == nil || now.Before(read.Selection.GrantedAt) || !now.Before(read.Selection.ExpiresAt) {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	entry := route{read: read}
	if at := k.at(read.Selection.Binding); at >= 0 {
		if older(read, k.routes[at].read) {
			return
		}
		entry.from = k.routes[at].from
		k.routes = slices.Delete(k.routes, at, at+1)
	}
	if len(k.routes) == retainedRoutes {
		k.routes = slices.Delete(k.routes, 0, 1)
	}
	k.routes = append(k.routes, entry)
}

// older says that read is of a route from before the one held was read.
func older(read, held codexclient.AuthoritySnapshot) bool {
	return read.HostGeneration < held.HostGeneration || read.ComputerGeneration < held.ComputerGeneration ||
		read.Selection.GrantedAt.Before(held.Selection.GrantedAt)
}

// of is the read held of the binding.
func (k *Retained) of(binding task.Binding) (codexclient.AuthoritySnapshot, bool) {
	var none codexclient.AuthoritySnapshot
	if k == nil {
		return none, false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	at := k.at(binding)
	if at < 0 {
		return none, false
	}
	return k.routes[at].read, true
}

// window is where the window of a new grant of a held binding begins. A
// selection lives 12 hours at most, so it moves on before it ends, and stays put
// meanwhile: the clients of a lifetime are of one equal selection. A grant keeps
// the one it was made with.
func (k *Retained) window(binding task.Binding, now time.Time) (time.Time, bool) {
	if k == nil {
		return time.Time{}, false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	at := k.at(binding)
	if at < 0 {
		return time.Time{}, false
	}
	if from := k.routes[at].from; from.IsZero() || now.Before(from) || !now.Before(from.Add(stopWindow-stopMargin)) {
		k.routes[at].from = now
	}
	return k.routes[at].from, true
}

// at is under the lock.
func (k *Retained) at(binding task.Binding) int {
	return slices.IndexFunc(k.routes, func(r route) bool { return r.read.Selection.Binding.Same(binding) })
}
