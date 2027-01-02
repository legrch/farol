//go:build darwin || linux

package session

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

func TestRejectsAConflictingOrOverBudgetCheckpoint(t *testing.T) {
	s := opened(t, root(t), func(l *Limits) { l.Content = 2048 })
	stored := loose(t, binding, "checkpoint-1", 1000)
	check(t, s.PutCheckpoint(ctx, stored))
	check(t, s.PutCheckpoint(ctx, stored))
	changed := stored
	changed.Content.Goal = "Different goal"
	refusal(t, s.PutCheckpoint(ctx, changed), "CHECKPOINT_ID_CONFLICT")
	large := loose(t, binding, "checkpoint-large", 2000)
	large.Content.Goal = strings.Repeat("x", 4096)
	refusal(t, s.PutCheckpoint(ctx, large), "CHECKPOINT_CONTENT_OVERSIZED")
	_, _, err := s.checkpoint(binding, "")
	refusal(t, err, "CHECKPOINT_ID_INVALID")
}

func TestARecordUnderAnotherIdIsNotTheCheckpoint(t *testing.T) {
	s := opened(t, root(t))
	check(t, s.PutCheckpoint(ctx, loose(t, binding, "checkpoint-1", 1)))
	directory := s.layout.Checkpoints(binding)
	put(t, disk.Keyed(directory, "checkpoint-2"), files(t, directory)[document.CheckpointKey("checkpoint-1")+".json"], 0o600)
	_, _, err := s.checkpoint(binding, "checkpoint-2")
	refusal(t, err, "CHECKPOINT_ID_MISMATCH")
}

// The record another writer made while this one was writing is accepted only
// when it is the same.
func TestACheckpointWrittenMeanwhileIsComparedNotReplaced(t *testing.T) {
	for _, identical := range []bool{true, false} {
		s := opened(t, root(t))
		stored := loose(t, binding, "checkpoint-1", 1000)
		other := stored
		if !identical {
			other.Content.Goal = "another"
		}
		s.disk = disk.Over(func(step string, do func() error) error {
			if step == "publish" {
				s.disk = disk.Over(disk.Direct)
				check(t, opened(t, s.layout.Root).PutCheckpoint(ctx, other))
			}
			return do()
		})
		err := s.PutCheckpoint(ctx, stored)
		if identical {
			check(t, err)
		} else {
			refusal(t, err, "CHECKPOINT_ID_CONFLICT")
		}
	}
}

func TestAFailedPruningLeavesTheWriteUnproven(t *testing.T) {
	s := opened(t, root(t), func(l *Limits) { l.Retention = 1 })
	check(t, s.PutCheckpoint(ctx, loose(t, binding, "checkpoint-1", 1000)))
	s.disk = disk.Over(func(step string, do func() error) error {
		if step == "directory" {
			s.disk = disk.Over(func(step string, do func() error) error {
				if step == "directory" {
					return errors.New("no sync")
				}
				return do()
			})
		}
		return do()
	})
	doubt(t, s.PutCheckpoint(ctx, loose(t, binding, "checkpoint-2", 2000)), "no sync")
	s.disk = disk.Over(disk.Direct)
	if _, found, err := s.checkpoint(binding, "checkpoint-2"); !found || err != nil {
		t.Error(found, err)
	}
	refusal(t, s.PutCheckpoint(ctx, session.Envelope{}), "CHECKPOINT_ENVELOPE_INVALID")
}

// A checkpoint named by a write that was not proven is proven by the repeat,
// its bytes and its name, or the repeat is as unproven.
func TestARepeatedCheckpointIsMadeDurable(t *testing.T) {
	s := opened(t, root(t))
	stored := loose(t, binding, "checkpoint-1", 1000)
	broken, steps := "directory", []string(nil)
	s.disk = disk.Over(func(step string, do func() error) error {
		if step == broken {
			return errors.New("no sync")
		}
		steps = append(steps, step)
		return do()
	})
	doubt(t, s.PutCheckpoint(ctx, stored), "")
	if _, found, err := s.checkpoint(binding, "checkpoint-1"); err != nil || !found {
		t.Fatal("not named", found, err)
	}
	for _, broken = range []string{"sync", "directory"} {
		doubt(t, s.PutCheckpoint(ctx, stored), "")
	}
	broken, steps = "", nil
	check(t, s.PutCheckpoint(ctx, stored))
	if !slices.Equal(steps, []string{"sync", "directory"}) {
		t.Errorf("%v", steps)
	}
}
