package policy

import (
	"context"
	"encoding/json"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// One change of the document as the desktop asks for it: a kind of a closed
// set, the values it measured, its clock and, where the change was decided over
// one revision, that revision. The input is read here, with the limits and the
// refusal of the desktop's former schema, before the owner sees anything.

// Writes is the owner of the document as a change reaches it.
type Writes interface {
	Change(context.Context, service.ChangeCommand) (*service.ChangeResult, error)
	Route(context.Context, service.RouteCommand) (*service.RouteResult, error)
}

// Run makes one parsed change.
type Run func(context.Context, Writes) (service.Outcome, error)

// Asked is one change as the wire carries it.
type Asked struct {
	Kind, Now string
	Revision  *uint64
	Input     []byte
	// BuildID is the running build, which no request names.
	BuildID string
}

// routeKind approves one Task route.
const routeKind = "codexRoute"

// ruled are the kinds a domain rule decides, with what each asks of the write.
var ruled = map[string]func(*service.ChangeCommand){
	"add": nil, "remove": nil, "exclude": nil, "rename": nil, "check": nil, "bind": nil, "uncertain": nil,
	"selectClient": nil, "selectTunnel": nil, "recordCredential": nil, "selectApp": nil, "recordPending": nil,
	"publishStop": nil, "verify": nil,
	"access": unchanged, "history": unchanged, "commands": unchanged, "policy": unchanged, "capture": unchanged,
	"drift": unchanged,
	// The key is replaced only behind a fence this answer really raised.
	"beginCredential": func(c *service.ChangeCommand) {
		c.Holds = func(next, before *document.Object) bool {
			return next.Flag("setup.connect.outcomeUnknown") &&
				next.Count("connectors.secureMcp.generation") == before.Count("connectors.secureMcp.generation")+1
		}
	},
	"completeCredential": settlement, "releaseCredential": settlement,
	"observeRuntime": shown, "prepareChallenge": shown,
	// Go admits only the exact challenge or attempt, so these writes prove what
	// became of the pending app check.
	"attach":       func(c *service.ChangeCommand) { shown(c); c.Proven = true },
	"clearPending": func(c *service.ChangeCommand) { c.Proven = true },
}

func unchanged(c *service.ChangeCommand)  { c.SkipUnchanged = true }
func settlement(c *service.ChangeCommand) { c.Settle = true }

// shown refuses the input where the settings cannot be shown.
func shown(c *service.ChangeCommand) { c.Require = func(*document.Object) bool { return true } }

// hasHost refuses a record of a host that is not saved.
func hasHost(held *document.Object) bool { return held.At("nativeHosts.codex") != nil }

// edits are the kinds the write makes itself, from the parsed input.
var edits = map[string]func(input *document.Object, asked Asked) (service.ChangeCommand, error){
	// The owner's word that the saved settings are what he wants.
	"keep": func(*document.Object, Asked) (service.ChangeCommand, error) {
		same := func(held *document.Object) (*document.Object, error) { return held, nil }
		return service.ChangeCommand{Rule: same, SkipUnchanged: true, Keep: true}, nil
	},
	"general": func(in *document.Object, _ Asked) (service.ChangeCommand, error) {
		return service.ChangeCommand{Edit: settings.General(in)}, nil
	},
	"visitStep": func(in *document.Object, _ Asked) (service.ChangeCommand, error) {
		return service.ChangeCommand{Edit: settings.Visit(in.Text("step"))}, nil
	},
	// The desktop states the sign-in it saw; the document says the rest.
	"journey": func(in *document.Object, asked Asked) (service.ChangeCommand, error) {
		var seen settings.SignIn
		if stated := in.At("signIn"); stated != nil {
			if err := onto(stated, &seen); err != nil {
				return service.ChangeCommand{}, err
			}
		}
		dismissed := in.Flag("dismissed")
		return service.ChangeCommand{Edit: settings.Journey(in.Text("currentStep"), dismissed), Finishing: dismissed,
			Proof: func(held *document.Object) bool { return settings.Complete(held, seen, asked.BuildID) }}, nil
	},
	"observeChatGpt": func(in *document.Object, asked Asked) (service.ChangeCommand, error) {
		var seen settings.Sighting
		if err := onto(in.At("observation"), &seen); err != nil {
			return service.ChangeCommand{}, err
		}
		return service.ChangeCommand{Edit: settings.Observe(seen, asked.Now, in.Flag("preserve"))}, nil
	},
	"codexHost": func(in *document.Object, asked Asked) (service.ChangeCommand, error) {
		var host settings.Host
		// The controls go to the publications and into no saved record.
		if err := onto(in.Without("taskSource").Without("taskControls"), &host); err != nil {
			return service.ChangeCommand{}, err
		}
		host.TaskSource = in.At("taskSource")
		return service.ChangeCommand{Rule: settings.RecordHost(host, asked.Now), Saved: host.Replaces, Host: true}, nil
	},
	"codexHostFailure": func(in *document.Object, _ Asked) (service.ChangeCommand, error) {
		failed := settings.HostFailed(in.Text("failure"), in.Text("version"))
		return service.ChangeCommand{Rule: settings.OfSavedHost(in.Text("selectedPath"), in.Text("canonicalPath"), failed),
			SkipUnchanged: true, Host: true}, nil
	},
	"clearCodexHost": func(*document.Object, Asked) (service.ChangeCommand, error) {
		return service.ChangeCommand{Edit: settings.ClearHost, Host: true}, nil
	},
	"codexLive": func(in *document.Object, asked Asked) (service.ChangeCommand, error) {
		var live settings.Live
		if err := onto(in, &live); err != nil {
			return service.ChangeCommand{}, err
		}
		return service.ChangeCommand{Edit: settings.RecordLive(live, asked.Now), Require: live.Names}, nil
	},
	"codexAgent": func(in *document.Object, asked Asked) (service.ChangeCommand, error) {
		return service.ChangeCommand{Edit: settings.RecordAgent(in, asked.Now),
			Require: func(held *document.Object) bool { return settings.Lineage(held, in) }}, nil
	},
	"codexAgentFailure": func(in *document.Object, _ Asked) (service.ChangeCommand, error) {
		return service.ChangeCommand{Edit: settings.AgentFailed(in.Text("failure")), Require: hasHost}, nil
	},
	"codexLiveFailure": func(in *document.Object, _ Asked) (service.ChangeCommand, error) {
		return service.ChangeCommand{Edit: settings.LiveFailed(in.Text("failure")), Require: hasHost}, nil
	},
	"clearCodexRoute": func(*document.Object, Asked) (service.ChangeCommand, error) {
		return service.ChangeCommand{Edit: settings.ClearRoute}, nil
	},
}

// onto maps a parsed object onto a domain value of the same member names.
func onto(object *document.Object, into any) error {
	if object == nil || json.Unmarshal(document.Compact(object), into) != nil {
		return errInput
	}
	return nil
}

// Command reads one change. Its error is an input that is not the closed
// shape: nothing was asked of the owner.
func Command(asked Asked) (Run, error) {
	option, isRule := ruled[asked.Kind]
	edit := edits[asked.Kind]
	if !isRule && edit == nil && asked.Kind != routeKind {
		return nil, errInput
	}
	value, err := document.Decode(asked.Input)
	if err != nil {
		return nil, errInput
	}
	input, err := document.Input(asked.Kind, value)
	if err != nil {
		return nil, errInput
	}
	if asked.Kind == routeKind {
		return func(ctx context.Context, owner Writes) (service.Outcome, error) {
			result, err := owner.Route(ctx, service.RouteCommand{Route: input, Revision: asked.Revision, Now: asked.Now})
			if err != nil {
				return service.Outcome{}, err
			}
			return result.Outcome, nil
		}, nil
	}
	var command service.ChangeCommand
	if isRule {
		raw, err := json.Marshal(change{Kind: asked.Kind, Now: asked.Now, Input: document.Compact(input)})
		if err != nil {
			return nil, errInput
		}
		if command.Rule, err = Change(raw); err != nil {
			return nil, err
		}
		if option != nil {
			option(&command)
		}
	} else if command, err = edit(input, asked); err != nil {
		return nil, err
	}
	command.Revision = asked.Revision
	return func(ctx context.Context, owner Writes) (service.Outcome, error) {
		result, err := owner.Change(ctx, command)
		if err != nil {
			return service.Outcome{}, err
		}
		return result.Outcome, nil
	}, nil
}

// decided takes one change off its owner: it is compared and never written.
type decided struct{ change settings.Change }

func (d *decided) Change(_ context.Context, command service.ChangeCommand) (*service.ChangeResult, error) {
	if d.change = command.Rule; d.change == nil {
		d.change = command.Edit
	}
	return &service.ChangeResult{}, nil
}

func (d *decided) Route(_ context.Context, command service.RouteCommand) (*service.RouteResult, error) {
	d.change = service.Routed(command.Route)
	return &service.RouteResult{}, nil
}

// Decided is what a change makes of a document, without the revision it was
// asked over.
func Decided(asked Asked) (settings.Change, error) {
	run, err := Command(asked)
	if err != nil {
		return nil, err
	}
	taken := &decided{}
	if _, err := run(context.Background(), taken); err != nil {
		return nil, err
	}
	return taken.change, nil
}
