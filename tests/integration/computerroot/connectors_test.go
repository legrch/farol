//go:build darwin || linux

package computerroot_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	claudecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claude"
	fencecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	grantcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/grant"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	holding "github.com/legrch/farol/tests/support/admission"
	"github.com/legrch/farol/tests/support/role"
)

func TestLocalConnectorRefusesBeforePublication(t *testing.T) {
	in := connectorComposition(t)
	parts := in.parts()
	state := t.TempDir()
	root := lifecyclerepo.LocalRoot(state)
	local, err := container.NewLocalConnector(parts, nil, grantcap.Deps{
		Store:     accessrepo.NewPublication(func() accessrepo.Held { return in.store }),
		ProfileID: "profile",
		Clock:     in.clock,
	}, claudecap.New(claudecap.Deps{Pointer: &atomic.Pointer[claudecap.Choices]{}}), holding.Restriction(in.store))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := parts.Close(local); err != nil {
			t.Error(err)
		}
	}()
	calls := 0
	dial := local.Dial
	local.Dial = func(ctx context.Context, b wire.ComputerConnectorBinding, methods map[string]envelope.Method) (clientport.ConnectorTransport, error) {
		calls++
		return dial(ctx, b, methods)
	}
	slot := &computerConnector{
		Connector: local,
		root:      in.held,
	}
	out, err := slot.Open(t.Context(), "local-open", wire.ComputerConnectorOpen{
		Publication:         in.publish,
		RuntimeId:           "local",
		ConnectorGeneration: "1",
		LaunchDigest:        strings.Repeat("a", 64),
		LifecycleRoot:       &root,
	})
	var unpublished *domain.UnpublishedError
	if !errors.As(err, &unpublished) || out != nil || calls != 0 || in.journal.(*connectorJournalFixture).publications != 0 {
		t.Fatal("local Open did not refuse before publication", err, calls)
	}
	if names, err := os.ReadDir(state); err != nil || len(names) != 0 {
		t.Fatal(names, err)
	}
}

func TestChatGPTOnlyLeavesTheLocalRootAbsent(t *testing.T) {
	launch := role.Mutable(t, role.First(t))
	runtime := role.Start(t, launch, role.Generation)
	absent := func() {
		t.Helper()
		if _, err := os.Lstat(filepath.Dir(lifecyclerepo.LocalRoot(launch.StateDirectory))); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("local state appeared", err)
		}
	}
	absent()
	if err := runtime.Close(); err != nil {
		t.Fatal(err)
	}
	absent()
}

func TestConnectorsOpenSeparateSocketsAndMemberships(t *testing.T) {
	in := connectorComposition(t)
	shared := in.parts()
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files, err := fencerepo.New(lifecyclerepo.Root(state))
	if err != nil {
		t.Fatal(err)
	}
	gate := fencecap.New(files, time.Now)
	primary, local, err := container.ConnectorLifetimes(state, gate)
	if err != nil {
		t.Fatal(err)
	}
	var slots []*container.Connector
	t.Cleanup(func() {
		if err := shared.Close(slots...); err != nil {
			t.Error(err)
		}
	})
	open := func(id identity.Client, lifetime *lifecyclecap.Capability, root string) (*computerConnector, clientport.MemberLaunch) {
		t.Helper()
		dial, err := container.DialConnector(container.ConnectorMembers(lifetime, gate))
		if err != nil {
			t.Fatal(err)
		}
		deps := container.SlotDeps(id, in.journal, nil, sessioncap.NoConfirmations{}, sessioncap.NoOriginalStop{}, holding.Restriction(in.store), dial)
		slot, err := container.NewConnectorSlot(shared, deps)
		if err != nil {
			t.Fatal(err)
		}
		slots = append(slots, slot)
		s := &computerConnector{
			Connector: slot,
			root:      in.held,
		}
		opened, err := s.Open(t.Context(), "open-"+string(id), wire.ComputerConnectorOpen{
			Publication:         in.publish,
			RuntimeId:           "runtime",
			ConnectorGeneration: "1",
			LaunchDigest:        strings.Repeat("b", 64),
			LifecycleRoot:       &root,
		})
		if err != nil || opened == nil || opened.LaunchFile == nil {
			t.Fatal("open", id, err)
		}
		entry := connectorclient.Entry{Timers: systemclock.System{}}
		launch, err := entry.Load(*opened.LaunchFile)
		if err != nil || launch.LifecycleRoot != root {
			t.Fatal("launch root", id, err)
		}
		revision, err := lifetime.Revision(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := lifetime.Prepare(t.Context(), capabilityport.LifecyclePrepareParams{
			Digest: launch.SHA256,
			Seen:   revision,
		}); err != nil {
			t.Fatal(err)
		}
		member, err := entry.Open(t.Context(), launch.Opened.Endpoint)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = member.Close() })
		if err := member.Join(t.Context(), launch.SHA256); err != nil {
			t.Fatal("join", id, err)
		}
		return s, launch
	}
	a, first := open(identity.ChatGPT, primary, lifecyclerepo.Root(state))
	b, second := open(identity.ClaudeLocal, local, lifecyclerepo.LocalRoot(state))
	left, right := connectorSlotHandle(t, a).Host(), connectorSlotHandle(t, b).Host()
	if left.Client != identity.ChatGPT || right.Client != identity.ClaudeLocal || left.ConnectionID() == right.ConnectionID() {
		t.Fatal("the clients did not receive distinct connection identities")
	}
	if primary == local || a.Service == b.Service || first.Opened.Endpoint.SocketPath == second.Opened.Endpoint.SocketPath ||
		first.Opened.Execution.SessionID == second.Opened.Execution.SessionID || first.Opened.Execution.ParticipantID == second.Opened.Execution.ParticipantID {
		t.Fatal("slots shared a session, socket or participant")
	}
	for _, pair := range [][2]clientport.MemberLaunch{{first, second}, {second, first}} {
		markers, err := lifecyclerepo.New(pair[0].LifecycleRoot)
		if err != nil {
			t.Fatal(err)
		}
		own, err := markers.HasMarker(lifecycle.Prepared(pair[0].SHA256))
		if err != nil || !own {
			t.Fatal("missing launch marker", err)
		}
		other, err := markers.HasMarker(lifecycle.Prepared(pair[1].SHA256))
		if err != nil || other {
			t.Fatal("foreign launch marker", err)
		}
	}
}

