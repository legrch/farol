package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// One change of the document as somebody asks for it: a kind of a closed set, the
// values that were measured, the clock and, where the change was decided over one
// revision, that revision. The input is read here, with the limits and the refusal
// of the desktop's former schema, before the document is looked at.

// errInput is an input that is no change. Nothing was asked for it.
var errInput = errors.New("SETTINGS_POLICY_REQUEST_INVALID")

// Asked is one change as it is asked for.
type Asked struct {
	Kind, Now string
	Revision  *uint64
	Input     []byte
}

// ruled are the kinds a domain rule decides, with what each asks of the write.
var ruled = map[string]func(*ChangeCommand){
	"add": nil, "remove": nil, "exclude": nil, "rename": nil, "check": nil, "bind": nil, "uncertain": nil,
	"selectClient": nil, "selectTunnel": nil, "recordCredential": nil, "selectApp": nil, "recordPending": nil,
	"publishStop": nil, "verify": nil,
	"access": unchanged, "history": unchanged, "commands": unchanged, "policy": unchanged, "capture": unchanged,
	"drift": unchanged,
	// The key is replaced only behind a fence this answer really raised.
	"beginCredential": func(c *ChangeCommand) {
		c.Holds = func(next, before *document.Object) bool {
			return next.Flag("setup.connect.outcomeUnknown") &&
				next.Count("connectors.secureMcp.generation") == before.Count("connectors.secureMcp.generation")+1
		}
	},
	"completeCredential": settlement, "releaseCredential": settlement,
	"observeRuntime": shown, "prepareChallenge": shown,
	// Go admits only the exact challenge or attempt, so these writes prove what
	// became of the pending app check.
	"attach":       func(c *ChangeCommand) { shown(c); c.Proven = true },
	"clearPending": func(c *ChangeCommand) { c.Proven = true },
}

func unchanged(c *ChangeCommand)  { c.SkipUnchanged = true }
func settlement(c *ChangeCommand) { c.Settle = true }

// shown refuses the input where the settings cannot be shown.
func shown(c *ChangeCommand) { c.Require = func(*document.Object) bool { return true } }

// edits are the kinds the write makes itself, from the parsed input.
var edits = map[string]func(input *document.Object, asked Asked, buildID string) (ChangeCommand, error){
	// The owner's word that the saved settings are what he wants.
	"keep": func(*document.Object, Asked, string) (ChangeCommand, error) {
		same := func(held *document.Object) (*document.Object, error) { return held, nil }
		return ChangeCommand{Rule: same, SkipUnchanged: true, Keep: true}, nil
	},
	"general": func(in *document.Object, _ Asked, _ string) (ChangeCommand, error) {
		return ChangeCommand{Edit: settings.General(in)}, nil
	},
	"visitStep": func(in *document.Object, _ Asked, _ string) (ChangeCommand, error) {
		return ChangeCommand{Edit: settings.Visit(in.Text("step"))}, nil
	},
	// The desktop states the sign-in it saw; the document says the rest.
	"journey": func(in *document.Object, _ Asked, buildID string) (ChangeCommand, error) {
		seen, err := settings.SignInOf(in.At("signIn"))
		if err != nil {
			return ChangeCommand{}, err
		}
		dismissed := in.Flag("dismissed")
		return ChangeCommand{Edit: settings.Journey(in.Text("currentStep"), dismissed), Finishing: dismissed,
			Proof: func(held *document.Object) bool { return settings.Complete(held, seen, buildID) }}, nil
	},
	"observeChatGpt": func(in *document.Object, asked Asked, _ string) (ChangeCommand, error) {
		seen, err := settings.SightingOf(in.At("observation"))
		if err != nil {
			return ChangeCommand{}, err
		}
		return ChangeCommand{Edit: settings.Observe(seen, asked.Now, in.Flag("preserve"))}, nil
	},
	"codexHost": func(in *document.Object, asked Asked, _ string) (ChangeCommand, error) {
		host, err := settings.HostOf(in)
		if err != nil {
			return ChangeCommand{}, err
		}
		return ChangeCommand{Rule: settings.RecordHost(host, asked.Now), Saved: host.Replaces, Host: true}, nil
	},
	"codexHostFailure": func(in *document.Object, _ Asked, _ string) (ChangeCommand, error) {
		failed := settings.HostFailed(in.Text("failure"), in.Text("version"))
		return ChangeCommand{Rule: settings.OfSavedHost(in.Text("selectedPath"), in.Text("canonicalPath"), failed),
			SkipUnchanged: true, Host: true}, nil
	},
	"clearCodexHost": func(*document.Object, Asked, string) (ChangeCommand, error) {
		return ChangeCommand{Edit: settings.ClearHost, Host: true}, nil
	},
	"clearCodexRoute": func(*document.Object, Asked, string) (ChangeCommand, error) {
		return ChangeCommand{Edit: settings.ClearRoute, Supersedes: true}, nil
	},
}

