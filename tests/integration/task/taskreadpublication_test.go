package task_test

// CPU publication metadata join only. Store, Chat and provider boundaries use
// the existing fixture; no native qualification, provider read or Task admission.
import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

func publishTaskReadMetadata(t *testing.T, p *taskPublicationFixture, source *sourcect.CodexSource) error {
	t.Helper()
	p.sequence++
	d, err := p.ingress.Deactivate(context.Background(), fmt.Sprintf("read-withdraw-%d", p.sequence))
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.ingress.Publish(context.Background(), fmt.Sprintf("read-publish-%d", p.sequence), publishing{withdrawn: *d, SettingsRevision: fmt.Sprint(p.sequence),
		Approval: p.approval, Facts: p.sourceFacts(t, source),
	})
	return err
}

func assertTaskReadMetadataHasNoEffects(t *testing.T, p *taskPublicationFixture) {
	t.Helper()
	p.f.task.Pipe.Mu.Lock()
	requests := len(p.f.task.Pipe.Requests)
	p.f.task.Pipe.Mu.Unlock()
	if requests != 0 || p.f.task.Pipe.Launches.Load() != 0 || p.f.task.Store.Snapshot != nil || len(p.f.task.Store.Ops) != 0 || p.f.profile.retained().Tasks != 0 || len(p.f.profile.ownedClients()) != 0 || p.store.admits != 0 {
		t.Fatal("metadata join performed provider, process or admission effects")
	}
	p.requireFreeIDs(t, "thread", "turn")
}

// Neither the caller's source nor a returned snapshot is kept by the
// publication.
func TestTaskReadPublicationCopies(t *testing.T) {
	p := newTaskPublicationFixture(t)
	if err := publishTaskReadMetadata(t, p, &p.metadata); err != nil {
		t.Fatal(err)
	}
	original, err := p.read()
	if err != nil || original.Followup.Selection != original.Selection {
		t.Fatal(original, err)
	}
	*p.metadata.Effort = "changed-effort"
	p.metadata.Followup.SchemaSHA256 = strings.Repeat("f", 64)
	returned := original
	returned.Selection.Binding.Model = "changed-returned-snapshot"
	a, err := p.read()
	if err != nil || a != original {
		t.Fatal("caller or returned alias changed publication", a, err)
	}
	assertTaskReadMetadataHasNoEffects(t, p)
}

func TestTaskReadPublicationCurrentReplacement(t *testing.T) {
	p := newTaskPublicationFixture(t)
	for i := range 3 {
		m := p.metadata
		m.Model = fmt.Sprintf("published-model-%d", i)
		if err := publishTaskReadMetadata(t, p, &m); err != nil {
			t.Fatal(err)
		}
		a, err := p.read()
		if err != nil || a.Selection.Binding.Model != m.Model {
			t.Fatal("current publication mixed or retained an old selection", a, err)
		}
	}
	assertTaskReadMetadataHasNoEffects(t, p)
}

