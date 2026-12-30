//go:build darwin || linux

// Package continuity_test meets, over the real context store, every state that a
// compaction of an earlier version can have left in a task's context, and ends
// the process after each write that a start or the close of the task makes.
package continuity_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	chat "github.com/legrch/farol/apps/engine/modules/chat/app/services/continuity"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	store "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session"
)

const crashed = 7

var (
	ctx = context.Background()

	binding = session.Binding{
		OwnerID: "owner-1", TaskID: "thread-1", HostThreadID: "thread-1", SessionID: "thread-1",
		ProviderProfileID: "profile-1", ModelID: "chatgpt-web/model-1", Mode: "model-1",
	}
	summary = session.Content{Goal: "invented goal", NextSafeStep: "continue"}
)

// product is one process of the product over the store, ending itself after the
// write it was told to, or never.
type product struct {
	*store.Store
	t         *testing.T
	root      string
	remaining int
}

// passed counts a write that has happened.
func (p *product) passed() {
	if p.remaining--; p.remaining == 0 {
		os.Exit(crashed)
	}
}

func (p *product) Save(ctx context.Context, next session.Session, grant *session.Grant) error {
	defer p.passed()
	return p.Store.Save(ctx, next, grant)
}

func (p *product) Admit(ctx context.Context, b session.Binding, epoch int64, r session.Request) (session.Admitted, error) {
	defer p.passed()
	return p.Store.Admit(ctx, b, epoch, r)
}

func (p *product) Release(ctx context.Context, grant session.Grant) error {
	defer p.passed()
	return p.Store.Release(ctx, grant)
}

func (p *product) PutCheckpoint(ctx context.Context, c session.Envelope) error {
	defer p.passed()
	return p.Store.PutCheckpoint(ctx, c)
}

func (p *product) DeleteCheckpoint(ctx context.Context, b session.Binding, id string) error {
	defer p.passed()
	return p.Store.DeleteCheckpoint(ctx, b, id)
}

func (p *product) DeleteAttempt(ctx context.Context, b session.Binding, operation string) error {
	defer p.passed()
	return p.Store.DeleteAttempt(ctx, b, operation)
}

func (p *product) DeleteSummary(ctx context.Context, b session.Binding, operation string) error {
	defer p.passed()
	return p.Store.DeleteSummary(ctx, b, operation)
}

func (p *product) DeleteTask(ctx context.Context, b session.Binding) error {
	defer p.passed()
	return p.Store.DeleteTask(ctx, b)
}

func (*product) Now() time.Time { return time.UnixMilli(1_790_000_000_000) }

// ids names the checkpoint of the second compaction.
type ids struct{}

func (ids) Checkpoint() (string, error) { return "checkpoint-2", nil }

// fences is the connector's side: a file for each fence, which holds its task.
type fences struct{ *product }

func (f fences) file(operation string) string { return filepath.Join(f.root, "fence-"+operation) }

func (f fences) Raise(_ context.Context, operation, task string) error {
	defer f.passed()
	return os.WriteFile(f.file(operation), []byte(task), 0o600)
}

func (f fences) Lower(_ context.Context, operation string) error {
	defer f.passed()
	if err := os.Remove(f.file(operation)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// raised is the operations that are fenced.
func (f fences) raised() []string {
	files, err := filepath.Glob(f.file("*"))
	if err != nil {
		f.t.Fatal(err)
	}
	for i, file := range files {
		files[i] = strings.TrimPrefix(file, f.file(""))
	}
	return files
}

func (f fences) Reconcile(ctx context.Context, open []client.FencedSummary) error {
	for _, operation := range f.raised() {
		if err := f.Lower(ctx, operation); err != nil {
			return err
		}
	}
	for _, one := range open {
		if err := f.Raise(ctx, one.OperationID, one.TaskID); err != nil {
			return err
		}
	}
	return nil
}

// Standing lists the fences of this double.
func (f fences) Standing(context.Context) (bool, error) { return len(f.raised()) > 0, nil }

func (f fences) Release(ctx context.Context, task string) error {
	for _, operation := range f.raised() {
		held, err := os.ReadFile(f.file(operation))
		if err != nil {
			return err
		}
		if string(held) != task {
			continue
		}
		if err := f.Lower(ctx, operation); err != nil {
			return err
		}
	}
	return nil
}

func private(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

func kept(t *testing.T, root string) *store.Store {
	t.Helper()
	opened, err := store.New(filepath.Join(root, "context"), store.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	return opened
}

// begun is one process of the product over what root holds.
func begun(t *testing.T, root string, remaining int) (*product, *chat.Continuity) {
	t.Helper()
	p := &product{Store: kept(t, root), t: t, root: root, remaining: remaining}
	c, err := chat.NewContinuity(chat.ContinuityDependencies{
		Owner: "owner-1", Profile: "profile-1", Store: p, Tasks: p, Fences: fences{p},
		Engine: chat.NewSummaryTurns(chat.SummaryDependencies{Traces: p, Fence: fences{p}}),
		Clock:  p, IDs: ids{}, Gate: &sync.Mutex{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p, c
}
