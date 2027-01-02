// Package request validates settings changes before the writer reads the document.
package request

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/sighting"
)

// Command reads one change. buildID is the running build, over which a first
// Finish is judged and which no request names. The error is an input that is not
// the closed shape: there is nothing to ask for.
func (asked Asked) Command(buildID string) (Change, error) {
	option, isRule := ruled[asked.Kind]
	edit := edits[asked.Kind]
	if !isRule && edit == nil {
		return Change{}, domain.ErrPolicyInput
	}
	input, err := asked.input()
	if err != nil {
		return Change{}, domain.ErrPolicyInput
	}
	var command Change
	if isRule {
		if command.Rule, err = Decide(asked.Kind, asked.Now, input); err != nil {
			return Change{}, domain.ErrPolicyInput
		}
		if option != nil {
			option(&command)
		}
	} else if command, err = edit(input, asked, buildID); err != nil {
		return Change{}, domain.ErrPolicyInput
	}
	command.Kind, command.Revision = asked.Kind, asked.Revision
	return command, nil
}

// Asked carries the measured values, caller's time and optional revision.
// Command checks the closed input shape before reading a document.
type Asked struct {
	Kind     string
	Now      string
	Revision *uint64
	Input    []byte
}

// ruled are the kinds a domain rule decides, with what each asks of the write.
var ruled = map[string]func(*Change){
	"add":                nil,
	"remove":             nil,
	"exclude":            nil,
	"rename":             nil,
	"check":              nil,
	"bind":               nil,
	"uncertain":          nil,
	"selectClient":       nil,
	"selectTunnel":       nil,
	"recordCredential":   nil,
	"selectApp":          nil,
	"publishStop":        nil,
	"verify":             nil,
	"claude":             unchanged,
	"access":             unchanged,
	"history":            unchanged,
	"commands":           unchanged,
	"policy":             unchanged,
	"drift":              unchanged,
	"beginCredential":    fenced,
	"completeCredential": settlement,
	"releaseCredential":  settlement,
	"observeRuntime":     shown,
}

func unchanged(c *Change) {
	c.SkipUnchanged = true
}

// The key is replaced only behind a fence this answer really raised.
func fenced(c *Change) {
	c.Holds = func(next, before *document.Object) bool {
		return next.Flag("setup.connect.outcomeUnknown") &&
			next.Count("connectors.secureMcp.generation") == before.Count("connectors.secureMcp.generation")+1
	}
}

func settlement(c *Change) {
	c.Settle = true
}

// shown refuses the input where the settings cannot be shown.
func shown(c *Change) {
	c.Require = func(*document.Object) bool { return true }
}

// edits are the kinds the write makes itself, from the parsed input.
var edits = map[string]func(input *document.Object, asked Asked, buildID string) (Change, error){
	// The owner's word that the saved settings are what he wants.
	"keep": func(*document.Object, Asked, string) (Change, error) {
		same := func(held *document.Object) (*document.Object, error) { return held, nil }
		return Change{
			Rule:          same,
			SkipUnchanged: true,
			Keep:          true,
		}, nil
	},
	"general": func(in *document.Object, _ Asked, _ string) (Change, error) {
		return Change{Edit: settings.General(in)}, nil
	},
	"visitStep": func(in *document.Object, _ Asked, _ string) (Change, error) {
		return Change{Edit: settings.Visit(in.Text("step"))}, nil
	},
	// The desktop states the sign-in it saw; the document says the rest.
	"journey": func(in *document.Object, _ Asked, buildID string) (Change, error) {
		seen, err := settings.SignInOf(in.At("signIn"))
		if err != nil {
			return Change{}, err
		}
		dismissed := in.Flag("dismissed")
		return Change{
			Edit:      settings.Journey(in.Text("currentStep"), dismissed),
			Finishing: dismissed,
			Proof:     func(held *document.Object) bool { return settings.Complete(held, seen, buildID) },
		}, nil
	},
	"observeChatGpt": func(in *document.Object, asked Asked, _ string) (Change, error) {
		seen, err := sighting.Of(in.At("observation"))
		if err != nil {
			return Change{}, err
		}
		return Change{Edit: sighting.Observe(seen, asked.Now, in.Flag("preserve"))}, nil
	},
	"clearCodexHost": func(*document.Object, Asked, string) (Change, error) {
		return Change{
			Edit: settings.ClearHost,
			Host: true,
		}, nil
	},
	"clearCodexRoute": func(*document.Object, Asked, string) (Change, error) {
		return RouteForgotten(), nil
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
		return nil, domain.ErrPolicyInput
	}
	return input, nil
}

// Decided is what a change makes of a document, without the revision it was
// asked over.
func (asked Asked) Decided() (settings.Change, error) {
	command, err := asked.Command("")
	if err != nil {
		return nil, err
	}
	if command.Rule != nil {
		return command.Rule, nil
	}
	return command.Edit, nil
}
