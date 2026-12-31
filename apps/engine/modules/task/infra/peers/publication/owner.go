package publication

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

const (
	// stopWindow is the life of a selection that only stops, renewed while less
	// than stopMargin of it is left.
	stopWindow = 12 * time.Hour
	stopMargin = time.Hour
)

// Owners is the owner's way to Codex: the live publication under both rights,
// which the owner of the tasks needs no switch for, and where no current route
// gives a grant that can stop, a selection that can only stop. That is so when
// none names the binding, or the one that does ran out, is refused or proves no
// interrupt. Only Stopping looks for Codex.
type Owners struct {
	Grants Grants
	// Measured is what the desktop proved of the Codex it runs now: the digest
	// of the file and the witness of its interrupt. Without one, nil or false,
	// the proof of the remembered read stands. It speaks of the Codex of the
	// settings, so it is asked of a read of the saved route alone.
	Measured func() (executableSHA256 string, interrupt codexclient.InterruptSchemaWitness, held bool)
	// Reach gives what finds the shared server for a task of which nothing that
	// can stop it is remembered. It may be made on its first use. Nil looks for
	// none.
	Reach func() (capability.AgentReach, error)
	// Home is the home of the Codex that Reach finds.
	Home string
}

var _ capability.HandoffOwners = Owners{}

// Owner has a grant only for the binding asked. A live one that names no
// interrupt gives way to the selection that only stops, where that has its proof.
func (o Owners) Owner(ctx context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	live := o.live(ctx, binding)
	if live != nil && live.Capabilities.Cancel {
		return live, nil
	}
	if stop := o.stopOnly(ctx, binding); stop != nil {
		return stop, nil
	}
	if live != nil {
		return live, nil
	}
	return nil, task.ErrUnavailable
}

// Stopping is the selection that only stops, also beside a current route: that
// one may not pass its verification while the turn runs on. Where the remembered
// read gives none, or one that is refused, the shared server is looked for, and
// what was found is remembered for the next ask.
func (o Owners) Stopping(ctx context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	// A remembered program may have been replaced since, as by an update: where
	// Codex can be looked for, what is remembered is checked before it is taken.
	if stop := o.stopOnly(ctx, binding); stop != nil && (o.Reach == nil || stop.Authority.Recheck(ctx, binding) == nil) {
		return stop, nil
	}
	if o.reach(ctx, binding) {
		if stop := o.stopOnly(ctx, binding); stop != nil {
			return stop, nil
		}
	}
	return nil, task.ErrUnavailable
}

// Reaches says that Stopping can look for Codex.
func (o Owners) Reaches() bool {
	return o.Reach != nil
}

// live is nil unless a current route names the binding.
func (o Owners) live(ctx context.Context, binding task.Binding) *capability.HandoffGrant {
	grants := o.Grants
	grants.See, grants.Control = true, true
	// Asked first: reading the grant makes the scratch folder, which a list or a
	// stop that has no way must not leave behind.
	if !grants.Publication.Names(ctx, grants.HostID, binding) {
		return nil
	}
	grant, err := grants.Current(ctx)
	if err != nil || !grant.Selection.Binding().Same(binding) || !grants.Now().Before(grant.ExpiresAt) {
		return nil
	}
	return grant
}

// stopOnly is nil without a remembered read of the binding and the proof of an
// interrupt for its file and schema. It asks no publication, looks for no Codex
// and opens no scratch: it works in the one of that read.
func (o Owners) stopOnly(ctx context.Context, binding task.Binding) *capability.HandoffGrant {
	if ctx == nil || ctx.Err() != nil || o.Grants.Verifier == nil || o.Grants.Now == nil {
		return nil
	}
	// The window is chosen here, once: what rechecks this grant must find the
	// same selection, whoever asks for another one meanwhile.
	from, ok := o.Grants.Retained.window(binding, o.Grants.Now())
	if !ok {
		return nil
	}
	read := func(context.Context) (codexclient.AuthoritySnapshot, error) { return o.cut(binding, from) }
	selected, err := o.cut(binding, from)
	if err != nil {
		return nil
	}
	selection, construct := codexclient.ProfileCurrent(codexclient.SelectionAuthorityOptions{Selected: selected, ReadCurrent: read, Verifier: o.Grants.Verifier(), Now: o.Grants.Now})
	authority, err := construct()
	if err != nil {
		return nil
	}
	return &capability.HandoffGrant{
		Origin: o.Grants.Publication.Origin(), Selection: selection, Authority: authority,
		Sandbox: selected.Selection.Sandbox, ApprovalPolicy: selected.Selection.ApprovalPolicy, ExpiresAt: selected.Selection.ExpiresAt,
		See: true, Control: true, Capabilities: task.Capabilities{Cancel: true},
	}
}

// cut is the remembered read cut down to a stop: the same binding, file, socket
// path and scratch, a window from the given time, and no proof but the
// interrupt's. The server of a saved route is measured now. An agent's read and a
// reached one keep theirs, for which their program was proven, and have no stop
// once another or none listens. A task stored under other numbers of a volume has
// none: Codex is written to only under the binding the task was started with. The
// authority refuses a witness that does not cover the schema, and its verifier
// measures the file at every use.
func (o Owners) cut(binding task.Binding, from time.Time) (codexclient.AuthoritySnapshot, error) {
	var none codexclient.AuthoritySnapshot
	read, made, ok := o.Grants.Retained.of(binding)
	if !ok || read.Selection.Binding != binding {
		return none, task.ErrUnavailable
	}
	proof := read.Interrupt.Witness
	if o.Measured != nil && made == saved {
		if file, measured, held := o.Measured(); held {
			if file != read.Selection.ExecutableSHA256 {
				return none, task.ErrUnavailable
			}
			proof = measured
		}
	}
	read.Selection.GrantedAt, read.Selection.ExpiresAt, read.Selection.StopOnly = from, from.Add(stopWindow), true
	switch now := codexclient.ServerOf(read.Selection.SocketPath); {
	case made == saved:
		// The turn is stopped at the server that listens now, not at the remembered one.
		read.Selection.Server = now
	case now != read.Selection.Server:
		return none, task.ErrUnavailable
	}
	// The two are left out here, not found missing: of a lost message or turn
	// this selection knows nothing, which is not that Codex has none.
	read.Followup, read.Message, read.Measured = codexclient.FollowupQualification{}, codexclient.MessageQualification{}, false
	read.Interrupt = codexclient.InterruptQualification{Selection: read.Selection, Witness: proof}
	return read, nil
}