func TestTaskReadPublicationNegativeGuards(t *testing.T) {
	for _, mode := range []string{"unknown", "unknown-commit", "withdrawn", "exhausted", "crossed", "zero-fence", "no-publication", "no-source", "nil-owner", "nil-context", "cancelled", "empty-host", "invalid-host", "long-host", "empty-scratch", "relative-scratch", "root-scratch", "unclean-scratch", "spaced-scratch"} {
		t.Run(mode, func(t *testing.T) {
			p := newTaskPublicationFixture(t)
			if err := publishTaskReadMetadata(t, p, &p.metadata); err != nil {
				t.Fatal(err)
			}
			ctx, ingress, host, scratch := context.Background(), p.ingress, p.input.HostID, p.input.ScratchRoot
			wantErr := task.ErrUnavailable
			switch mode {
			case "unknown":
				p.ingress.poison()
				wantErr = task.ErrUnknown
			case "unknown-commit":
				p.store.unknown = true
				if err := publishTaskReadMetadata(t, p, &p.metadata); err == nil {
					t.Fatal("controlled unknown Store commit accepted")
				}
				wantErr = task.ErrUnknown
			case "withdrawn":
				if _, err := p.ingress.Deactivate(ctx, "read-negative-withdraw"); err != nil {
					t.Fatal(err)
				}
			case "exhausted":
				p.ingress.rootState().SetExhausted(true)
			case "crossed":
				p.ingress.rootState().SetRevision(p.ingress.rootState().Revision() + 1)
			case "zero-fence":
				p.ingress.rootState().SetRevision(0)
			case "no-publication":
				p.ingress.setKnown(nil)
			case "no-source":
				p.ingress.task().Codex = nil
			case "nil-owner":
				ingress = nil
			case "nil-context":
				ctx = nil
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "empty-host":
				host = ""
			case "invalid-host":
				host = "host\nother"
			case "long-host":
				host = strings.Repeat("h", 121)
			case "empty-scratch":
				scratch = ""
			case "relative-scratch":
				scratch = "fixture/scratch"
			case "root-scratch":
				scratch = "/"
			case "unclean-scratch":
				scratch = "/fixture/../scratch"
			case "spaced-scratch":
				scratch = "/fixture/scratch "
			}
			updates := p.store.updates
			a, err := ingress.currentCodexAuthority(ctx, host, scratch)
			if !errors.Is(err, wantErr) || a != (codexclient.AuthoritySnapshot{}) || p.store.updates != updates {
				t.Fatal("negative guard returned metadata or wrote Store", a, err)
			}
			assertTaskReadMetadataHasNoEffects(t, p)
		})
	}
}

func TestTaskReadPublicationIgnoresEffectsLockAndIO(t *testing.T) {
	p := newTaskPublicationFixture(t)
	if err := publishTaskReadMetadata(t, p, &p.metadata); err != nil {
		t.Fatal(err)
	}
	// Nil effect ports and a held effects lock must not affect guarded metadata.
	store, clock, native := p.ingress.store, p.ingress.clock, p.ingress.native
	p.ingress.store, p.ingress.clock, p.ingress.native = nil, nil, nil
	intents := p.ingress.intents
	p.ingress.intents = nil
	p.ingress.effects.Lock()
	unlock := sync.OnceFunc(p.ingress.effects.Unlock)
	defer unlock()
	done := make(chan error, 1)
	go func() {
		a, err := p.ingress.currentCodexAuthority(context.Background(), p.input.HostID, p.input.ScratchRoot)
		if err == nil && a.State != codexclient.AuthorityReady {
			err = errors.New("exact metadata lost")
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("metadata read waited on effects lock")
	}
	unlock()
	p.ingress.intents, p.ingress.store, p.ingress.clock, p.ingress.native = intents, store, clock, native
	assertTaskReadMetadataHasNoEffects(t, p)
}

// countedFence counts the visits of one publication: every visit takes the
// activation fence once.
type countedFence struct {
	sync.Mutex
	visits atomic.Int32
}

func (g *countedFence) Lock() { g.visits.Add(1); g.Mutex.Lock() }

// The snapshot comes from ONE visit, so a republication cannot land within it, and a caller that may not read visits nothing.
func TestTaskReadPublicationVisitsOnce(t *testing.T) {
	p := newTaskPublicationFixture(t)
	root, fence := p.ingress, &countedFence{}
	held := root.shared()
	held.Fence = fence
	if err := root.publishOver(held); err != nil {
		t.Fatal(err)
	}
	if err := publishTaskReadMetadata(t, p, &p.metadata); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	visited := func(want int32, read func()) {
		t.Helper()
		before := fence.visits.Load()
		read()
		if got := fence.visits.Load() - before; got != want {
			t.Fatal("publication visits", got, "want", want)
		}
	}
	visited(1, func() {
		a, err := root.currentCodexAuthority(ctx, p.input.HostID, p.input.ScratchRoot)
		if err != nil || a.State != codexclient.AuthorityReady {
			t.Fatal(a, err)
		}
	})
	visited(0, func() {
		if _, err := root.currentCodexAuthority(ctx, p.input.HostID, "/"); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal(err)
		}
	})
}
