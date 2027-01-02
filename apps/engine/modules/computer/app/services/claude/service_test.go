package claude

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// The fixture models the bridge and the projected View. It touches no host files.
type fixture struct {
	proofWait time.Duration
	proof     chan time.Time
	capabilityport.StartSession
	capabilityport.StartLifecycle
	clientport.Timers
	service   *Service
	signal    chan struct{}
	doc       *document.Object
	approval  authority.Approval
	request   capabilityport.StartSessionOpenParams
	pointer   *claude.Launch
	barrier   string
	release   chan struct{}
	expires   chan time.Time
	fail      string
	ids       int
	revisions int
	opens     int
	closes    int
	writes    int
	begins    int
	confirms  int
	waits     int
	drains    int
	admitted  int
}

type pointer struct {
	f *fixture
}

func setup(t *testing.T) *fixture {
	t.Helper()
	const id = "00000000-0000-4000-8000-000000000001"
	grant, err := document.Decode([]byte(`{"generation":2,"enabled":true,"folders":[{"workspaceId":"` + id + `","access":"write"}],"commands":"workspace"}`))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		doc: document.New().With("connectors.claude", grant),
		approval: authority.Approval{
			Generation: 4,
			Commands:   authority.WorkspaceCommands,
			Network:    authority.NoNetwork,
			Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: id}},
		},
		release: make(chan struct{}),
		expires: make(chan time.Time),
	}
	f.service = New(Deps{
		Settings:    f,
		Projection:  f,
		Publication: published{},
		View:        f,
		Session:     f,
		Lifecycle:   f,
		Entry:       f,
		Pointer:     pointer{f: f},
		Commands:    f,
		Timers:      f,
		BuildID:     "build",
		Root:        "/private/local",
		IDs:         f,
	})
	return f
}

func (f *fixture) pause(at string) {
	if f.barrier == at {
		<-f.release
	}
}

func (f *fixture) NewID() string {
	f.ids++
	return "id" + strconv.Itoa(f.ids)
}

func (f *fixture) Changed() <-chan struct{} { return f.signal }

func (f *fixture) Current(ctx context.Context) *document.Object {
	if f.barrier == "settings" {
		select {
		case <-ctx.Done():
			return nil
		case <-f.release:
		}
	}
	return f.doc
}

func (f *fixture) WithOwnerApproval(_ context.Context, inspect func(repoport.ApprovalStatus, *authority.Approval) error) error {
	return inspect(repoport.ApprovalStatus{ApprovalPresent: true}, &f.approval)
}

func (f *fixture) Revision(context.Context) (connector.StartRevision, error) {
	f.revisions++
	f.pause("revision")
	return connector.StartRevision{Lifetime: "root"}, nil
}

func (f *fixture) Open(_ context.Context, request capabilityport.StartSessionOpenParams) (capabilityport.Opened, error) {
	f.opens++
	f.request = request
	f.pause("open")
	if f.fail == "refused" {
		return capabilityport.Opened{}, &domain.OpenError{}
	}
	if f.fail == "unknown" {
		return capabilityport.Opened{}, &domain.OpenError{Unknown: true}
	}
	return capabilityport.Opened{
		LaunchFile:   "/run/computer-go-launch.json",
		LaunchSHA256: strings.Repeat("a", 64),
	}, nil
}

func (f *fixture) Load(string) (clientport.MemberLaunch, error) {
	f.pause("load")
	entry := clientport.MemberLaunch{
		SHA256:        strings.Repeat("a", 64),
		LifecycleRoot: "/private/local",
	}
	entry.Opened.Endpoint.Binding = identity.Binding{
		BuildID:             "build",
		RuntimeID:           f.request.RuntimeID,
		ConnectorGeneration: strconv.FormatUint(f.request.ConnectorGeneration, 10),
	}
	entry.Opened.AdmissionOperationID = f.request.OperationID
	entry.Opened.Commands = f.approval.Commands
	if f.fail == "shell" {
		entry.Opened.Commands = authority.NoCommands
	}
	if f.fail == "full" {
		entry.Opened.Commands = authority.FullCommands
	}
	if f.fail == "digest" {
		entry.SHA256 = strings.Repeat("b", 64)
	}
	return entry, nil
}

