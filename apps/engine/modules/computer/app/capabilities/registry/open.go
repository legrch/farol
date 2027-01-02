package registry

import (
	"cmp"
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

var errClient = errors.New("unknown connector client")

// Open opens the log of a connection that has joined, then its tools. It refuses
// an engine that serves an unusable part of a set of methods.
func (e *Capability) Open(ctx context.Context, session capabilityport.ToolSession) (*capabilityport.ToolOpenResult, error) {
	offer, err := catalogue.Eligible(session.Member.Capabilities(), session.Launch.Opened)
	if err != nil {
		return nil, err
	}
	source := audit.SourceOf(cmp.Or(session.Launch.Client, e.dependencies.Client))
	if source == "" {
		return nil, errClient
	}
	log, err := e.dependencies.Logs.Open(ctx, clientport.LogOpenParams{
		Member:  session.Member,
		Binding: session.Launch.Opened.Endpoint.Binding,
	})
	if err != nil {
		return nil, err
	}
	return &capabilityport.ToolOpenResult{
		Registry: newRegistry(e.dependencies, session, log, offer, source),
		Settle:   log.Close,
	}, nil
}

func newRegistry(deps Deps, session capabilityport.ToolSession, log clientport.MemberLog, offer catalogue.Offer, source audit.Source) *connection {
	b, e := session.Launch.Opened.Endpoint.Binding, session.Launch.Opened.Execution
	r := &connection{
		source:  source,
		deps:    deps,
		session: session,
		log:     log,
		offer:   offer,
		tools:   map[string]catalogue.Tool{},
		state:   make(chan *ledger[start], 1),
		context: document.New(pair("profileId", b.ProfileID), pair("backendGeneration", b.BackendGeneration)),
		binding: document.New(pair("buildId", b.BuildID), pair("profileId", b.ProfileID), pair("backendGeneration", b.BackendGeneration),
			pair("runtimeId", b.RuntimeID), pair("connectorGeneration", b.ConnectorGeneration)),
		execution: document.New(pair("ownerId", e.OwnerID), pair("sessionId", e.SessionID), pair("taskId", e.TaskID), pair("taskEpoch", e.TaskEpoch),
			pair("participantId", e.ParticipantID), pair("turnId", e.TurnID), pair("generation", e.Generation)),
	}
	r.state <- &ledger[start]{}
	tools := catalogue.All()
	if source == audit.Claude {
		r.offer, tools, r.list = offer.ForClaude()
	} else {
		r.list = catalogue.List()
	}
	for _, tool := range tools {
		r.tools[tool.Name] = tool
	}
	return r
}
