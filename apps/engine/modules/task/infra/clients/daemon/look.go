//go:build darwin || linux

package daemon

import (
	"context"
	"errors"
	"path/filepath"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
)

// sight is what one look found of the server.
type sight int

const (
	unsure sight = iota
	runs
	absent
)

// standing is what the names of the server lead to now. A part is zero where its
// name leads to nothing that is admitted.
type standing struct {
	socket  boundaryclient.ControlSocket
	managed string
}

func (d *Daemon) standing(home string) standing {
	var now standing
	now.socket, _ = boundaryclient.Find(d.sockets, codex.ControlSocket(home))
	now.managed, _ = filepath.EvalSymlinks(codex.DaemonManaged(home))
	return now
}

// observe looks first and starts only on evidence that nothing runs, so a start
// whose end was not seen is never followed by another on a guess. The next call
// looks again, and may start once that look finds nothing: Codex holds a startup
// lock, so this leaves one server even where the former start still runs.
func (d *Daemon) observe(ctx context.Context, f *flight) (codex.Server, error) {
	refuse := func(code string) (codex.Server, error) { return codex.Server{}, failure(code) }
	host := f.host
	if !filesystemclient.Canonical(d.account) || !filesystemclient.Canonical(host.Home) {
		return refuse(codex.DaemonUnavailable)
	}
	proven, err := executable(ctx, host)
	if err != nil {
		return refuse(unproven(ctx))
	}
	if private(d.scratch) != nil {
		return refuse(codex.DaemonUnavailable)
	}
	found, server, err := d.look(ctx, host, proven)
	if found != absent {
		return server, err
	}
	if !f.starts {
		f.absent = true
		return codex.Server{}, nil
	}
	f.starting.Store(true)
	said, err := d.command(ctx, host, proven, "start", d.bounds.start)
	switch {
	case errors.Is(err, errRenamed):
		return refuse(codex.DaemonIdentityMismatch)
	case errors.Is(err, errReplaced), errors.Is(err, errCut):
		return refuse(codex.DaemonStartUnknown)
	case err != nil:
		return refuse(codex.DaemonUnavailable)
	}
	// The answer of start is only a sign that it ran: what is proven is what the
	// same look finds afterwards.
	answer, read := codex.ReadDaemon(said)
	switch {
	case read && answer.Stopped():
		return refuse(codex.DaemonUnavailable)
	case !read || !answer.Running():
		return refuse(codex.DaemonStartUnknown)
	}
	found, server, err = d.look(ctx, host, proven)
	if found == absent {
		return refuse(codex.DaemonUnavailable)
	}
	return server, err
}

// look asks Codex once, and proves what it says where that is a running server.
// The server's names have to lead to the same before the question and after the
// proof: otherwise what was proven is not one server, and the caller may ask
// again. The error is why there is no server, unless it is absent.
func (d *Daemon) look(ctx context.Context, host clientport.CodexHost, proven filesystemclient.Stamp) (sight, codex.Server, error) {
	refuse := func(code string) (sight, codex.Server, error) { return unsure, codex.Server{}, failure(code) }
	before := d.standing(host.Home)
	said, err := d.command(ctx, host, proven, "version", d.bounds.version)
	switch {
	case errors.Is(err, errRenamed), errors.Is(err, errReplaced):
		return refuse(codex.DaemonIdentityMismatch)
	case errors.Is(err, errExit):
		// Codex's words for it are not read: Farol looks itself.
		if boundaryclient.Silent(d.sockets, ctx, codex.ControlSocket(host.Home), d.bounds.connect) {
			return absent, codex.Server{}, nil
		}
		return refuse(codex.DaemonStartUnknown)
	case errors.Is(err, errCut):
		return refuse(codex.DaemonStartUnknown)
	case err != nil:
		return refuse(codex.DaemonUnavailable)
	}
	answer, read := codex.ReadDaemon(said)
	switch {
	case read && answer.Stopped():
		return absent, codex.Server{}, nil
	case !read || !answer.Running():
		return refuse(codex.DaemonStartUnknown)
	}
	server, err := d.prove(ctx, host.Home, answer)
	if d.standing(host.Home) != before {
		return refuse(codex.DaemonUnavailable)
	}
	return runs, server, err
}
