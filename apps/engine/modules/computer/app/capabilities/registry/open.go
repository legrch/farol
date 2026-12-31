package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Open opens the log of a connection that has joined, then its tools. It refuses
// an engine that serves an unusable part of a set of methods.
func (e *Capability) Open(ctx context.Context, session capability.ToolSession) (capability.ToolRegistry, func(context.Context), error) {
	offer, err := catalogue.Eligible(session.Member.Capabilities(), session.Launch.Opened)
	if err != nil {
		return nil, nil, err
	}
	log, err := e.dependencies.Logs.Open(ctx, session.Member, session.Launch.Opened.Endpoint.Binding)
	if err != nil {
		return nil, nil, err
	}
	return newRegistry(e.dependencies, session, log, offer), log.Close, nil
}

func newRegistry(deps Deps, session capability.ToolSession, log client.MemberLog, offer catalogue.Offer) *connection {
	b, e := session.Launch.Opened.Endpoint.Binding, session.Launch.Opened.Execution
	r := &connection{
		deps: deps, session: session, log: log, offer: offer, tools: map[string]catalogue.Tool{}, state: make(chan *ledger[start], 1),
		context: document.New(pair("profileId", b.ProfileID), pair("backendGeneration", b.BackendGeneration)),
		binding: document.New(pair("buildId", b.BuildID), pair("profileId", b.ProfileID), pair("backendGeneration", b.BackendGeneration),
			pair("runtimeId", b.RuntimeID), pair("connectorGeneration", b.ConnectorGeneration)),
		execution: document.New(pair("ownerId", e.OwnerID), pair("sessionId", e.SessionID), pair("taskId", e.TaskID), pair("taskEpoch", e.TaskEpoch),
			pair("participantId", e.ParticipantID), pair("turnId", e.TurnID), pair("generation", e.Generation)),
	}
	r.state <- &ledger[start]{}
	served := catalogue.Served(offer)
	r.list = catalogue.List(served)
	for _, tool := range served {
		r.tools[tool.Name] = tool
	}
	return r
}
