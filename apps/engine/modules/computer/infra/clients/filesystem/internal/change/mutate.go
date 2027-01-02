package change

import (
	"context"
	"errors"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
)

// Mutate makes one change in a single attempt.
func (m *Mutable) Mutate(ctx context.Context, request clientport.MutateParams) (receipt *mutation.Receipt, err error) {
	if m == nil || m.fs == nil {
		return nil, walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	if mutation.ValidateNative(request.Operation) != nil || !mutation.Identifier(request.Workspace.WorkspaceID, 160) {
		return nil, walk.Refusal("WORKSPACE_INVALID_REQUEST")
	}
	request.Operation = request.Operation.Clone()
	if err = m.policy(request.Workspace, request.Operation.Path()); err != nil {
		return nil, err
	}
	chain, parent, err := m.root(request.Workspace)
	if err != nil {
		return nil, err
	}
	defer chain.close()
	if err = checkMutation(ctx, request, chain); err != nil {
		return nil, err
	}
	parts, _ := walk.Components(request.Operation.Path(), false, false)
	created := false
	defer func() {
		if err != nil && created {
			receipt = nil
			err = mutationError("MUTATION_OUTCOME_UNKNOWN")
		}
	}()
	for _, part := range parts[:len(parts)-1] {
		child, openErr := chain.add(parent, part)
		if openErr != nil {
			// Only proven absence permits mkdir, and only writes create parents.
			_, lookupErr := m.fs.lstat(parent, part)
			if !errors.Is(lookupErr, unix.ENOENT) || request.Operation.Kind() != mutation.WriteKind {
				return nil, openErr
			}
			if err = checkMutation(ctx, request, chain); err != nil {
				return nil, err
			}
			// A visible parent is itself a publication. Use the same selected
			// owner gate for this single mkdir, without extending it across sync,
			// directory opening or private staging IO.
			_, err = withMutationPublication(ctx, request, chain, func() error {
				if _, lookupErr := m.fs.lstat(parent, part); !errors.Is(lookupErr, unix.ENOENT) {
					return walk.Refusal("WORKSPACE_PATH_REFUSED")
				}
				if mkdirErr := m.fs.mkdir(parent, part, 0755); mkdirErr != nil {
					if deterministicNoEffect(mkdirErr) {
						return walk.Refusal("WORKSPACE_PATH_REFUSED")
					}
					return mutationError("MUTATION_OUTCOME_UNKNOWN")
				}
				created = true
				return nil
			})
			if err != nil {
				return nil, err
			}
			if err = m.fs.sync(parent); err != nil {
				return nil, mutationError("MUTATION_OUTCOME_UNKNOWN")
			}
			child, err = chain.add(parent, part)
			if err != nil {
				return nil, err
			}
		}
		parent = child
	}
	leaf := parts[len(parts)-1]
	previous, data, err := m.original(parent, leaf)
	if err != nil {
		return nil, err
	}
	var before *string
	if previous != nil {
		hash := digest.Of(data)
		before = &hash
	}
	if err = mutation.CheckPrecondition(request.Operation, before); err != nil {
		return nil, err
	}
	if _, remove := request.Operation.(mutation.Remove); remove {
		if previous == nil {
			return nil, walk.Refusal("WORKSPACE_INVALID_REQUEST")
		}
		if err = m.removeExact(ctx, request, chain, parent, leaf, *previous, before); err != nil {
			return nil, err
		}
		return &mutation.Receipt{
			Operation:    mutation.RemoveKind,
			RelativePath: request.Operation.Path(),
			BeforeSHA256: before,
		}, nil
	}
	var payload []byte
	var replacements uint32
	switch v := request.Operation.(type) {
	case mutation.Write:
		payload = []byte(v.Content)
	case mutation.Edit:
		payload, err = editPayload(data, v.Edits)
		replacements = uint32(len(v.Edits))
		if err != nil {
			return nil, err
		}
	}
	if err = m.publish(ctx, request, chain, parent, leaf, payload, previous); err != nil {
		return nil, err
	}
	return &mutation.Receipt{
		Operation:    request.Operation.Kind(),
		RelativePath: request.Operation.Path(),
		Bytes:        uint64(len(payload)),
		Replacements: replacements,
		BeforeSHA256: before,
		AfterSHA256:  digest.Of(payload),
	}, nil
}
func (m *Mutable) original(parent int, leaf string) (*fileVersion, []byte, error) {
	listed, err := m.fs.lstat(parent, leaf)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	if listed.mode&unix.S_IFMT == unix.S_IFLNK {
		return nil, nil, walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	if listed.mode&unix.S_IFMT != unix.S_IFREG {
		return nil, nil, walk.Refusal("WORKSPACE_NOT_A_FILE")
	}
	if !listed.regular() {
		return nil, nil, walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	if listed.size < 0 || listed.size > mutation.MaxBytes {
		return nil, nil, walk.Refusal("WORKSPACE_FILE_TOO_LARGE")
	}
	fd, err := m.fs.open(parent, leaf, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, walk.OpenError(err)
	}
	defer m.fs.close(fd)
	opened, err := m.fs.stat(fd)
	if err != nil || opened != listed {
		return nil, nil, walk.Refusal("WORKSPACE_MUTATION_CONFLICT")
	}
	data, err := m.fs.read(fd, mutation.MaxBytes)
	if err != nil {
		return nil, nil, walk.Refusal("WORKSPACE_FILE_TOO_LARGE")
	}
	after, err := m.fs.stat(fd)
	path, pe := m.fs.lstat(parent, leaf)
	if err != nil || pe != nil || after != opened || path != opened || int64(len(data)) != opened.size {
		return nil, nil, walk.Refusal("WORKSPACE_MUTATION_CONFLICT")
	}
	return &opened, data, nil
}
