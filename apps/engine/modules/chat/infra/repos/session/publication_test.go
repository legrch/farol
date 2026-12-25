//go:build darwin || linux

package session

import (
	"errors"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// pending is a validated compaction ready to publish.
func pending(t *testing.T, s *Store) (*flight, Publication) {
	t.Helper()
	f := admit(t, s, asked).validated("checkpoint-1", 1000)
	source := original(asked)
	return f, Publication{f.checkpoint, Expected{
		Source: source, SourceSHA256: SourceDigest(source), SourceEpoch: 1, Policy: s.limits.Policy(),
	}}
}

func observed(t *testing.T, s *Store, want Standing) Observation {
	t.Helper()
	got, err := s.Observe(ctx, binding, asked.OperationID)
	check(t, err)
	if got.Standing != want {
		t.Errorf("standing %q want %q", got.Standing, want)
	}
	return got
}

func TestPublishesTheExactIntentAndOnlyObservesAfterARestart(t *testing.T) {
	dir := root(t)
	s := opened(t, dir)
	f, request := pending(t, s)
	observed(t, s, Unproven)
	got, err := s.Publish(ctx, request, f.grant)
	check(t, err)
	if got.Standing != Published || got.SHA256 != Digest(request.Value()) || !same(got.Request.Checkpoint, f.checkpoint) {
		t.Errorf("%+v", got)
	}
	again := opened(t, dir)
	observed(t, again, Published)
	before := files(t, dir)
	repeated, err := again.Publish(ctx, request, f.grant)
	check(t, err)
	if repeated.Standing != Published {
		t.Error(repeated.Standing)
	}
	for path, text := range files(t, dir) {
		if before[path] != text {
			t.Errorf("%s changed", path)
		}
	}
}

func TestRefusesAPublicationThatDiffersFromWhatWasAdmitted(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*Publication)
		code   string
	}{
		"source": {func(p *Publication) {
			p.Expected.Source.History = []any{"other"}
			p.Expected.SourceSHA256 = Digest(originalValue(p.Expected.Source))
		}, "CONTEXT_PUBLICATION_SOURCE_CHANGED"},
		"digest":  {func(p *Publication) { p.Expected.SourceSHA256 = Digest(nil) }, "CONTEXT_PUBLICATION_SOURCE_MISMATCH"},
		"policy":  {func(p *Publication) { p.Expected.Policy.Limits.Retention++ }, "CONTEXT_PUBLICATION_POLICY_CHANGED"},
		"binding": {func(p *Publication) { p.Checkpoint.Binding.TaskID = "x" }, "CONTEXT_PUBLICATION_SOURCE_MISMATCH"},
		"epoch":   {func(p *Publication) { p.Checkpoint.Epoch = 2 }, "CONTEXT_PUBLICATION_SOURCE_MISMATCH"},
		"operation": {func(p *Publication) {
			p.Checkpoint.OperationID, p.Expected.Source.OperationID = "other", "other"
			p.Expected.SourceSHA256 = Digest(originalValue(p.Expected.Source))
		}, "CONTEXT_PUBLICATION_SESSION_CHANGED"},
		"checkpoint": {func(p *Publication) { p.Checkpoint.CheckpointID = "other" }, "CONTEXT_PUBLICATION_SESSION_CHANGED"},
	} {
		t.Run(name, func(t *testing.T) {
			s := opened(t, root(t))
			f, request := pending(t, s)
			c.change(&request)
			_, err := s.Publish(ctx, request, f.grant)
			refusal(t, err, c.code)
			if got := matching(files(t, s.layout.Root), "checkpoints/"); len(got) != 0 {
				t.Errorf("wrote %v", got)
			}
		})
	}
}

func TestCannotPublishWithoutTheActualLeaseSessionAndAdmission(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*flight)
		code   string
	}{
		"no lease":  {func(f *flight) { f.release() }, "CONTEXT_ADMISSION_LEASE_MISSING"},
		"token":     {func(f *flight) { f.grant.Token = "x" }, "CONTEXT_ADMISSION_LEASE_MISMATCH"},
		"process":   {func(f *flight) { as(f.s, 4343, 'b', true) }, "CONTEXT_PUBLICATION_OWNER_CHANGED"},
		"admission": {func(f *flight) { check(f.t, removeAll(f.s.layout.Epochs(binding))) }, "CONTEXT_PUBLICATION_ADMISSION_CHANGED"},
		"source": {func(f *flight) {
			check(f.t, removeAll(Keyed(f.s.layout.Originals(binding), asked.OperationID)))
		}, "CONTEXT_PUBLICATION_SOURCE_CHANGED"},
		"session": {func(f *flight) { check(f.t, removeAll(f.s.layout.Session(binding))) }, "CONTEXT_PUBLICATION_SESSION_CHANGED"},
		"checkpoint": {func(f *flight) {
			other := f.checkpoint
			other.Content.Goal = "another"
			check(f.t, f.s.PutCheckpoint(ctx, other))
		}, "CHECKPOINT_ID_CONFLICT"},
	} {
		t.Run(name, func(t *testing.T) {
			s := opened(t, root(t))
			f, request := pending(t, s)
			c.change(f)
			_, err := s.Publish(ctx, request, f.grant)
			refusal(t, err, c.code)
			if got := matching(files(t, s.layout.Root), "publication-"); len(got) != 0 {
				t.Errorf("wrote %v", got)
			}
		})
	}
}

