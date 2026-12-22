package boot

import (
	"context"
	"sync"
	"time"

	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/app/services/profile"
	"github.com/legrch/farol/modules/task/app/services/selection"
	"github.com/legrch/farol/modules/task/contracts/selectedthread"
	"github.com/legrch/farol/modules/task/domain/task"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	"github.com/legrch/farol/modules/task/infra/scratch"
)

// NativeCodexReadSelection is optional trusted launcher input. HostID names the
// existing per-profile nativeHosts.codex slot, not a discovered host or registry.
// TrustedTemp is the exact canonical app.getPath("temp") value. Neither input
// comes from a read request. Native/wire/handshake qualification remains separate.
type NativeCodexReadSelection struct {
	HostID      string
	TrustedTemp string
}

func (s NativeCodexReadSelection) valid() bool {
	return s.HostID == "codex" && validProfilePath(s.TrustedTemp)
}

// codexReadProfiles hands the Task read service the original TaskProfile and its
// publication source. The private factory is a CPU-test seam; production always
// uses OpenTaskProfile. The service serializes opening, selection and close.
type codexReadProfiles struct {
	source  PublishedCodexReadSource
	open    func() (*TaskProfile, error)
	profile *TaskProfile
}

func (p *codexReadProfiles) OpenSelected(context.Context) (port.SelectedSource, error) {
	if p.source.Current == nil {
		return nil, task.ErrUnavailable
	}
	profile, err := p.open()
	if profile == nil {
		return nil, err
	}
	p.profile = profile
	return p, err
}

func (p *codexReadProfiles) Select(ctx context.Context, root port.SelectedScratch) (port.SelectedSelection, error) {
	input := p.source
	input.ScratchRoot, input.ScratchDevice, input.ScratchInode = root.Path, root.Device, root.Inode
	reader, err := p.profile.SelectPublishedCodexRead(ctx, input)
	selected := port.SelectedSelection{Reader: codexclient.SelectedPort(reader)}
	if err == task.ErrUnavailable && reader == nil {
		// The read slot is claimed BEFORE any client factory/registration; its
		// absence under the same mutex proves none was attempted.
		retained, _ := p.profile.lifetime.Retained(context.Background(), profile.RetainedQuery{Clients: true})
		selected.Unattempted = !retained.Closed && retained.Read == nil && len(retained.Clients) == 0
	}
	return selected, err
}

func (p *codexReadProfiles) Close(ctx context.Context) error { return p.profile.Close(ctx) }

func (r *NativeRuntime) selectNativeCodexRead(ctx context.Context, input NativeCodexReadSelection) {
	r.codexRead = newCodexRead(ctx, scratch.Selected{Resource: scratch.New(input.TrustedTemp)}, &codexReadProfiles{
		source: PublishedCodexReadSource{Current: r.ingress, HostID: input.HostID, Verifier: codexclient.NativeBoundary(), Now: time.Now},
		open: func() (*TaskProfile, error) {
			return OpenTaskProfile(r.profile, r.conversations.Peer(), r.conversations.Owner(), r.conversations)
		},
	})
}

func newCodexRead(ctx context.Context, directory port.SelectedDirectory, profiles port.SelectedProfiles) *selection.Service {
	return selection.New(ctx, selection.Dependencies{Scratch: directory, Profiles: profiles, Gate: &sync.Mutex{}, AfterFunc: context.AfterFunc, WithTimeout: context.WithTimeout, Now: time.Now})
}

// ReadSelectedCodex exposes only IncludeResult. Selection remains sealed by the
// original TaskProfile reader, which rechecks exact current authority around IO.
// Only the explicitly selected, admitted connector registers the read method.
// The ordinary host-pipe registry and real launcher do not activate this source.
func (r *NativeRuntime) ReadSelectedCodex(ctx context.Context, request selectedthread.Request) (*selectedthread.Response, error) {
	var read *selection.Service
	if r != nil && !r.closed.Load() {
		read = r.codexRead
	}
	return selectedthread.New(read).Read(ctx, request)
}

func (r *NativeRuntime) closeCodexRead() error {
	_, err := r.codexRead.Close(context.Background(), selection.CloseCommand{})
	return err
}