func TestLocalReconnectKeepsTheOtherSessionRenewalAndChild(t *testing.T) {
	primary, access, journal, child, input := connectorProcessFixture(t)
	connectorClose(t, primary)
	access.approval.ExpiresAt = access.clock.Now().Add(authority.TaskGrantLifetime)
	access.PutApproval(access.approval)
	input.Publication = primary.root.renewable(access.approval, true)
	store := &renewalStoreFixture{settingsStoreFixture: access.settingsStoreFixture}
	primary.root.store = store
	connectorOpen(t, primary, "primary-renewable", input)
	original := connectorSlotHandle(t, primary)
	renewal := original.Attachment().Renewals.Renewal
	if renewal == nil {
		t.Fatal("primary slot has no renewal")
	}
	publisher := &connectorProcessPublisherDouble{
		connectorProcessJournalDouble: journal,
		s:                             primary,
		digest:                        strings.Repeat("a", 64),
	}
	primary.mutations().dependencies.Repository = publisher
	second := connectorComposition(t)
	link, err := container.NewConnectorSlot(primary.ConnectorParts, container.SlotDeps(identity.ClaudeLocal, primary.Journal, nil, sessioncap.NoConfirmations{}, sessioncap.NoOriginalStop{}, holding.Restriction(access), second.start))
	if err != nil {
		t.Fatal(err)
	}
	local := &computerConnector{
		Connector: link,
		root:      primary.root,
	}
	defer func() {
		if err := primary.ConnectorParts.Close(primary.Connector, link); err != nil {
			t.Error(err)
		}
	}()
	input.RuntimeId = "local"
	first, err := local.Open(t.Context(), "local-first", input)
	if err != nil {
		t.Fatal(err)
	}
	start := startConnectorProcessFixture(t, primary, child)
	done := processCollectionDone(primary, start.OperationID)
	if _, err := local.Close(t.Context(), "local-close", wire.ComputerConnectorClose{Binding: first.Endpoint.Binding}); err != nil {
		t.Fatal(err)
	}
	input.RuntimeId = "local-next"
	next, err := local.Open(t.Context(), "local-next", input)
	if err != nil || next == nil || next.Endpoint.Binding == first.Endpoint.Binding {
		t.Fatal("reconnect", err)
	}
	if connectorSlotHandle(t, primary) != original || primary.Lifetime.Err() != nil || original.Host().Client != identity.ChatGPT ||
		original.Attachment().Renewals.Renewal != renewal || primary.Commands() != local.Commands() {
		t.Fatal("reconnect changed the primary session, renewal or command owner")
	}
	store.clock.now = store.approval.ExpiresAt.Add(-4 * time.Minute)
	if err := primary.Renew(t.Context(), original.Attachment()); err != nil || store.updates != 1 {
		t.Fatal("lost original renewal", store.updates, err)
	}
	select {
	case <-done:
		t.Fatal("reconnect ended the running command")
	default:
	}
	child.terminal, child.supervisor = true, process.SupervisorExited
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	if publisher.publishes != 1 || publisher.result == nil || child.spawns != 1 || publisher.result.Scope != journal.scope {
		t.Fatal("lost the original command or repeated it")
	}
}

func TestConnectorsSettleBothBeforeClosingTheLogOnce(t *testing.T) {
	in, other := connectorComposition(t), connectorComposition(t)
	shared := in.parts()
	log := &carriedLog{}
	shared.Log.Owner = log
	first, err := in.compose(shared)
	if err != nil {
		t.Fatal(err)
	}
	second, err := container.NewConnectorSlot(shared, container.SlotDeps(identity.ClaudeLocal, in.journal, nil, sessioncap.NoConfirmations{}, sessioncap.NoOriginalStop{}, holding.Restriction(in.store), other.start))
	if err != nil {
		t.Fatal(err)
	}
	defer shared.Close(first, second)
	for id, slot := range map[string]*container.Connector{
		"first":  first,
		"second": second,
	} {
		s := &computerConnector{
			Connector: slot,
			root:      in.held,
		}
		if _, err := s.Open(t.Context(), "open-"+id, wire.ComputerConnectorOpen{
			Publication:         in.publish,
			RuntimeId:           id,
			ConnectorGeneration: "1",
			LaunchDigest:        strings.Repeat("a", 64),
		}); err != nil {
			t.Fatal(err)
		}
	}
	in.endpoint.fail = true
	in.endpoint.afterClose = func() {
		if second.Lifetime.Err() == nil || log.closed != 0 {
			t.Error("first settled before both cancellations or after log close")
		}
	}
	other.endpoint.afterClose = func() {
		if log.closed != 0 {
			t.Error("log ended before the second transport")
		}
	}
	for range 2 {
		err := shared.Close(first, second)
		if err == nil || !strings.Contains(err.Error(), "unsettled endpoint") || in.endpoint.closes != 1 || other.endpoint.closes != 1 || log.closed != 1 {
			t.Fatal(err, in.endpoint.closes, other.endpoint.closes, log.closed)
		}
	}
}
