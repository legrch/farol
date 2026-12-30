// Package request validates settings changes before the writer reads the document.
package request

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Command reads one change. buildID is the running build, over which a first
// Finish is judged and which no request names. The error is an input that is not
// the closed shape: there is nothing to ask for.
func (asked Asked) Command(buildID string) (Change, error) {
	option, isRule := ruled[asked.Kind]
	edit := edits[asked.Kind]
	if !isRule && edit == nil {
		return Change{}, ErrInput
	}
	input, err := asked.input()
	if err != nil {
		return Change{}, ErrInput
	}
	var command Change
	if isRule {
		if command.Rule, err = policy.Change(asked.Kind, asked.Now, input); err != nil {
			return Change{}, ErrInput
		}
		if option != nil {
			option(&command)
		}
	} else if command, err = edit(input, asked, buildID); err != nil {
		return Change{}, ErrInput
	}
	command.Revision = asked.Revision
	return command, nil
}

// Recordable reports a change the desktop may ask for by itself: what it measured
// and what the owner prefers. Any other kind is refused, a new one too: a change
// of the authority belongs to its owner, and the records of the key, the connector
// and the edits to theirs.
func (asked Asked) Recordable() bool {
	switch asked.Kind {
	case "general", "visitStep", "journey", "observeChatGpt", "selectClient", "selectApp":
		return true
	}
	return false
}

// Change describes a validated rule or edit and its write conditions.
type Change struct {
	// Revision, when set, is the revision the change was decided over.
	Revision *uint64
	// Rule is a change a domain rule decides over the current document. Its
	// refusal is answered as its own code.
	Rule settings.Change
	// Edit is a change the write makes; one it cannot make is invalid input.
	Edit settings.Change
	// Require is what the document must still hold for the measured values.
	Require func(*document.Object) bool
	// SkipUnchanged writes nothing for a rule that changes nothing. Otherwise
	// the document is written as it is, so that the invalidations still run.
	SkipUnchanged bool
	// Supersedes: the saved document gets a new revision also where the change
	// changes nothing, so that nothing decided before it can be saved after it.
	Supersedes bool
	// Holds is what a ruled document must hold to be this change's answer.
	Holds func(next, before *document.Object) bool
	// Proven says the rule proved what became of a pending app check.
	Proven bool
	// Settle is a credential settlement: written only over the durable document
	// it was decided over.
	Settle bool
	// Host is a trusted check of the Codex host.
	Host bool
	// Finishing moves setup to finished, which the first time needs Proof.
	Finishing bool
	Proof     func(*document.Object) bool
	// Keep is the owner's word that the saved settings are what he wants: it ends
	// every hold, once it is saved. No other change does.
	Keep bool
}

// ErrInput is an input that is no change. Nothing was asked for it.
var ErrInput = errors.New("SETTINGS_POLICY_REQUEST_INVALID")

// Asked carries the measured values, caller's time and optional revision.
// Command checks the closed input shape before reading a document.
type Asked struct {
	Kind, Now string
	Revision  *uint64
	Input     []byte
}

// ruled are the kinds a domain rule decides, with what each asks of the write.
var ruled = map[string]func(*Change){
	"add": nil, "remove": nil, "exclude": nil, "rename": nil, "check": nil, "bind": nil, "uncertain": nil,
	"selectClient": nil, "selectTunnel": nil, "recordCredential": nil, "selectApp": nil,
	"publishStop": nil, "verify": nil,
	"access": unchanged, "history": unchanged, "commands": unchanged, "policy": unchanged,
	"drift": unchanged,
	// The key is replaced only behind a fence this answer really raised.
	"beginCredential": func(c *Change) {
		c.Holds = func(next, before *document.Object) bool {
			return next.Flag("setup.connect.outcomeUnknown") &&
				next.Count("connectors.secureMcp.generation") == before.Count("connectors.secureMcp.generation")+1
		}
	},
	"completeCredential": settlement, "releaseCredential": settlement,
	"observeRuntime": shown,
}

func unchanged(c *Change) { c.SkipUnchanged = true }

func settlement(c *Change) { c.Settle = true }

// shown refuses the input where the settings cannot be shown.
func shown(c *Change) { c.Require = func(*document.Object) bool { return true } }

// edits are the kinds the write makes itself, from the parsed input.
var edits = map[string]func(input *document.Object, asked Asked, buildID string) (Change, error){
	// The owner's word that the saved settings are what he wants.
	"keep": func(*document.Object, Asked, string) (Change, error) {
		same := func(held *document.Object) (*document.Object, error) { return held, nil }
		return Change{Rule: same, SkipUnchanged: true, Keep: true}, nil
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
		return Change{Edit: settings.Journey(in.Text("currentStep"), dismissed), Finishing: dismissed,
			Proof: func(held *document.Object) bool { return settings.Complete(held, seen, buildID) }}, nil
	},
	"observeChatGpt": func(in *document.Object, asked Asked, _ string) (Change, error) {
		seen, err := settings.SightingOf(in.At("observation"))
		if err != nil {
			return Change{}, err
		}
		return Change{Edit: settings.Observe(seen, asked.Now, in.Flag("preserve"))}, nil
	},
	"clearCodexHost": func(*document.Object, Asked, string) (Change, error) {
		return Change{Edit: settings.ClearHost, Host: true}, nil
	},
	"clearCodexRoute": func(*document.Object, Asked, string) (Change, error) {
		return Change{Edit: settings.ClearRoute, Supersedes: true}, nil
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
		return nil, ErrInput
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

// Kinds lists the settings changes a caller may ask for, before admission.
func Kinds() []string {
	kinds := make([]string, 0, len(ruled)+len(edits))
	for kind := range ruled {
		kinds = append(kinds, kind)
	}
	for kind := range edits {
		if _, ok := ruled[kind]; !ok {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}
