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
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	holding "github.com/legrch/farol/tests/support/admission"
	"github.com/legrch/farol/tests/support/mapping"
)

type readConnectorJournal struct{ *taskPublicationStore }

func (j readConnectorJournal) WithOwnerApproval(_ context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	a := j.approval.Clone()
	return inspect(accessrepo.Status{Revision: j.revision, Generation: a.Generation, ApprovalPresent: true}, &a)
}

func (j readConnectorJournal) PublishConnector(ctx context.Context, in computerrepo.ConnectorLaunch) (computerrepo.ConnectorPublication, error) {
	p, err := j.Admit(ctx, j.revision, in.Admission, in.Participant)
	if err != nil {
		return computerrepo.ConnectorPublication{}, err
	}
	return computerrepo.ConnectorPublication{Revision: j.revision, OriginalPublished: true, Participant: p.Clone(), Approval: j.approval.Clone()}, nil
}
func (readConnectorJournal) ResumeConnector(context.Context, computerrepo.ConnectorLaunch) (computerrepo.ConnectorPublication, error) {
	return computerrepo.ConnectorPublication{}, errors.New("unexpected resume")
}
func (readConnectorJournal) WithdrawConnectorForStop(context.Context, string, string) error {
	return errors.New("unexpected original stop")
}
func (j readConnectorJournal) WithdrawConnector(_ context.Context, id string) error {
	j.RevokeParticipant(id)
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
type taskReadSourceFixture struct{ publication *taskPublicationFixture }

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
	start := func(_ context.Context, binding wire.ComputerConnectorBinding, _ map[string]envelope.Method) (computerclient.ConnectorTransport, error) {
		endpoint.value = wire.ComputerConnectorEndpoint{Binding: binding, SocketPath: "/fixture/connector.sock", Token: strings.Repeat("a", 64)}
		return endpoint, nil
	}
	// The profile has no mutation owner or shell, as on a read-only launch.
	var err error
	s.Connector, err = container.ComputerConnector(ctx, s.root.shared(), s.root.root, s.root.typed,
		func() writecap.Writer { return writecap.Writer{} }, func() commandcap.Writer { return commandcap.Writer{} },
		func() computercapability.ShellSelection { return nil },
		func(capability.HandoffSlot) *handoffsvc.Service { return nil }, readBuildID, journal, p.store.clock, systemclock.System{}, start, nil, holding.Restriction(journal))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *computerConnector) Open(ctx context.Context, operation string, in wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error) {
	if envelope.ValidateValue("ComputerConnectorOpen", in) != nil {
		return nil, workspacedomain.Unavailable()
	}
	running := connectordomain.OpenCommand{OperationID: operation, Publication: mapping.PublicationFromWire(in.Publication), RuntimeID: in.RuntimeId,
		ConnectorGeneration: in.ConnectorGeneration, LaunchDigest: in.LaunchDigest, LifecycleRoot: in.LifecycleRoot}
	if in.RecoveryFrom != nil {
		from := mapping.BindingFromWire(*in.RecoveryFrom)
		running.RecoveryFrom = &from
	}
	out, err := s.Service.Open(ctx, running)
	if err != nil {
		return nil, err
	}
	opened := connectorinfra.OpenedToWire(out)
	return &opened, nil
}

func (e *connectorEndpointFixture) PublishLaunch(_ context.Context, data []byte) (string, string, error) {
	digest := sha256.Sum256(data)
	return filepath.Join(filepath.Dir(e.value.SocketPath), "computer-go-launch.json"), hex.EncodeToString(digest[:]), nil
}

func (e *connectorEndpointFixture) Endpoint() connectordomain.Endpoint {
	return mapping.EndpointFromWire(e.value)
}

func (e *connectorEndpointFixture) Retire() {}

func (e *connectorEndpointFixture) Close(context.Context) error { return nil }
