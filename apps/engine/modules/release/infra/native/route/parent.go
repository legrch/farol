package route

import (
	"context"
	"os"
	"time"
)

// Parents lends existing profile and installation directories to the
// initiator. Their lifetime is limited to the synchronous callback. Never
// retain or close a borrowed file. This view cannot stand in for the
// helper's separate, mandatory pin of the prepared operation.
type Parents struct {
	Home, Applications, Update, State                                 *os.File
	HomeIdentity, ApplicationsIdentity, UpdateIdentity, StateIdentity Identity
	SharedParent                                                      bool
	scope                                                             *borrowScope
}

// Reverify checks the original directory graph at an effect boundary.
func (p Parents) Reverify(ctx context.Context) error { return p.scope.reverify(ctx) }

// WithParents opens no operation directory. The caller must take ownership
// of the profile and slot separately before inspecting mutable update state.
func WithParents(ctx context.Context, homePath, location string, until time.Time, fn func(context.Context, Parents) error) error {
	return withParents(ctx, homePath, location, until, nativeFilesystem(), fn)
}

func withParents(ctx context.Context, homePath, location string, until time.Time, fs filesystem, fn func(context.Context, Parents) error) (result error) {
	if fn == nil {
		return dependencyFailure(ctx)
	}
	r, err := openGraph(ctx, homePath, nil, location, until, fs)
	if err != nil {
		return err
	}
	defer func() { result = combine(result, r.Close()) }()
	return r.borrow(ctx, func(active context.Context, o *owner, scope *borrowScope) error {
		return fn(active, Parents{
			Home: o.nodes[o.home].file, Applications: o.nodes[o.apps].file,
			Update: o.nodes[o.update].file, State: o.nodes[o.state].file,
			HomeIdentity: o.nodes[o.home].pin.identity(), ApplicationsIdentity: o.nodes[o.apps].pin.identity(),
			UpdateIdentity: o.nodes[o.update].pin.identity(), StateIdentity: o.nodes[o.state].pin.identity(),
			SharedParent: o.shared, scope: scope,
		})
	})
}
