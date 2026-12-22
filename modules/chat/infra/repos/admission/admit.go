//go:build darwin || linux

package admission

import (
	"context"
	"errors"
	"os"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/kernel/domain/digest"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
)

// Admit creates the record of a turn exclusively and makes it durable before it
// answers, or reads the one that is there. The context is observed only before
// any work: a started write is finished, never abandoned.
func (r *Repository) Admit(ctx context.Context, keySHA256, intentSHA256 string) repo.TurnAdmission {
	if !digest.Valid(keySHA256) || !digest.Valid(intentSHA256) || ctx.Err() != nil {
		return repo.TurnUnavailable
	}
	if os.MkdirAll(r.root, 0o700) != nil {
		return repo.TurnUnavailable
	}
	records, err := r.directory()
	if err != nil {
		return repo.TurnUnavailable
	}
	defer records.file.Close()
	// Once also holds back concurrent admissions until the sweep ends, so it
	// cannot remove a record that this repository has just created.
	r.swept.Do(func() { r.sweep(records) })
	if !records.current() {
		return repo.TurnUnavailable
	}
	return r.create(records, keySHA256+suffix, intentSHA256)
}

// create never removes what it made: a record that could not be made durable
// must still refuse the repeat of its turn.
func (r *Repository) create(records directory, name, intent string) repo.TurnAdmission {
	fd, err := r.system.openat(records.descriptor(), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	switch {
	case errors.Is(err, unix.EEXIST):
		return r.existing(records, name, intent)
	case err != nil && records.absent(name):
		return repo.TurnUnavailable
	case err != nil:
		return repo.TurnUnknown
	}
	file := os.NewFile(uintptr(fd), name)
	_, err = r.system.write(file, encode(intent))
	if err == nil {
		err = r.system.sync(file)
	}
	if errors.Join(err, r.system.close(file)) != nil {
		return repo.TurnUnknown
	}
	if r.system.sync(records.file) != nil || !records.current() {
		return repo.TurnUnknown
	}
	return repo.TurnAdmitted
}

// existing does not check the mode. It never waits for the writer of a pipe, and
// anything but a regular file is no record.
func (r *Repository) existing(records directory, name, intent string) repo.TurnAdmission {
	fd, err := r.system.openat(records.descriptor(), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return repo.TurnUnknown
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	stat, err := descriptor.Stat(fd)
	if err != nil || uint32(stat.Mode)&unix.S_IFMT != unix.S_IFREG {
		return repo.TurnUnknown
	}
	content, err := limit.Read(file, maximum)
	if err != nil {
		return repo.TurnUnknown
	}
	return classify(content, intent)
}
