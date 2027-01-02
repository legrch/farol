//go:build darwin || linux

package session

import (
	"errors"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
	"github.com/legrch/farol/tests/support/retained"
)

// pending is a validated compaction and the publication made for it.
func pending(t *testing.T, s *Repo) (*flight, document.Publication) {
	t.Helper()
	f := admit(t, s, asked).validated("checkpoint-1", 1000)
	source := original(asked)
	return f, document.Publication{
		Checkpoint: f.checkpoint,
		Expected: document.Expected{
			Source:       source,
			SourceSHA256: document.Digest(retained.OriginalValue(source)),
			SourceEpoch:  1,
			Policy:       document.Policy(s.limits),
		},
	}
}

// intended stores the intent of a publication, without its checkpoint.
func intended(t *testing.T, s *Repo, p document.Publication) string {
	t.Helper()
	data := retained.Publication(p.Value())
	check(t, s.directory(s.layout.Checkpoints(p.Checkpoint.Binding)))
	path := s.layout.Publication(p.Checkpoint.Binding, p.Checkpoint.OperationID)
	check(t, s.disk.Create(path, s.limits.PublicationClass(), data, nil))
	return path
}

// published stores the intent of a publication and its checkpoint.
func published(t *testing.T, s *Repo, p document.Publication) {
	t.Helper()
	intended(t, s, p)
	check(t, s.PutCheckpoint(ctx, p.Checkpoint))
}

func observed(t *testing.T, s *Repo, want Standing) Observation {
	t.Helper()
	got, err := s.observe(binding, asked.OperationID)
	check(t, err)
	if got.Standing != want {
		t.Errorf("standing %q want %q", got.Standing, want)
	}
	return got
}

func TestAStoredPublicationIsProvenByItsCheckpointAndOnlyObserved(t *testing.T) {
	dir := root(t)
	s := opened(t, dir)
	f, request := pending(t, s)
	observed(t, s, Unproven)
	intended(t, s, request)
	observed(t, s, Unproven)
	check(t, s.PutCheckpoint(ctx, f.checkpoint))
	got := observed(t, s, Published)
	if got.SHA256 != document.Digest(request.Value()) || !same(got.Request.Checkpoint, f.checkpoint) {
		t.Errorf("%+v", got)
	}
	before := files(t, dir)
	observed(t, opened(t, dir), Published)
	for path, text := range files(t, dir) {
		if before[path] != text {
			t.Errorf("%s changed", path)
		}
	}
}

func TestProvesAbsenceOnlyWithoutAnyTrace(t *testing.T) {
	s := opened(t, root(t))
	observed(t, s, Absent)
	check(t, s.ReleaseGrant(ctx, granted(t, s)))
	if got := observed(t, s, Unproven); got.Request != nil || got.SHA256 != "" {
		t.Errorf("%+v", got)
	}
}

func TestKeepsThePublishedCheckpointPastRetention(t *testing.T) {
	s := opened(t, root(t), func(l *Limits) { l.Retention = 1 })
	_, request := pending(t, s)
	published(t, s, request)
	check(t, s.PutCheckpoint(ctx, loose(t, binding, "checkpoint-later", 9000)))
	holds(t, s, binding, "checkpoint-1", true)
}

func TestACorruptIntentIsInconclusiveAndRetains(t *testing.T) {
	s := opened(t, root(t))
	f, request := pending(t, s)
	published(t, s, request)
	f.release()
	path := s.layout.Publication(binding, asked.OperationID)
	put(t, path, "{", 0o600)
	_, err := s.observe(binding, asked.OperationID)
	refusal(t, err, "CONTEXT_PUBLICATION_CORRUPT")
	refusal(t, s.DeleteTask(ctx, binding), "CONTEXT_PUBLICATION_CORRUPT")
	// A second name is not another way to be read.
	check(t, os.Link(path, path+".beside"))
	_, err = s.observe(binding, asked.OperationID)
	refusal(t, err, "CONTEXT_PUBLICATION_PUBLICATION_INCOMPLETE")
}

// A publication that an unproven write left is made durable before it counts as
// published.
func TestAPublicationFoundAfterAnUnprovenOneIsMadeDurable(t *testing.T) {
	s := opened(t, root(t))
	_, request := pending(t, s)
	published(t, s, request)
	broken := ""
	s.disk = disk.Over(func(step string, do func() error) error {
		if step == broken {
			return errors.New("no sync")
		}
		return do()
	})
	for _, broken = range []string{"sync", "directory"} {
		got, err := s.observe(binding, asked.OperationID)
		doubt(t, err, "")
		if got.Standing == Published {
			t.Error(broken, "observed as published")
		}
	}
	broken = ""
	observed(t, s, Published)
}
