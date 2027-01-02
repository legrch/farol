//go:build darwin || linux

package session

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
	"github.com/legrch/farol/tests/support/retained"
)

func TestRejectsAPreviousOwnerAfterTheLeaseChanges(t *testing.T) {
	dir := root(t)
	stale, current := opened(t, dir), opened(t, dir)
	first := granted(t, stale)
	check(t, stale.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: &first,
	}))
	check(t, stale.ReleaseGrant(ctx, first))
	second := granted(t, current)
	requested := requestedSession(t, session.New(binding), asked)
	refusal(t, current.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  requested,
		Grant: nil,
	}), "CONTEXT_ADMISSION_LEASE_REQUIRED")
	other := requested.Binding()
	other.SessionID = "session-foreign"
	foreign := retained.Stored(requested, codec.Member{
		Name:  "binding",
		Value: other.Value(),
	})
	refusal(t, current.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  foreign,
		Grant: &second,
	}), "CONTEXT_ADMISSION_LEASE_MISMATCH")
	check(t, current.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  requested,
		Grant: &second,
	}))
	refusal(t, stale.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: &first,
	}), "CONTEXT_ADMISSION_LEASE_MISMATCH")
	check(t, current.ReleaseGrant(ctx, second))
	refusal(t, current.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  requested,
		Grant: &second,
	}), "CONTEXT_ADMISSION_LEASE_MISSING")
}

func TestKeepsTheSessionBindingImmutable(t *testing.T) {
	s := opened(t, root(t))
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: nil,
	}))
	changed := binding
	changed.ModelID = "model-2"
	refusal(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(changed),
		Grant: nil,
	}), "CONTEXT_STATE_BINDING_MISMATCH")
	overlong, err := requestedSession(t, session.New(binding), numbered(1)).BlockContext(strings.Repeat("b", 1000))
	check(t, err)
	refusal(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  overlong,
		Grant: nil,
	}), "CONTEXT_STATE_INVALID")
}

func TestKeepsThePreviousSessionWhenReplacementIsInterrupted(t *testing.T) {
	s := opened(t, root(t))
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: nil,
	}))
	before := files(t, s.layout.Root)
	s.disk = disk.Over(func(step string, do func() error) error {
		if step == "sync" {
			return errors.New("interrupted")
		}
		return do()
	})
	refusal(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  requestedSession(t, session.New(binding), asked),
		Grant: nil,
	}), "CONTEXT_WRITE_REFUSED")
	for path, text := range files(t, s.layout.Root) {
		if before[path] != text {
			t.Errorf("%s changed", path)
		}
	}
}

func TestRejectsCorruptAndUnsupportedState(t *testing.T) {
	s := opened(t, root(t))
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  session.New(binding),
		Grant: nil,
	}))
	for text, code := range map[string]string{
		"{not-json": "CONTEXT_STATE_CORRUPT",
		`{"schemaVersion":99,"kind":"context_session"}`: "CONTEXT_STATE_UNSUPPORTED",
	} {
		put(t, s.layout.Session(binding), text, 0o600)
		_, err := s.FindSession(ctx, binding)
		refusal(t, err, code)
		refusal(t, s.SaveSession(ctx, repoport.SaveSessionParams{
			Next:  session.New(binding),
			Grant: nil,
		}), code)
	}
}

// The step from a retired epoch writes the proof of its operation, and only
// under the lease.
func TestCompletingAnEpochRecordsItsProof(t *testing.T) {
	s := opened(t, root(t))
	f := cycle(t, s, 1)
	proofs := matching(files(t, s.layout.Root), "/completion-")
	if len(proofs) != 1 {
		t.Fatalf("%v", proofs)
	}
	text := files(t, s.layout.Root)[proofs[0]]
	if !strings.Contains(text, `"checkpointId":"checkpoint-1"`) || !strings.Contains(text, document.Digest(f.checkpoint.Value())) {
		t.Errorf("%s", text)
	}
	// Saving the same step again finds the same proof.
	retired := admit(t, s, numbered(2)).validated("checkpoint-2", 2000).offered().retired()
	next, err := retired.current.ActivateNextEpoch()
	check(t, err)
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  next,
		Grant: &retired.grant,
	}))
	before := retired.current
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  before,
		Grant: &retired.grant,
	}))
	check(t, s.SaveSession(ctx, repoport.SaveSessionParams{
		Next:  next,
		Grant: &retired.grant,
	}))
}

// The session is written before its proof: whatever fails after it is
// unproven.
func TestAFailureAfterTheSessionIsUnproven(t *testing.T) {
	for name, c := range map[string]struct {
		damage func(*flight)
		code   string
	}{
		"no checkpoint": {func(f *flight) { check(t, removeAll(disk.Keyed(f.s.layout.Checkpoints(binding), "checkpoint-1"))) }, "CONTEXT_COMPLETION_CHECKPOINT_MISMATCH"},
		"no admission":  {func(f *flight) { check(t, removeAll(f.s.layout.Epochs(binding))) }, "CONTEXT_COMPLETION_ADMISSION_MISMATCH"},
		"another proof": {func(f *flight) {
			other := document.Completion{
				Admission: session.Admission{
					Binding:     binding,
					SourceEpoch: 1,
					Request:     numbered(1),
				},
				CheckpointID:     "x",
				CheckpointSHA256: document.Digest(nil),
			}
			data, err := document.EncodeCompletion(other)
			check(t, err)
			put(t, f.s.layout.Completion(binding, "operation-1"), string(data), 0o600)
		}, "CONTEXT_COMPLETION_CONFLICT"},
		"a failed write": {func(f *flight) {
			created := 0
			f.s.disk = disk.Over(func(step string, do func() error) error {
				if step == "create" {
					if created++; created == 2 {
						return errors.New("disk full")
					}
				}
				return do()
			})
		}, "CONTEXT_WRITE_REFUSED"},
	} {
		t.Run(name, func(t *testing.T) {
			s := opened(t, root(t))
			f := admit(t, s, numbered(1)).validated("checkpoint-1", 1000).offered().retired()
			next, err := f.current.ActivateNextEpoch()
			check(t, err)
			c.damage(f)
			doubt(t, s.SaveSession(ctx, repoport.SaveSessionParams{
				Next:  next,
				Grant: &f.grant,
			}), c.code)
			s.disk = disk.Over(disk.Direct)
			loadedPtr, err := s.FindSession(ctx, binding)
			var loaded session.Session
			if loadedPtr != nil {
				loaded = *loadedPtr
			}
			check(t, err)
			if loaded.SourceEpoch() != 2 {
				t.Errorf("epoch %d", loaded.SourceEpoch())
			}
		})
	}
}
