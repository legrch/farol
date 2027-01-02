package task_test

// The connector the tests of this package open over a publication. Persistence,
// clock and endpoint are controlled in-memory boundaries.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/container"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	computercapabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	taskcapabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	holding "github.com/legrch/farol/tests/support/admission"
	"github.com/legrch/farol/tests/support/computerfixture"
	"github.com/legrch/farol/tests/support/mapping"
)

type readConnectorJournal struct {
	*taskPublicationStore
}

func (j readConnectorJournal) WithOwnerApproval(_ context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	a := j.approval.Clone()
	return inspect(accessrepo.Status{
		Revision:        j.revision,
		Generation:      a.Generation,
		ApprovalPresent: true,
	}, &a)
}

func (j readConnectorJournal) PublishConnector(ctx context.Context, in computercapabilityport.ConnectorLaunch) (computercapabilityport.ConnectorPublication, error) {
	p, err := j.Admit(ctx, repoport.AdmitParticipantParams{
		Revision:    j.revision,
		Admission:   in.Admission,
		Participant: in.Participant,
	})
	if err != nil {
		return computercapabilityport.ConnectorPublication{}, err
	}
	return computercapabilityport.ConnectorPublication{
		Revision:          j.revision,
		OriginalPublished: true,
		Participant:       p.Clone(),
		Approval:          j.approval.Clone(),
	}, nil
}
func (readConnectorJournal) ResumeConnector(context.Context, computercapabilityport.ConnectorLaunch) (computercapabilityport.ConnectorPublication, error) {
	return computercapabilityport.ConnectorPublication{}, errors.New("unexpected resume")
}
func (readConnectorJournal) WithdrawConnectorForStop(context.Context, computercapabilityport.WithdrawConnectorForStopParams) error {
	return errors.New("unexpected original stop")
}
func (j readConnectorJournal) WithdrawConnector(_ context.Context, id string) error {
	j.Grants.RevokeParticipant(id)
	return nil
}

const readBuildID = "development"

type computerConnector struct {
	*container.Connector
	root *ComputerIngress
}

type connectorEndpointFixture struct {
	value wire.ComputerConnectorEndpoint
}

// taskReadSourceFixture is a publication a connector is opened over.
type taskReadSourceFixture struct {
	publication *taskPublicationFixture
}

func newTaskReadSourceFixture(t *testing.T) *taskReadSourceFixture {
	t.Helper()
	p := newTaskPublicationFixture(t)
	if err := publishTaskReadMetadata(t, p, &p.metadata); err != nil {
		t.Fatal(err)
	}
	return &taskReadSourceFixture{publication: p}
}

func readConnector(t *testing.T, f *taskReadSourceFixture, endpoint *connectorEndpointFixture) *computerConnector {
	t.Helper()
	p := f.publication
	journal := readConnectorJournal{p.store}
	p.ingress.store = journal
	s := &computerConnector{root: p.ingress}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	start := func(_ context.Context, binding wire.ComputerConnectorBinding, _ map[string]envelope.Method) (clientport.ConnectorTransport, error) {
		endpoint.value = wire.ComputerConnectorEndpoint{
			Binding:    binding,
			SocketPath: "/fixture/connector.sock",
			Token:      strings.Repeat("a", 64),
		}
		return endpoint, nil
	}
	// The profile has no mutation owner or shell, as on a read-only launch.
	shared := container.NewConnectorShared(ctx, s.root.shared(), s.root.root, s.root.typed,
		computerfixture.Writer(func() writecap.Writer { return writecap.Writer{} }), computerfixture.Commands(func() commandcap.Writer { return commandcap.Writer{} }),
		func() computercapabilityport.ShellSelector { return nil },
		func(taskcapabilityport.HandoffSlot) *handoffsvc.Service { return nil }, readBuildID, p.store.clock, systemclock.System{})
	var err error
	s.Connector, err = container.NewConnectorSlot(shared, container.SlotDeps(identity.ChatGPT, journal, nil, sessioncap.NoConfirmations{}, sessioncap.NoOriginalStop{}, holding.Restriction(journal), start))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *computerConnector) Open(ctx context.Context, operation string, in wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error) {
	if envelope.ValidateValue("ComputerConnectorOpen", in) != nil {
		return nil, workspace.Unavailable()
	}
	running := connector.OpenCommand{
		OperationID:         operation,
		Publication:         mapping.PublicationFromWire(in.Publication),
		RuntimeID:           in.RuntimeId,
		ConnectorGeneration: in.ConnectorGeneration,
		LaunchDigest:        in.LaunchDigest,
		LifecycleRoot:       in.LifecycleRoot,
	}
	if in.RecoveryFrom != nil {
		from := mapping.BindingFromWire(*in.RecoveryFrom)
		running.RecoveryFrom = &from
	}
	out, err := s.Service.Open(ctx, running)
	if err != nil {
		return nil, err
	}
	opened := connectorclient.OpenedToWire(out)
	return &opened, nil
}

func (e *connectorEndpointFixture) PublishLaunch(_ context.Context, data []byte) (*clientport.PublishLaunchResult, error) {
	digest := sha256.Sum256(data)
	return &clientport.PublishLaunchResult{
		File:   filepath.Join(filepath.Dir(e.value.SocketPath), "computer-go-launch.json"),
		Digest: hex.EncodeToString(digest[:]),
	}, nil
}

func (e *connectorEndpointFixture) Endpoint() connector.Endpoint {
	return mapping.EndpointFromWire(e.value)
}

func (e *connectorEndpointFixture) Retire() {}

func (e *connectorEndpointFixture) Close(context.Context) error { return nil }
