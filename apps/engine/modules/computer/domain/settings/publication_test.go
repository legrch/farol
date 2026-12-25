package settings

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func setting(path string, value any) Change {
	return func(d *document.Object) (*document.Object, error) { return d.With(path, value), nil }
}

func TestPublicationRevisesOnlyWhatAnInvalidationMoved(t *testing.T) {
	d := rich(t)
	same, err := Publication(d, setting("general.openAtLaunch", "home"), Write{})
	if err != nil || same.Count("revision") != 10 {
		t.Fatal(err, same.Count("revision"))
	}
	// The change keeps the revision, so the withdrawal it causes states one.
	moved, err := Publication(d, setting("nativeHosts.codex.liveVerification", nil), Write{})
	if err != nil || moved.Count("revision") != 11 || moved.Get("nativeHosts.codex.agentVerification") != nil {
		t.Fatal(err, moved.Count("revision"))
	}
	// A change that revised is not revised again.
	once, err := Publication(d, func(d *document.Object) (*document.Object, error) {
		return d.With("revision", uint64(11)).With("nativeHosts.codex.liveVerification", nil), nil
	}, Write{})
	if err != nil || once.Count("revision") != 11 {
		t.Fatal(err, once.Count("revision"))
	}
}

func TestPublicationKeepsAWithdrawnTaskSourceUnlessTheHostWasChecked(t *testing.T) {
	d := rich(t)
	held, err := Publication(d, setting("general.openAtLaunch", "home"), Write{Floor: 3})
	if err != nil || held.Get("nativeHosts.codex.taskSource") != nil || held.Count("nativeHosts.generation") != 3 {
		t.Fatal(err)
	}
	fresh, err := Publication(d, setting("general.openAtLaunch", "home"), Write{Floor: 3, Fresh: true})
	if err != nil || fresh.Get("nativeHosts.codex.taskSource") == nil {
		t.Fatal(err)
	}
}

func TestPublicationRefusesWhatWouldLoseAnUnknownOutcome(t *testing.T) {
	d := rich(t)
	// An unknown runtime has no live proofs beside it.
	unknown := d.With("connectors.secureMcp.runtime.state", "outcome_unknown").With("setup.connect.outcomeUnknown", true).
		With("connectors.secureMcp.challenge", nil).With("connectors.secureMcp.attachment", nil)
	pending := d.With("connectors.secureMcp.appVerificationPending", true).With("setup.connect.outcomeUnknown", true)
	for name, row := range map[string]struct {
		before *document.Object
		change Change
		write  Write
		want   error
	}{
		"runtime dropped":  {unknown, setting("connectors.secureMcp.runtime", nil), Write{}, ConnectorUnknown},
		"flag cleared":     {unknown, setting("setup.connect.outcomeUnknown", false), Write{Proven: true}, ConnectorUnknown},
		"made stale":       {unknown, setting("computer.generation", uint64(5)), Write{}, ConnectorUnknown},
		"send cleared":     {pending, setting("setup.connect.outcomeUnknown", false), Write{}, ConnectorUnknown},
		"send proven":      {pending, setting("setup.connect.outcomeUnknown", false), Write{Proven: true}, nil},
		"pending kept":     {pending, setting("connectors.secureMcp.runtime", nil), Write{}, nil},
		"unrelated":        {unknown, setting("general.openAtLaunch", "computer"), Write{}, nil},
		"not a document":   {d, setting("computer.name", ""), Write{}, InputInvalid},
		"the rule refused": {d, func(*document.Object) (*document.Object, error) { return nil, FolderMissing }, Write{}, InputInvalid},
	} {
		if _, err := Publication(row.before, row.change, row.write); !errors.Is(err, row.want) {
			t.Error(name, err)
		}
	}
}

// A new file mark moves the generation; the runtime is carried before the stale
// records are withdrawn, so an unknown outcome stays where it was.
func TestPublicationCarriesBeforeItWithdraws(t *testing.T) {
	d := rich(t)
	unknown := d.With("connectors.secureMcp.runtime.state", "outcome_unknown").With("setup.connect.outcomeUnknown", true)
	for _, before := range []*document.Object{d, unknown} {
		next, err := Publication(before, func(d *document.Object) (*document.Object, error) {
			return d.With("computer.generation", uint64(5)).With("setup.computer.outcomeUnknown", true), nil
		}, Write{})
		if err != nil || next.Count("connectors.secureMcp.runtime.computerGeneration") != 5 ||
			next.Get("connectors.secureMcp.attachment") != nil {
			t.Fatal(err)
		}
	}
}

