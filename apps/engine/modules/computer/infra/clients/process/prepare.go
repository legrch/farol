package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Binding is exact provider correlation, not native permission/entitlement.
// Args/stdin remain in Command and all fields participate in its sealed digest.
type InvocationBinding struct {
	RuntimeID   string
	SessionID   string
	ModelID     string
	AdmissionID string
}

// Preparer maps selected consumer input to a trusted root-owned runtime. It
// executes nothing. Only Spawn can invoke the required native Qualification.
type Preparer struct {
	runtimeID     string
	template      Command
	qualification Qualification
	clock         clock.Clock
}

func NewPreparer(runtimeID string, template Command, qualification Qualification, now clock.Clock) (*Preparer, error) {
	if !bindingID(runtimeID) || qualification == nil || now == nil || !validCommand(template) || len(template.Args) != 0 || len(template.Input) != 0 || template.Binding != nil {
		return nil, &domain.NativeFailure{}
	}
	return &Preparer{
		runtimeID:     runtimeID,
		template:      copyCommand(template),
		qualification: qualification,
		clock:         now,
	}, nil
}
func (p *Preparer) Prepare(ctx context.Context, invocation process.Invocation) (clientport.Prepared, error) {
	if ctx == nil || ctx.Err() != nil || invocation.RuntimeID != p.runtimeID {
		return nil, &domain.NativeFailure{}
	}
	invocation = invocation.Clone()
	command := copyCommand(p.template)
	command.Args = append([]string(nil), invocation.Arguments...)
	command.Input = append([]byte(nil), invocation.Input...)
	command.Binding = &InvocationBinding{
		RuntimeID:   invocation.RuntimeID,
		SessionID:   invocation.SessionID,
		ModelID:     invocation.ModelID,
		AdmissionID: invocation.AdmissionID,
	}
	prepared, err := NewPrepared(command, p.qualification, p.clock)
	if err != nil {
		return nil, err
	}
	return prepared, nil
}

var _ clientport.PolicyBound = (*Preparer)(nil)
var _ clientport.Prepared = (*Prepared)(nil)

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
