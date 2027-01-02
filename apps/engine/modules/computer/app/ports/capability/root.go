package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

type PublicationIdentity interface {
	PublicationIdentity() authority.PublicationIdentity
}
type ConnectorHost interface {
	Identity() clientport.ConnectorIdentity
}
type Operations interface {
	Consume(string) error
}
type Readiness interface {
	Ready() bool
}
type Revocation interface {
	Uncertainty
}
type Uncertainty interface {
	Unknown() bool
}
type SettingsAuthority interface {
	Approval(context.Context, identity.Publication) (CurrentOwnerApproval, error)
}
type Refresher interface {
	Refresh(context.Context) error
}
type Leases interface {
	Lease(context.Context, identity.Publication) (CurrentOwnerApproval, error)
}
type ReadRoutes interface {
	Selected() (ReadRoute, error)
}
type Writer[W any] interface {
	WriterName() W
}
type GateFactory interface {
	NewGate() gate.Gate
}
type NativeSupport interface {
	HasNative() bool
}
type CommandsJournal interface {
	ConnectorJournal() ConnectorJournal
}

type Cancellation interface {
	CancelLifetime()
}

type ClaimsBuilder interface {
	BuildClaims(ClaimsParams) (Operations, error)
}
type ClaimsParams struct {
	State gate.Gate
	Root  interface {
		Revocation
		Verification
	}
}
type AdmissionClaims interface {
	AdmitOperation(string) (bool, error)
}
type Verification interface {
	AdmissionBarred() bool
}

type CommandSource[W any] interface {
	CommandWriter() W
}

type PublicationLock interface {
	gate.Gate
	TryLock() bool
}

type AdmissionRenewal interface {
	BeforeAdmission(context.Context) error
}
