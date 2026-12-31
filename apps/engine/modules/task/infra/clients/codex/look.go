//go:build darwin || linux

package codex

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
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
	socket  controlSocket
	managed string
}

func (d *Daemon) standing(home string) standing {
	var now standing
	now.socket, _ = d.sockets.find(domain.ControlSocket(home))
	now.managed, _ = filepath.EvalSymlinks(domain.DaemonManaged(home))
	return now
}

// observe looks first and starts only on evidence that nothing runs, so a start
// whose end was not seen is never followed by another on a guess. The next call
// looks again, and may start once that look finds nothing: Codex holds a startup
// lock, so this leaves one server even where the former start still runs.
func (d *Daemon) observe(ctx context.Context, f *flight) (domain.Server, error) {
	refuse := func(code string) (domain.Server, error) { return domain.Server{}, failure(code) }
	host := f.host
	if !canonical(d.account) || !canonical(host.Home) {
		return refuse(domain.DaemonUnavailable)
	}
	proven, err := executable(ctx, host)
	if err != nil {
		return refuse(unproven(ctx))
	}
	if private(d.scratch) != nil {
		return refuse(domain.DaemonUnavailable)
	}
	found, server, err := d.look(ctx, host, proven)
	if found != absent {
		return server, err
	}
	if !f.starts {
		f.absent = true
		return domain.Server{}, nil
	}
	f.starting.Store(true)
	said, err := d.command(ctx, host, proven, "start", d.bounds.start)
	switch {
	case errors.Is(err, errRenamed):
		return refuse(domain.DaemonIdentityMismatch)
	case errors.Is(err, errReplaced), errors.Is(err, errCut):
		return refuse(domain.DaemonStartUnknown)
	case err != nil:
		return refuse(domain.DaemonUnavailable)
	}
	// The answer of start is only a sign that it ran: what is proven is what the
	// same look finds afterwards.
	answer, read := domain.ReadDaemon(said)
	switch {
	case read && answer.Stopped():
		return refuse(domain.DaemonUnavailable)
	case !read || !answer.Running():
		return refuse(domain.DaemonStartUnknown)
	}
	found, server, err = d.look(ctx, host, proven)
	if found == absent {
		return refuse(domain.DaemonUnavailable)
	}
	return server, err
}

// look asks Codex once, and proves what it says where that is a running server.
// The server's names have to lead to the same before the question and after the
// proof: otherwise what was proven is not one server, and the caller may ask
// again. The error is why there is no server, unless it is absent.
func (d *Daemon) look(ctx context.Context, host client.CodexHost, proven gitMetadataStamp) (sight, domain.Server, error) {
	refuse := func(code string) (sight, domain.Server, error) { return unsure, domain.Server{}, failure(code) }
	before := d.standing(host.Home)
	said, err := d.command(ctx, host, proven, "version", d.bounds.version)
	switch {
	case errors.Is(err, errRenamed), errors.Is(err, errReplaced):
		return refuse(domain.DaemonIdentityMismatch)
	case errors.Is(err, errExit):
		// Codex's words for it are not read: Farol looks itself.
		if d.sockets.silent(ctx, domain.ControlSocket(host.Home), d.bounds.connect) {
			return absent, domain.Server{}, nil
		}
		return refuse(domain.DaemonStartUnknown)
	case errors.Is(err, errCut):
		return refuse(domain.DaemonStartUnknown)
	case err != nil:
		return refuse(domain.DaemonUnavailable)
	}
	answer, read := domain.ReadDaemon(said)
	switch {
	case read && answer.Stopped():
		return absent, domain.Server{}, nil
	case !read || !answer.Running():
		return refuse(domain.DaemonStartUnknown)
	}
	server, err := d.prove(ctx, host.Home, answer)
	if d.standing(host.Home) != before {
		return refuse(domain.DaemonUnavailable)
	}
	return runs, server, err
}
