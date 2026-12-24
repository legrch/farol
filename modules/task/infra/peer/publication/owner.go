package publication

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/task/app/ports/capability"
	"github.com/legrch/farol/modules/task/domain/task"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
)

const (
	// stopWindow is the life of a selection that only stops, renewed while less
	// than stopMargin of it is left.
	stopWindow = 12 * time.Hour
	stopMargin = time.Hour
)

// Owners is the owner's way to Codex: the live publication under both rights,
// which the owner of the tasks needs no switch for, and once its route for the
// binding expired or was withdrawn, a selection that can only stop.
type Owners struct {
	Grants Grants
	// Measured is what the desktop proved of the Codex it runs now: the digest
	// of the file and the witness of its interrupt. Without one, nil or false,
	// the proof of the remembered read stands.
	Measured func() (executableSHA256 string, interrupt codexclient.InterruptSchemaWitness, held bool)
}

var _ capability.HandoffOwners = Owners{}

// Owner has a grant only for the binding asked. One that names no interrupt
// gives way to the selection that only stops, where that has its proof.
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
// interrupt for its file and schema. It asks no publication and opens no scratch:
// it works in the one of that read.
func (o Owners) stopOnly(ctx context.Context, binding task.Binding) *capability.HandoffGrant {
	if ctx == nil || ctx.Err() != nil || o.Grants.Verifier == nil || o.Grants.Now == nil {
		return nil
	}
	read := func(context.Context) (codexclient.AuthoritySnapshot, error) { return o.cut(binding) }
	selected, err := o.cut(binding)
	if err != nil {
		return nil
	}
	selection, construct := codexclient.ProfileCurrent(codexclient.SelectionAuthorityOptions{Selected: selected, ReadCurrent: read, Verifier: o.Grants.Verifier, Now: o.Grants.Now})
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

// cut is the remembered read cut down to a stop: the binding asked, the same
// file, socket and scratch, a window of its own, and no proof but the
// interrupt's. The authority refuses it when the witness does not cover the
// schema, and its verifier measures the file at every use.
func (o Owners) cut(binding task.Binding) (codexclient.AuthoritySnapshot, error) {
	var none codexclient.AuthoritySnapshot
	read, from, ok := o.Grants.Retained.of(binding, o.Grants.Now())
	if !ok {
		return none, task.ErrUnavailable
	}
	proof := read.Interrupt.Witness
	if o.Measured != nil {
		if file, measured, held := o.Measured(); held {
			if file != read.Selection.ExecutableSHA256 {
				return none, task.ErrUnavailable
			}
			proof = measured
		}
	}
	read.Selection.Binding = binding
	read.Selection.GrantedAt, read.Selection.ExpiresAt, read.Selection.StopOnly = from, from.Add(stopWindow), true
	read.Followup, read.Message = codexclient.FollowupQualification{}, codexclient.MessageQualification{}
	read.Interrupt = codexclient.InterruptQualification{Selection: read.Selection, Witness: proof}
	return read, nil
}
