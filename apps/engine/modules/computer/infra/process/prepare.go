package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Binding is exact provider correlation, not native permission/entitlement.
// Args/stdin remain in Command and all fields participate in its sealed digest.
type InvocationBinding struct{ RuntimeID, SessionID, ModelID, AdmissionID string }

// Preparer maps selected consumer input to a trusted root-owned runtime. It
// executes nothing. Only Spawn can invoke the required native Qualification.
type Preparer struct {
	runtimeID     string
	template      Command
	qualification Qualification
	clock         port.Clock
}

func NewPreparer(runtimeID string, template Command, qualification Qualification, clock port.Clock) (*Preparer, error) {
	if !bindingID(runtimeID) || qualification == nil || clock == nil || !validCommand(template) || len(template.Args) != 0 || len(template.Input) != 0 || template.Binding != nil {
		return nil, &processdomain.NativeFailure{}
	}
	return &Preparer{runtimeID: runtimeID, template: copyCommand(template), qualification: qualification, clock: clock}, nil
}
func (p *Preparer) Scope() client.Scope {
	return client.Scope{RuntimeID: p.runtimeID, WorkspaceID: p.template.WorkspaceID, Root: p.template.Root, Cwd: p.template.Cwd, RootIdentity: p.template.RootIdentity, Write: p.template.Write}
}
func (p *Preparer) Prepare(ctx context.Context, invocation processdomain.Invocation) (client.Selected, error) {
	if ctx == nil || ctx.Err() != nil || invocation.RuntimeID != p.runtimeID {
		return nil, &processdomain.NativeFailure{}
	}
	invocation = invocation.Clone()
	command := copyCommand(p.template)
	command.Args = append([]string(nil), invocation.Arguments...)
	command.Input = append([]byte(nil), invocation.Input...)
	command.Binding = &InvocationBinding{RuntimeID: invocation.RuntimeID, SessionID: invocation.SessionID, ModelID: invocation.ModelID, AdmissionID: invocation.AdmissionID}
	prepared, err := New(command, p.qualification, p.clock)
	if err != nil {
		return nil, err
	}
	return prepared, nil
}
func (p *Prepared) Invocation() processdomain.Invocation {
	if p.command.Binding == nil {
		return processdomain.Invocation{}
	}
	v := p.command.Binding
	return processdomain.Invocation{RuntimeID: v.RuntimeID, SessionID: v.SessionID, ModelID: v.ModelID, AdmissionID: v.AdmissionID, Arguments: append([]string(nil), p.command.Args...), Input: append([]byte(nil), p.command.Input...)}
}

var _ client.InvocationPreparer = (*Preparer)(nil)
var _ client.Selected = (*Prepared)(nil)

func bindingID(value string) bool {
	if len(value) < 1 || len(value) > 160 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == ':' || c == '-') {
			return false
		}
	}
	return true
}
