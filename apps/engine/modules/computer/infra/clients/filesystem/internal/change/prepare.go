package change

import (
	"errors"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
)

// metadata inspects the file that previous names. A later change of anything
// read here changes its status time, which the rechecks before the exchange
// refuse.
func (m *Mutable) metadata(parent int, leaf string, previous fileVersion) (keptMetadata, error) {
	fd, err := m.fs.open(parent, leaf, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return keptMetadata{}, walk.OpenError(err)
	}
	defer m.fs.close(fd)
	if opened, err := m.fs.stat(fd); err != nil || opened != previous {
		return keptMetadata{}, walk.Refusal("WORKSPACE_MUTATION_CONFLICT")
	}
	return m.fs.inspect(fd)
}

const codeMetadataNotKept = "WORKSPACE_METADATA_NOT_KEPT"

func notKept() error {
	return walk.Refusal(codeMetadataNotKept)
}

func isNotKept(err error) bool {
	var failure *domain.AuthorityFailure
	return errors.As(err, &failure) && failure.Code == codeMetadataNotKept
}

func stageName(name string) bool {
	if len(name) < 20 || len(name) > 100 {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// openStage makes the private stage directory of one operation in parent and
// opens it. A default access list on the folder can take from the owner's rights
// on what is made in it: a stage that cannot be opened is removed while it is
// still empty, and an opened one gets its mode back.
func (m *Mutable) openStage(parent int) (string, int, fileVersion, error) {
	fail := func(err error) (string, int, fileVersion, error) { return "", -1, fileVersion{}, err }
	name, err := m.fs.name()
	if err != nil || !stageName(name) {
		return fail(walk.Refusal("WORKSPACE_PATH_REFUSED"))
	}
	if err = m.fs.mkdir(parent, name, 0700); err != nil {
		if deterministicNoEffect(err) {
			return fail(walk.Refusal("WORKSPACE_PATH_REFUSED"))
		}
		return fail(mutationError("MUTATION_OUTCOME_UNKNOWN"))
	}
	stage, err := m.fs.open(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		// Only an empty directory can be removed this way.
		if errors.Is(err, unix.EACCES) && m.fs.unlink(parent, name, true) == nil && m.fs.sync(parent) == nil {
			return fail(walk.Refusal("WORKSPACE_PATH_REFUSED"))
		}
		return fail(mutationError("MUTATION_OUTCOME_UNKNOWN"))
	}
	directory, err := m.stageDirectory(stage)
	if err != nil {
		m.fs.close(stage)
		return fail(mutationError("MUTATION_OUTCOME_UNKNOWN"))
	}
	return name, stage, directory, nil
}

// stageDirectory proves the directory just made: ours, and open to the owner
// alone. A default access list on the folder can take from the owner part of the
// mode it was created with, which is then set again; the special bits stay,
// among them the group a new file takes.
func (m *Mutable) stageDirectory(fd int) (fileVersion, error) {
	ours := func() (fileVersion, error) {
		v, err := m.fs.stat(fd)
		if err == nil && (v.mode&unix.S_IFMT != unix.S_IFDIR || v.uid != m.fs.uid()) {
			err = mutationError("MUTATION_OUTCOME_UNKNOWN")
		}
		return v, err
	}
	v, err := ours()
	if err == nil && v.mode&0777 != 0700 {
		if err = m.fs.chmod(fd, v.mode&07000|0700); err == nil {
			v, err = ours()
		}
	}
	if err == nil && v.mode&0777 != 0700 {
		err = mutationError("MUTATION_OUTCOME_UNKNOWN")
	}
	return v, err
}

func (m *Mutable) stageHeld(parent int, name string, v fileVersion) bool {
	after, err := m.fs.lstat(parent, name)
	return err == nil && v.inode(after) && after.mode&unix.S_IFMT == unix.S_IFDIR && after.mode == v.mode && after.uid == v.uid
}

func (m *Mutable) removeStage(parent int, name string, fd int, v fileVersion) bool {
	opened, err := m.fs.stat(fd)
	return err == nil && opened.inode(v) && m.stageHeld(parent, name, v) && m.fs.unlink(parent, name, true) == nil
}