// Once the intent may be written every failure is unproven, and a repeat never
// completes it.
func TestAFailureFromTheIntentOnIsUnprovenAndNeverCompleted(t *testing.T) {
	for _, step := range []string{"create", "write", "sync", "publish", "unlink", "directory"} {
		for nth := 1; nth <= 2; nth++ {
			dir := root(t)
			s := opened(t, dir)
			f, request := pending(t, s)
			seen := 0
			s.disk.around = func(at string, do func() error) error {
				if at == step {
					if seen++; seen == nth {
						return errors.New("step failed")
					}
				}
				return do()
			}
			_, err := s.Publish(ctx, request, f.grant)
			s.disk.around = nil
			doubt(t, err, "CONTEXT_PUBLICATION_OUTCOME_UNKNOWN")
			before := files(t, dir)
			again, err := s.Publish(ctx, request, f.grant)
			switch {
			case len(matching(before, "publication-")) == 0:
				// The intent was never named: this is a first publication.
				check(t, err)
			case err == nil:
				if again.Standing != Published {
					t.Errorf("%s %d: %v", step, nth, again.Standing)
				}
			default:
				doubt(t, err, "CONTEXT_PUBLICATION_OUTCOME_UNKNOWN")
				for path, text := range files(t, dir) {
					if before[path] != text {
						t.Errorf("%s %d: %s changed", step, nth, path)
					}
				}
			}
		}
	}
}

func TestProvesAbsenceOnlyWithoutAnyTrace(t *testing.T) {
	s := opened(t, root(t))
	observed(t, s, Absent)
	check(t, s.Release(ctx, granted(t, s)))
	if got := observed(t, s, Unproven); got.Request != nil || got.SHA256 != "" {
		t.Errorf("%+v", got)
	}
	_, err := s.Observe(ctx, binding, "")
	refusal(t, err, "CONTEXT_PUBLICATION_ID_INVALID")
	_, err = s.Observe(ctx, session.Binding{}, "o")
	refusal(t, err, "CONTEXT_PUBLICATION_BINDING_INVALID")
}

func TestReleaseDeletionAndReplacementWaitForAPublication(t *testing.T) {
	s := opened(t, root(t))
	f, request := pending(t, s)
	done := make(chan error, 3)
	s.disk.around = func(step string, do func() error) error {
		if step == "publish" {
			s.disk.around = nil
			next, err := f.current.MarkOutcomeUnknown("LATE")
			check(t, err)
			go func() { done <- s.DeleteSource(ctx, binding, asked.OperationID) }()
			go func() { done <- s.Release(ctx, f.grant) }()
			go func() { done <- s.Save(ctx, next, &f.grant) }()
		}
		return do()
	}
	got, err := s.Publish(ctx, request, f.grant)
	check(t, err)
	if got.Standing != Published {
		t.Error(got.Standing)
	}
	for range 3 {
		// Each ran after the publication; a deletion or a save may then be refused.
		if err := <-done; err != nil && failure.Of(err) != failure.Refused {
			t.Error(err)
		}
	}
}

func TestKeepsThePublishedCheckpointPastRetention(t *testing.T) {
	s := opened(t, root(t), func(l *Limits) { l.Retention = 1 })
	f, request := pending(t, s)
	_, err := s.Publish(ctx, request, f.grant)
	check(t, err)
	check(t, s.PutCheckpoint(ctx, loose(t, binding, "checkpoint-later", 9000)))
	holds(t, s, binding, "checkpoint-1", true)
}

func TestACorruptIntentIsInconclusiveAndRetains(t *testing.T) {
	s := opened(t, root(t))
	f, request := pending(t, s)
	_, err := s.Publish(ctx, request, f.grant)
	check(t, err)
	f.release()
	path := s.layout.Publication(binding, asked.OperationID)
	put(t, path, "{", 0o600)
	_, err = s.Observe(ctx, binding, asked.OperationID)
	refusal(t, err, "CONTEXT_PUBLICATION_CORRUPT")
	refusal(t, s.DeleteSource(ctx, binding, asked.OperationID), "CONTEXT_PUBLICATION_CORRUPT")
	refusal(t, s.DeleteTask(ctx, binding), "CONTEXT_PUBLICATION_CORRUPT")
	// A second name is not another way to be read.
	check(t, os.Link(path, path+".beside"))
	_, err = s.Observe(ctx, binding, asked.OperationID)
	refusal(t, err, "CONTEXT_PUBLICATION_PUBLICATION_INCOMPLETE")
}

// A publication that answered unproven and is found later is made durable
// before it counts as published.
func TestAPublicationFoundAfterAnUnprovenOneIsMadeDurable(t *testing.T) {
	s := opened(t, root(t))
	f, request := pending(t, s)
	broken, seen := "directory", 0
	s.disk.around = func(step string, do func() error) error {
		// The first directory sync names the intent, the second the checkpoint.
		if step == broken {
			if seen++; step != "directory" || seen > 1 {
				return errors.New("no sync")
			}
		}
		return do()
	}
	_, err := s.Publish(ctx, request, f.grant)
	doubt(t, err, "CONTEXT_PUBLICATION_OUTCOME_UNKNOWN")
	for _, broken = range []string{"sync", "directory"} {
		seen = 1
		again, err := s.Publish(ctx, request, f.grant)
		doubt(t, err, "")
		if again.Standing == Published {
			t.Error(broken, "published")
		}
		observed, err := s.Observe(ctx, binding, asked.OperationID)
		doubt(t, err, "")
		if observed.Standing == Published {
			t.Error(broken, "observed as published")
		}
	}
	broken = ""
	again, err := s.Publish(ctx, request, f.grant)
	check(t, err)
	if again.Standing != Published {
		t.Error(again.Standing)
	}
}