// input reads the raw text of an input, which enters here alone. Text that nobody
// could carry on as it is, a path for one, is no input.
func (asked Asked) input() (*document.Object, error) {
	value, err := document.Decode(asked.Input)
	if err != nil {
		return nil, err
	}
	input, err := document.Input(asked.Kind, value)
	if err != nil || document.Halved(document.Compact(input)) {
		return nil, errInput
	}
	return input, nil
}

// Command reads one change. buildID is the running build, over which a first
// Finish is judged and which no request names. The error is an input that is not
// the closed shape: there is nothing to ask for.
func (asked Asked) Command(buildID string) (ChangeCommand, error) {
	option, isRule := ruled[asked.Kind]
	edit := edits[asked.Kind]
	if !isRule && edit == nil {
		return ChangeCommand{}, errInput
	}
	input, err := asked.input()
	if err != nil {
		return ChangeCommand{}, errInput
	}
	var command ChangeCommand
	if isRule {
		if command.Rule, err = policy.Change(asked.Kind, asked.Now, input); err != nil {
			return ChangeCommand{}, errInput
		}
		if option != nil {
			option(&command)
		}
	} else if command, err = edit(input, asked, buildID); err != nil {
		return ChangeCommand{}, errInput
	}
	command.Revision = asked.Revision
	return command, nil
}

// Decided is what a change makes of a document, without the revision it was
// asked over.
func (asked Asked) Decided() (settings.Change, error) {
	command, err := asked.Command("")
	if err != nil {
		return nil, err
	}
	return command.change(), nil
}

// recordable are the changes the desktop may ask for by itself: what it measured
// and what the owner prefers. Any other kind is refused, a new one too: a change
// of the authority belongs to its owner, and the records of the key, the connector
// and the edits to theirs. The two kinds of a checked host have both ways.
var recordable = map[string]bool{
	"general": true, "visitStep": true, "journey": true, "observeChatGpt": true, "capture": true,
	"selectClient": true, "selectApp": true,
	"codexHost": true, "codexHostFailure": true,
}

// RecordCommand is one change the desktop asks for by itself.
type RecordCommand struct{ Asked }

// RecordResult is its answer.
type RecordResult struct{ Outcome }

// Record makes one change of the desktop's own, with what it says of the host. A
// kind that is another owner's, or an input that is no change, is refused before
// anything is asked, and so is any while an update holds the authority.
func (s *Service) Record(ctx context.Context, command RecordCommand) (*RecordResult, error) {
	change, err := command.Asked.Command(s.deps.BuildID)
	if err != nil || !recordable[command.Kind] {
		return &RecordResult{s.refused(codeInvalid)}, nil
	}
	if s.deps.Work != nil {
		leave, begun := s.deps.Work()
		if !begun {
			return &RecordResult{s.refused(codeAuthority)}, nil
		}
		defer leave()
	}
	change.Beside = s.stated(command.Asked)
	result, err := s.Change(ctx, change)
	if err != nil {
		return nil, err
	}
	return &RecordResult{result.Outcome}, nil
}