func (f *fixture) Prepare(_ context.Context, params capabilityport.LifecyclePrepareParams) error {
	f.pause("prepare")
	if f.fail == "prepare" || params.Digest != strings.Repeat("a", 64) || params.Seen.Lifetime != "root" {
		return domain.ErrLifecycleMarker
	}
	return nil
}

func (f *fixture) Admit(client identity.Client) error {
	if client != identity.ClaudeLocal {
		panic("wrong admission")
	}
	f.admitted++
	f.pause("admit")
	return nil
}

func (p pointer) ReadLaunch(context.Context) (*claude.Launch, error) {
	return p.f.pointer, nil
}

func (p pointer) PublishLaunch(_ context.Context, l claude.Launch) error {
	f := p.f
	f.writes++
	f.pointer = &l
	f.pause("publish")
	switch f.fail {
	case "publish":
		f.fail = ""
		return domain.ErrLifecycleMarker
	case "rename":
		return domain.ErrConnectorUnknown
	}
	return nil
}

func (p pointer) WithdrawLaunch(_ context.Context, l claude.Launch) error {
	if p.f.fail == "hide" {
		return domain.ErrConnectorUnknown
	}
	if p.f.pointer != nil && *p.f.pointer == l {
		p.f.pointer = nil
	}
	return nil
}

func (f *fixture) BeginStop(context.Context) (connector.StartRevision, error) {
	f.begins++
	return connector.StartRevision{Stop: f.begins}, nil
}

func (f *fixture) Withdraw(ctx context.Context, client identity.Client) error {
	if client != identity.ClaudeLocal {
		panic("wrong withdrawal")
	}
	f.drains++
	f.pause("drain")
	return ctx.Err()
}

func (f *fixture) Close(_ context.Context, order capabilityport.CloseOrder) (connector.Closure, error) {
	f.closes++
	if order.Ended != connector.EndedByOwner || !order.ClientGone && f.fail != "hide" {
		panic("wrong close")
	}
	if f.fail == "settle" {
		return connector.Closure{}, domain.ErrConnectorUnknown
	}
	return connector.Closure{Closed: true}, nil
}

func (f *fixture) WaitForStop(context.Context) error {
	f.waits++
	return nil
}

func (f *fixture) ConfirmStop(_ context.Context, seen connector.StartRevision) error {
	if seen.Stop != f.begins {
		return domain.ErrLifecycleStop
	}
	f.confirms++
	return nil
}

func (f *fixture) Timer(d time.Duration) (<-chan time.Time, func() bool) {
	if d == 30*time.Second {
		f.proofWait = d
		return f.proof, func() bool { return true }
	}
	if d != 5*time.Second {
		panic("wrong stop wait")
	}
	return f.expires, func() bool { return true }
}

func (f *fixture) reconcile() {
	if err := f.service.reconcile(context.Background()); err != nil {
		panic(err)
	}
}

func (f *fixture) state() claude.State {
	got, err := f.service.ObserveClaude(context.Background(), ObserveClaudeQuery{})
	if err != nil {
		panic(err)
	}
	return got.State
}

func TestDisabledAtStartup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.doc = document.New()
		f.reconcile()
		if f.state().Phase != claude.Off || f.opens+f.writes+f.begins+f.drains+f.closes+f.admitted != 0 {
			t.Fatal("the default touched the local connector")
		}
	})
}

// published has confirmed every generation.
type published struct {
	signal  chan struct{}
	receipt identity.Publication
	err     error
}

func (p published) Acknowledged(context.Context, uint64) (identity.Publication, error) {
	return p.receipt, p.err
}

func (p published) Changed() <-chan struct{} { return p.signal }
