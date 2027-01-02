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
	"testing"
	"time"

	continuitycap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/continuity"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	sessionrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session"
)

const crashed = 7

var (
	ctx = context.Background()

	// binding is the context of the task as an earlier version stored it.
	binding = session.StoredBinding("thread-1")
	summary = session.Content{
		Goal:         "invented goal",
		NextSafeStep: "continue",
	}
)

// product is one process of the product over the store, ending itself after the
// write it was told to, or never.
type product struct {
	*sessionrepo.Repo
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

func (p *product) SaveSession(ctx context.Context, in repoport.SaveSessionParams) error {
	defer p.passed()
	return p.Repo.SaveSession(ctx, in)
}

func (p *product) AdmitAttempt(ctx context.Context, in session.Admission) (session.Admitted, error) {
	defer p.passed()
	return p.Repo.AdmitAttempt(ctx, in)
}

func (p *product) ReleaseGrant(ctx context.Context, grant session.Grant) error {
	defer p.passed()
	return p.Repo.ReleaseGrant(ctx, grant)
}

func (p *product) PutCheckpoint(ctx context.Context, c session.Envelope) error {
	defer p.passed()
	return p.Repo.PutCheckpoint(ctx, c)
}

func (p *product) DeleteCheckpoint(ctx context.Context, in repoport.DeleteCheckpointParams) error {
	defer p.passed()
	return p.Repo.DeleteCheckpoint(ctx, in)
}

func (p *product) DeleteAttempt(ctx context.Context, in repoport.TraceParams) error {
	defer p.passed()
	return p.Repo.DeleteAttempt(ctx, in)
}

func (p *product) DeleteSummary(ctx context.Context, in repoport.TraceParams) error {
	defer p.passed()
	return p.Repo.DeleteSummary(ctx, in)
}

func (p *product) DeleteTask(ctx context.Context, b session.Binding) error {
	defer p.passed()
	return p.Repo.DeleteTask(ctx, b)
}

func (*product) Now() time.Time { return time.UnixMilli(1_790_000_000_000) }

// ids names the checkpoint of the second compaction.
type ids struct{}

func (ids) Checkpoint() (string, error) { return "checkpoint-2", nil }

// fences is the connector's side: a file for each fence, which holds its task.
type fences struct {
	*product
}

func (f fences) file(operation string) string { return filepath.Join(f.root, "fence-"+operation) }

func (f fences) Raise(_ context.Context, params clientport.RaiseParams) error {
	defer f.passed()
	return os.WriteFile(f.file(params.OperationID), []byte(params.TaskID), 0o600)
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

func (f fences) Reconcile(ctx context.Context, open []clientport.FencedSummary) error {
	for _, operation := range f.raised() {
		if err := f.Lower(ctx, operation); err != nil {
			return err
		}
	}
	for _, one := range open {
		if err := f.Raise(ctx, clientport.RaiseParams{
			OperationID: one.OperationID,
			TaskID:      one.TaskID,
		}); err != nil {
			return err
		}
	}
	return nil
}

// Standing says that a record stands: a start reads the store only then, and
// each start of these tests is one that does.
func (f fences) Standing(context.Context) (bool, error) { return true, nil }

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

func kept(t *testing.T, root string) *sessionrepo.Repo {
	t.Helper()
	opened, err := sessionrepo.New(filepath.Join(root, "context"), sessionrepo.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	return opened
}

// begun is one process of the product over what root holds.
func begun(t *testing.T, root string, remaining int) (*product, *continuitycap.Capability) {
	t.Helper()
	p := &product{
		Repo:      kept(t, root),
		t:         t,
		root:      root,
		remaining: remaining,
	}
	c := continuitycap.New(continuitycap.Deps{
		Store:   p,
		Tasks:   p,
		Traces:  p,
		Fences:  fences{p},
		Clock:   p,
		IDs:     ids{},
		Records: sessionrepo.NewRecovery(root),
	})
	return p, c
}