func TestUncertain(t *testing.T) {
	d := rich(t)
	unknown := d.With("setup.connect.outcomeUnknown", true)
	if Uncertain(d) || !Uncertain(unknown) || Uncertain(unknown.With("connectors.secureMcp.appVerificationPending", true)) ||
		!Uncertain(d.With("connectors.secureMcp.runtime.state", "outcome_unknown")) {
		t.Fatal("uncertainty")
	}
}

// The settling proof admits one write: the stop of an unknown runtime, with the
// flag left to a pending app check alone.
func TestPublicationSettlesOnlyTheStopOfAnUnknownRuntime(t *testing.T) {
	d := rich(t)
	unknown := d.With("connectors.secureMcp.runtime.state", "outcome_unknown").With("setup.connect.outcomeUnknown", true).
		With("connectors.secureMcp.challenge", nil).With("connectors.secureMcp.attachment", nil)
	pending := unknown.With("connectors.secureMcp.appVerificationPending", true)
	stopped := func(flag bool, more ...func(*document.Object) *document.Object) Change {
		return func(d *document.Object) (*document.Object, error) {
			next := d.With("connectors.secureMcp.runtime", nil).With("setup.connect.outcomeUnknown", flag)
			for _, edit := range more {
				next = edit(next)
			}
			return next, nil
		}
	}
	answered := func(d *document.Object) *document.Object {
		return d.With("connectors.secureMcp.appVerificationPending", false)
	}
	for name, row := range map[string]struct {
		before *document.Object
		change Change
		want   error
	}{
		"the stop":                 {unknown, stopped(false), nil},
		"beside a pending check":   {pending, stopped(true), nil},
		"a pending check's flag":   {pending, stopped(false), ConnectorUnknown},
		"the pending check itself": {pending, stopped(false, answered), ConnectorUnknown},
		"the flag kept by nothing": {unknown, stopped(true), ConnectorUnknown},
		"the flag alone":           {unknown, setting("setup.connect.outcomeUnknown", false), ConnectorUnknown},
		"a runtime put in place":   {unknown, setting("connectors.secureMcp.runtime.state", "ready"), ConnectorUnknown},
		"no unknown runtime": {d.With("setup.connect.outcomeUnknown", true), setting("setup.connect.outcomeUnknown", false),
			ConnectorUnknown},
	} {
		next, err := Publication(row.before, row.change, Write{Settling: true})
		if !errors.Is(err, row.want) {
			t.Error(name, err)
		}
		if err == nil && (Unsettled(next) || Uncertain(next)) {
			t.Error(name, "still unknown")
		}
		// No other proof admits any write over an unknown runtime.
		if _, err := Publication(row.before, row.change, Write{Proven: true}); Unsettled(row.before) && !errors.Is(err, ConnectorUnknown) {
			t.Error(name, "admitted without the settling proof", err)
		}
	}
}

