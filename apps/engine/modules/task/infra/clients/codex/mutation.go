package codex

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
)

func (c *Client) rpc(ctx context.Context, method string, params any) (map[string]json.RawMessage, error) {
	return c.rpcChecked(ctx, method, params, nil)
}

// errNotWritten says that Farol kept a mutation back before its first byte.
var errNotWritten = errors.New("CODEX_MUTATION_NOT_WRITTEN")

// unanswered is the receipt of a mutation without a reply. This client sends
// nothing more either way. Only a handed off task is told that nothing was sent: a
// Chat delegation keeps its fence.
func (c *Client) unanswered(err error, i task.Intent, ref task.Reference) (task.Receipt, error) {
	c.blocked = true
	if errors.Is(err, errNotWritten) && handedOff(i) {
		return refused(task.NotSent), nil
	}
	return unknown(ref), nil
}

// mutationRPC carries the actual immutable intent explicitly to the write
// boundary. It never stores operation authority in context or retargets a Client.
func (c *Client) mutationRPC(ctx context.Context, method string, params any, intent task.Intent, qualified qualification) (map[string]json.RawMessage, error) {
	if !mutationMethod(method) {
		return nil, domain.ErrIdentity
	}
	// Set by the last check, with nothing but the transport's own between it and the
	// write. Those refuse once ctx or the connection has ended, which is all that
	// lets a send return before its check has run. So a send that returned without
	// it has not been written and never will be.
	var cleared atomic.Bool
	m, err := c.rpcChecked(ctx, method, params, func() error {
		// The write lock has been acquired. Retain the originally qualified
		// connection/epoch across lock waiting; do not snapshot a newer epoch.
		if err := qualified.check(c); err != nil {
			return err
		}
		// Binding checks can await. Keep the Parent/intent check last, while the
		// transport write lock is held, after all qualification and frame work.
		if err := c.guard(ctx); err != nil {
			return err
		}
		if c.dispatchRecheck == nil {
			return domain.ErrUnsupported
		}
		if err := checkDispatch(c.dispatchRecheck, ctx, intent); err != nil {
			return domain.ErrIdentity
		}
		if ctx.Err() != nil || c.closed.Load() || !c.now().Before(c.selection.ExpiresAt) {
			return domain.ErrUnavailable
		}
		// Account notifications are consumed independently while either guard
		// awaits. Match the same connection/epoch again, just before writing.
		// Both controls of a running turn refuse one already seen to end.
		if method == "turn/steer" || method == "turn/interrupt" {
			if err := c.steerCurrent(intent.Expected); err != nil {
				return err
			}
		}
		// The guards may have waited, and the connection outlives a server that was
		// replaced meanwhile. The one at the socket's path has to be the selected one.
		if server := c.selection.Server; server != (codex.ServerIdentity{}) && boundaryclient.ServerOf(c.selection.SocketPath) != server {
			return domain.ErrIdentity
		}
		if err := qualified.check(c); err != nil {
			return err
		}
		cleared.Store(true)
		return nil
	})
	if err != nil && !cleared.Load() {
		return nil, errNotWritten
	}
	return m, err
}

// The callback is an injected authority boundary. A panic refuses dispatch,
// without leaking a diagnostic or crashing the asynchronous transport writer.
func checkDispatch(check func(context.Context, task.Intent) error, ctx context.Context, intent task.Intent) (err error) {
	defer func() {
		if recover() != nil {
			err = domain.ErrIdentity
		}
	}()
	return check(ctx, intent)
}

func (c *Client) rpcChecked(ctx context.Context, method string, params any, beforeWrite func() error) (map[string]json.RawMessage, error) {
	if err := c.guard(ctx); err != nil {
		return nil, err
	}
	m, err := c.connection.requestChecked(ctx, method, params, beforeWrite)
	if err != nil {
		return nil, err
	}
	if err := c.guard(ctx); err != nil {
		return nil, err
	}
	return m, nil
}

// qualification is a retained connection/account-epoch witness, not new Task
// admission or a grant. The selected connection is never replaced/requalified
// to recover an invalidated witness.
type qualification struct {
	connection *proxy
	epoch      uint64
}

func (q qualification) check(c *Client) error {
	c.mu.Lock()
	same := q.connection != nil && c.connection == q.connection
	c.mu.Unlock()
	if !same || q.connection.lost.Load() || q.connection.epoch.Load() != q.epoch {
		return domain.ErrUnknown
	}
	return nil
}

func (c *Client) qualify(ctx context.Context) (qualification, error) {
	return c.qualifyFor(ctx, !c.selection.StopOnly)
}

// qualifyFor asks Codex for the model and the project only where listed: a turn that
// runs is stopped also once Codex lists them no more.
func (c *Client) qualifyFor(ctx context.Context, listed bool) (qualification, error) {
	if err := c.verify(ctx); err != nil {
		return qualification{}, unavailableCheck(codex.SelectionChanged)
	}
	if err := c.ensure(ctx); err != nil {
		return qualification{}, unavailableCheck(codex.ConnectionUnavailable)
	}
	qualified := qualification{
		connection: c.connection,
		epoch:      c.connection.epoch.Load(),
	}
	if listed {
		if err := c.catalogue(ctx); err != nil {
			if errors.Is(err, domain.ErrUnsupported) {
				return qualification{}, domain.ErrUnsupported
			}
			return qualification{}, unavailableCheck(codex.ModelsUnreadable)
		}
		if err := c.project(ctx); err != nil {
			if errors.Is(err, domain.ErrIdentity) {
				return qualification{}, domain.ErrIdentity
			}
			return qualification{}, unavailableCheck(codex.ProjectsUnreadable)
		}
	}
	if c.current(ctx, qualified.epoch) != nil || qualified.check(c) != nil {
		switch {
		case qualified.connection.epoch.Load() != qualified.epoch:
			return qualification{}, unavailableCheck(codex.AccountChanged)
		case qualified.connection.lost.Load():
			return qualification{}, unavailableCheck(codex.ConnectionUnavailable)
		default:
			return qualification{}, unavailableCheck(codex.SelectionChanged)
		}
	}
	return qualified, nil
}

func unavailableCheck(code string) error {
	return errors.Join(domain.ErrUnavailable, &domain.CodexFailure{Code: code})
}

func (c *Client) current(ctx context.Context, epoch uint64) error {
	if err := c.verify(ctx); err != nil {
		return err
	}
	if c.connection.lost.Load() || c.connection.epoch.Load() != epoch {
		return domain.ErrUnknown
	}
	return nil
}
