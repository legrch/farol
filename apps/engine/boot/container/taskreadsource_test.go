package container

// CPU composition of the existing publication, TaskProfile and original Client.
// The existing memory journal and net.Pipe script are controlled boundaries;
// these cases prove no native storage, socket, account, app or provider behavior.
import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/tests/support/taskfixture"
)

type taskReadVerifier struct {
	pipe  *taskfixture.TaskIngressTestPipe
	calls atomic.Int32
	hook  func(context.Context) error
}

func (v *taskReadVerifier) Verify(ctx context.Context, s codexclient.Selection) error {
	v.calls.Add(1)
	if v.hook != nil {
		if err := v.hook(ctx); err != nil {
			return err
		}
	}
	return v.pipe.Verify(ctx, s)
}

func (v *taskReadVerifier) VerifyJournal(ctx context.Context, s codexclient.Selection) error {
	return v.Verify(ctx, s)
}

type taskReadSourceFixture struct {
	publication  *taskPublicationFixture
	input        PublishedCodexReadSource
	verifier     *taskReadVerifier
	factories    atomic.Int32
	clocks       atomic.Int32
	clock        atomic.Int64
	grant        func(context.Context, task.Binding) error
	dispatch     func(context.Context, task.Intent) error
	client       *codexclient.Client // Test-only access, never returned by Root.
	chatRevision uint64
	chatEntries  int
}

// PublishedCodexReadSource is one publication and the trusted values a read
// over it is selected with.
type PublishedCodexReadSource struct {
	Current             *ComputerIngress
	HostID, ScratchRoot string
	// The identity the scratch owner qualified for ScratchRoot.
	ScratchDevice, ScratchInode uint64
	Verifier                    codexclient.SelectionVerifier
	Now                         func() time.Time
}

func (s PublishedCodexReadSource) read() codexclient.ProfileRead {
	return codexclient.ProfileRead{HostID: s.HostID, ScratchRoot: s.ScratchRoot, ScratchDevice: s.ScratchDevice, ScratchInode: s.ScratchInode, Verifier: func() codexclient.SelectionVerifier { return s.Verifier }, Now: s.Now}
}

// SelectPublishedCodexRead claims the lifetime's one read over the publication,
// with the claim composition makes for the selected read.
func (p *TaskProfile) SelectPublishedCodexRead(ctx context.Context, input PublishedCodexReadSource) (thread.Reader, error) {
	claimed := p.claimRead(input.Current.published, input.read())
	_, err := claimed.Claim(ctx, profile.ClaimCommand{})
	if err != nil {
		return nil, err
	}
	return claimed.Reader.(thread.Reader), nil
}

func newTaskReadSourceFixture(t *testing.T) *taskReadSourceFixture {
	t.Helper()
	p := newTaskPublicationFixture(t)
	if err := publishTaskReadMetadata(t, p, &p.metadata, &sourcect.ReadReference{ThreadID: "thread-exact", TurnID: "turn-1"}); err != nil {
		t.Fatal(err)
	}
	f := &taskReadSourceFixture{publication: p, verifier: &taskReadVerifier{pipe: p.f.task.Pipe}}
	f.chatRevision, f.chatEntries = p.f.chat.journal.revision, len(p.f.chat.journal.entries)
	f.clock.Store(p.f.task.Pipe.Selection.GrantedAt.Add(time.Minute).UnixNano())
	// The scripted boundary accepts only the identity the scratch owner reports.
	p.f.task.Pipe.Selection.ScratchDevice, p.f.task.Pipe.Selection.ScratchInode = 7, 4
	f.input = PublishedCodexReadSource{Current: p.ingress, HostID: p.f.task.Pipe.Selection.Binding.HostID, ScratchRoot: p.f.task.Pipe.Selection.ScratchRoot, ScratchDevice: 7, ScratchInode: 4, Verifier: f.verifier, Now: func() time.Time {
		f.clocks.Add(1)
		return time.Unix(0, f.clock.Load()).UTC()
	}}
	// Use the existing profile factory seam and original concrete CPU client.
	factory := p.f.clients.New
	p.f.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		f.factories.Add(1)
		f.grant, f.dispatch = grant, dispatch
		client, err := factory(selected, grant, dispatch)
		f.client = client
		return client, err
	}
	// Script an already stored completed turn; no Create/Continue establishes it.
	p.f.task.Pipe.Turns = []taskfixture.TaskIngressTestTurn{{ID: "turn-1", Status: "completed"}}
	return f
}

func (f *taskReadSourceFixture) selectReader(t *testing.T) thread.Reader {
	t.Helper()
	r, err := f.publication.f.profile.SelectPublishedCodexRead(context.Background(), f.input)
	if err != nil || r == nil {
		t.Fatal("read selection failed", err)
	}
	return r
}
