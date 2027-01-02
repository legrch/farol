package publication

import (
	"slices"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// retainedRoutes bounds what one run remembers.
const retainedRoutes = 64

// Retained holds, for one run, the last read of each binding a grant was made
// for, or what a stop reached where there was none, so that its owner can still
// stop a turn. Only cut reads it. Nothing of it is saved: a restart forgets it.
type Retained struct {
	mu     sync.Mutex
	routes []route
}

// origin says who made a read.
type origin int

const (
	// saved is a read of the saved route, of the Codex of the settings.
	saved origin = iota
	// agent is a read an agent was granted under, and reached one a stop looked
	// for. Both stand on the managed program, which the desktop's proof does not
	// speak of.
	agent
	reached
)

type route struct {
	read   selectionclient.AuthoritySnapshot
	origin origin
	// window is that of the stop's selection, unstarted until one is asked.
	window window
}

// retain keeps the read of a route that is live at now: one first read after its
// end, or before its approval, gives nobody a way. It replaces what was held of
// the binding, unless that is of a newer route: a read may arrive late. What was
// reached is of no route: it replaces and is replaced by any. The oldest goes
// when it is full.
func (k *Retained) retain(read selectionclient.AuthoritySnapshot, from origin, now time.Time) {
	if k == nil || now.Before(read.Selection.GrantedAt) || !now.Before(read.Selection.ExpiresAt) {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	entry := route{
		read:   read,
		origin: from,
	}
	if at := k.at(read.Selection.Binding); at >= 0 {
		if from != reached && k.routes[at].origin != reached && older(read, k.routes[at].read) {
			return
		}
		entry.window = k.routes[at].window
		k.routes = slices.Delete(k.routes, at, at+1)
	}
	if len(k.routes) == retainedRoutes {
		k.routes = slices.Delete(k.routes, 0, 1)
	}
	k.routes = append(k.routes, entry)
}

// older says that read is of a route from before the one held was read.
func older(read, held selectionclient.AuthoritySnapshot) bool {
	return read.HostGeneration < held.HostGeneration || read.ComputerGeneration < held.ComputerGeneration ||
		read.Selection.GrantedAt.Before(held.Selection.GrantedAt)
}

// of is the read held of the binding, and who made it.
func (k *Retained) of(binding task.Binding) (selectionclient.AuthoritySnapshot, origin, bool) {
	var none selectionclient.AuthoritySnapshot
	if k == nil {
		return none, saved, false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	at := k.at(binding)
	if at < 0 {
		return none, saved, false
	}
	return k.routes[at].read, k.routes[at].origin, true
}

// window is where the window of a new grant of a held binding begins. A grant
// keeps the one it was made with.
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
	return k.routes[at].window.start(now), true
}

// at is under the lock.
func (k *Retained) at(binding task.Binding) int {
	return slices.IndexFunc(k.routes, func(r route) bool { return r.read.Selection.Binding.Same(binding) })
}