// Taking access away is not held by an outcome nobody knows: the same uncertain
// record moves to the new generation. Giving access stays refused over it.
func TestPublicationKeepsAnUnknownOutcomeWhereAccessIsTakenAway(t *testing.T) {
	d := rich(t).With("connectors.secureMcp.challenge", nil).With("connectors.secureMcp.attachment", nil)
	runtime := d.With("connectors.secureMcp.runtime.state", "outcome_unknown").With("setup.connect.outcomeUnknown", true)
	// A lost answer of a connector write over a connector that reads ready.
	sent := d.With("setup.connect.outcomeUnknown", true)
	for name, before := range map[string]*document.Object{"an unknown runtime": runtime, "a connector write": sent} {
		for reduction, rule := range map[string]func(State) (Delta, error){
			"a removal":   func(s State) (Delta, error) { return Remove(s, docFolder) },
			"read only":   func(s State) (Delta, error) { return SetAccess(s, docFolder, authority.ReadAccess) },
			"no commands": func(s State) (Delta, error) { return SetCommands(s, authority.NoCommands) },
		} {
			got, err := Publication(before, Ruled(rule), Write{})
			if err != nil {
				t.Fatal(name, reduction, err)
			}
			if got.Count("computer.generation") != 5 || got.Flag("setup.connect.outcomeUnknown") != true ||
				got.Text("connectors.secureMcp.runtime.state") != before.Text("connectors.secureMcp.runtime.state") ||
				got.Count("connectors.secureMcp.runtime.computerGeneration") != 5 ||
				got.Count("connectors.secureMcp.generation") != 3 {
				t.Error(name, reduction, string(document.Compact(got.At("connectors.secureMcp"))))
			}
		}
		narrow := before.With("computer.commands", "none")
		if _, err := Publication(narrow, Ruled(func(s State) (Delta, error) {
			return SetCommands(s, authority.WorkspaceCommands)
		}), Write{}); !errors.Is(err, ConnectorUnknown) {
			t.Error(name, "commands given", err)
		}
		if _, err := Publication(before, Ruled(func(s State) (Delta, error) {
			return SetPolicy(s, authority.LegacyProtectedFiles)
		}), Write{}); !errors.Is(err, ConnectorUnknown) {
			t.Error(name, "another file policy", err)
		}
	}
}

// Access taken away while no stop is confirmed leaves a connector that read as
// ready on record, as of unknown outcome, until a confirmed Stop settles it.
func TestPublicationKeepsAConnectorNothingStopped(t *testing.T) {
	ready := rich(t)
	remove := Ruled(func(s State) (Delta, error) { return Remove(s, docFolder) })
	for name, before := range map[string]*document.Object{
		"ready":                 ready,
		"with an app check due": ready.With("connectors.secureMcp.appVerificationPending", true).With("setup.connect.outcomeUnknown", true),
	} {
		got, err := Publication(before, remove, Write{Unstopped: true})
		if err != nil || got.Text("connectors.secureMcp.runtime.state") != "outcome_unknown" ||
			got.Count("connectors.secureMcp.runtime.computerGeneration") != got.Count("computer.generation") ||
			got.Count("connectors.secureMcp.generation") != before.Count("connectors.secureMcp.generation") ||
			got.Get("connectors.secureMcp.attachment") != nil || !got.Flag("setup.connect.outcomeUnknown") {
			t.Fatal(name, err, string(document.Compact(got.At("connectors.secureMcp"))))
		}
		settled, err := Publication(got, Recorded(connector.Settle), Write{Settling: true})
		if err != nil || settled.Get("connectors.secureMcp.runtime") != nil ||
			settled.Flag("setup.connect.outcomeUnknown") != before.Flag("connectors.secureMcp.appVerificationPending") {
			t.Fatal(name, "settled", err)
		}
	}
	// A confirmed stop leaves nothing to keep, and no other change is unstopped.
	stopped, err := Publication(ready, remove, Write{})
	if err != nil || stopped.Get("connectors.secureMcp.runtime") != nil {
		t.Fatal("stopped", err)
	}
	renamed, err := Publication(ready, Ruled(func(s State) (Delta, error) {
		return SetPolicy(s, authority.LegacyProtectedFiles)
	}), Write{Unstopped: true})
	if err != nil || renamed.Get("connectors.secureMcp.runtime") != nil {
		t.Fatal("another change", err)
	}
}

func TestAnUnfinishedStepIsNotOneOfTheConnector(t *testing.T) {
	d := rich(t)
	for path, value := range map[string]any{
		"computer.pendingEdit":          document.New(),
		"setup.computer.outcomeUnknown": true,
		"setup.chatgpt.outcomeUnknown":  true,
	} {
		if !Unfinished(d.With(path, value)) {
			t.Error(path)
		}
	}
	for path, value := range map[string]any{
		"setup.connect.outcomeUnknown":                true,
		"connectors.secureMcp.runtime.state":          "outcome_unknown",
		"connectors.secureMcp.appVerificationPending": true,
		"computer.pendingEdit":                        nil,
	} {
		if Unfinished(d.With(path, value)) {
			t.Error(path)
		}
	}
}
