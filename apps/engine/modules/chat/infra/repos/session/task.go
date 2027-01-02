package session

import (
	"context"
	"os"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

const (
	taskUnsafe   = document.Code("CONTEXT_TASK_DIRECTORY_UNSAFE")
	taskRetained = document.Code("CONTEXT_PUBLICATION_TASK_RETAINED")
)

// ListTasks lists every task directory by the binding its session names. One whose
// session cannot say is unreadable: its owner is unknown.
func (s *Repo) ListTasks(ctx context.Context) ([]session.TaskBinding, error) {
	if err := begin(ctx); err != nil {
		return nil, err
	}
	if err := s.directory(s.layout.Tasks()); err != nil {
		return nil, err
	}
	entries, err := names(s.layout.Tasks())
	if err != nil {
		return nil, err
	}
	var listed []session.TaskBinding
	for _, name := range entries {
		if !document.Hexadecimal(name, keyLength) {
			continue
		}
		stored, found, err := s.read(s.layout.Tasks()+"/"+name+"/session.json", s.limits.SessionClass())
		switch {
		case err != nil:
			listed = append(listed, session.TaskBinding{Key: name})
		case !found:
			asked, err := names(attemptsIn(s.layout.Tasks() + "/" + name))
			listed = append(listed, session.TaskBinding{
				Key:      name,
				Unstored: err == nil && len(asked) == 0,
			})
		default:
			listed = append(listed, document.DecodeTaskBinding(stored.Value, name))
		}
	}
	return listed, nil
}

// DeleteTask removes everything a context holds, unless a lease, a publication
// or an operation in it is not proven over.
func (s *Repo) DeleteTask(ctx context.Context, binding session.Binding) error {
	if err := begin(ctx); err != nil {
		return err
	}
	return s.deleteTask(ctx, binding)
}

func (s *Repo) deleteTask(ctx context.Context, binding session.Binding) error {
	defer s.owner(binding)()
	if err := s.directory(s.layout.Tasks()); err != nil {
		return err
	}
	directory := s.layout.Task(binding)
	present, err := s.disk.Private(directory, taskUnsafe)
	if err != nil {
		return refused(err)
	}
	if !present {
		return s.settled(directory)
	}
	if err := s.over(ctx, binding); err != nil {
		return err
	}
	s.durable.Range(func(path, _ any) bool {
		if strings.HasPrefix(path.(string), directory) {
			s.durable.Delete(path)
		}
		return true
	})
	// A removal that stops part way leaves what it left.
	if err := os.RemoveAll(directory); err != nil {
		return unproven(err)
	}
	return s.settled(directory)
}

// over requires every publication and operation of a context to be proven over.
func (s *Repo) over(ctx context.Context, binding session.Binding) error {
	publications, err := s.publications(binding)
	if err != nil {
		return err
	}
	for _, publication := range publications {
		observed, err := s.observe(binding, publication.Checkpoint.OperationID)
		if err != nil {
			return err
		}
		if observed.Standing != Published {
			return refused(taskRetained)
		}
	}
	if _, leased, err := s.held(binding); err != nil {
		return err
	} else if leased {
		if err := s.vacated(ctx, binding); err != nil {
			return err
		}
	}
	traced, err := s.operations(binding, true)
	if err != nil {
		return err
	}
	for operation := range traced {
		done, err := s.confirmed(binding, operation)
		if err != nil {
			return err
		}
		if !done {
			return refused(taskRetained)
		}
	}
	return nil
}

// vacated takes back the lease of a process that is gone, which no later
// compaction does any more. One that somebody holds keeps the context.
func (s *Repo) vacated(ctx context.Context, binding session.Binding) error {
	grant, err := s.acquire(ctx, binding)
	switch {
	case err != nil:
		return err
	case grant == nil:
		return refused(taskRetained)
	}
	return s.release(ctx, *grant)
}
