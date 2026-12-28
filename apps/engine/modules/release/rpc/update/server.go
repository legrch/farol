// Package update is the typed inbound adapter of the installed updater: the
// release.update.* methods over the one updater of an engine. The desktop opens it
// with the ports it has, takes its effects with next, performs them and answers
// them. Nothing runs before open.
package update

import (
	"connectrpc.com/connect/v2"
	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	"github.com/legrch/farol/gen/release/v1/releasev1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Server holds the one updater of an engine.
type Server struct{ updater *owner.Lifetime }

// New returns the server over updater. It starts nothing.
func New(updater *owner.Lifetime) *Server { return &Server{updater: updater} }

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	releasev1connect.RegisterUpdateServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. An effect carries an
// operation identity, which nothing here deduplicates: the desktop never resends a
// call. A command and next run beside the pipe reader: a command waits for effects
// that the same desktop performs and answers, so it must not hold the reader.
// Answers and progress stay on it, which keeps their order.
//
// lose ends the channel of the updater. The desktop is reached over the pipe alone:
// once that is gone, or an effect that was handed out is with nobody, no effect can
// be performed or answered again.
func Methods(opened map[string]rpc.Method, lose func()) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"release.update.open":        opening.Effect(refusal).Beside().Gone(lose),
		"release.update.status":      observing.Read(refusal),
		"release.update.check":       checking.Effect(refusal).Beside(),
		"release.update.manual":      searching.Effect(refusal).Beside(),
		"release.update.scheduled":   ticking.Effect(refusal).Beside(),
		"release.update.download":    downloading.Effect(refusal).Beside(),
		"release.update.skip":        skipping.Effect(refusal).Beside(),
		"release.update.later":       deferring.Effect(refusal).Beside(),
		"release.update.prepare":     preparing.Effect(refusal).Beside(),
		"release.update.restart":     restarting.Effect(refusal).Beside(),
		"release.update.confirm":     confirming.Effect(refusal).Beside(),
		"release.update.acknowledge": acknowledging.Effect(refusal).Beside(),
		"release.update.automatic":   automating.Effect(refusal).Beside(),
		"release.update.onquit":      consenting.Effect(refusal).Beside(),
		"release.update.quit":        quitting.Effect(refusal).Beside(),
		"release.update.close":       closing.Effect(refusal).Beside(),
		"release.update.next":        taking.Read(unsent(lose)).Beside().Undelivered(lose),
		"release.update.answer":      answering.Effect(refusal),
		"release.update.progress":    progressing.Effect(refusal),
	})
}
