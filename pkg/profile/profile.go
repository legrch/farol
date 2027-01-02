// Package profile qualifies ONE already selected physical profile root: an
// exact, descriptor-anchored chain of directories whose fixed computer, chat and
// task children are distinct, private and unchanged. Qualification opens no state
// files and creates, chmods, repairs or restores nothing. Open is the one rule
// that names, makes and opens the profile of a state directory.
//
// Testable qualification logic lives here so boot stays thin (owner decision of
// 2026-11-29). Its consumers are boot, and Chat's command adapters
// and infra/repos/recovery.
package profile

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// OpenFlags are the only flags the profile boundary opens directories with: no
// create/write flags, no symlink following and no mutation. The injected CPU
// tests cannot qualify these flags or kernel behavior.
const OpenFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

// Root describes a fixed existing state child, not a workspace or positive
// authority. The composition root maps Computer.Path to the access repository's
// current string API, Chat to the chat root, and Task to its existing journal
// root, retaining this qualification and checking the module opens.
// No owner, participant, approval, journal state or publication fence is inferred.
type Root struct {
	Path      string
	ProfileID string
	Device    uint64
	Inode     uint64
	OwnerUID  uint32
	Mode      uint32
}

// OS is the descriptor-relative operating-system boundary. Production selects
// Native directly; neither callers nor wire values can pick a weaker
// implementation for Qualify, which only CPU tests can inject through qualify.
type OS interface {
	Uid() uint32
	OpenRoot() (int, error)
	OpenDirectory(int, string) (int, error)
	Stat(int) (Metadata, error)
	StatRoot() (Metadata, error)
	StatEntry(int, string) (Metadata, error)
	PhysicalPath(int) (string, error)
	Close(int) error
}

// Qualified copies share one descriptor owner. Roots and Close serialize
// access to that owner; returned metadata copies do not extend its lifetime.
// The composition root retains it until the native consumers close, and owns
// activation/proof.
type Qualified struct {
	owner *owner
}

// Directory is one pinned descriptor of a retained chain. Parent is an index
// into that chain, or -1 for the filesystem root.
type Directory struct {
	FD      int
	Parent  int
	Name    string
	Path    string
	Meta    Metadata
	Private bool
}

type owner struct {
	mu          sync.Mutex
	os          OS
	binding     Binding
	uid         uint32
	directories []Directory
	computer    int
	chat        int
	task        int
	closed      bool
	failure     error
	closeErr    error
}

// Qualify never derives HOME. This seam needs only the explicit profile
// binding; any selected HOME for other startup routes is a separate trusted input.
// It opens no state files and creates, chmods, repairs or restores nothing.
func Qualify(binding Binding) (*Qualified, error) {
	if !ValidBinding(binding) {
		return nil, Fail(Invalid)
	}
	return qualifyNative(binding)
}

func qualify(binding Binding, native OS) (*Qualified, error) {
	if !ValidBinding(binding) || native == nil {
		return nil, Fail(Invalid)
	}
	held := &owner{
		os:       native,
		binding:  binding,
		uid:      native.Uid(),
		computer: -1,
		chat:     -1,
		task:     -1,
	}
	qualified := &Qualified{owner: held}
	fail := func(err error) (*Qualified, error) {
		if closed := qualified.Close(); closed != nil {
			return nil, closed
		}
		return nil, classify(err)
	}
	fd, err := native.OpenRoot()
	if err != nil {
		return fail(err)
	}
	if fd < 0 {
		return fail(Fail(Refused))
	}
	held.directories = append(held.directories, Directory{
		FD:     fd,
		Parent: -1,
		Path:   "/",
	})
	meta, err := native.Stat(fd)
	if err != nil {
		return fail(err)
	}
	if !DirectoryValid(meta, held.uid, false) {
		return fail(Fail(Refused))
	}
	held.directories[0].Meta = meta
	components := strings.Split(binding.Root[1:], "/")
	for i, name := range components {
		if err := held.appendDirectory(len(held.directories)-1, name, i == len(components)-1); err != nil {
			return fail(err)
		}
	}
	profile := len(held.directories) - 1
	meta = held.directories[profile].Meta
	if meta.Device != binding.Device || meta.Inode != binding.Inode {
		return fail(Fail(Refused))
	}
	for _, name := range []string{"computer", "chat", "task"} {
		if err := held.appendDirectory(profile, name, true); err != nil {
			return fail(err)
		}
		index := len(held.directories) - 1
		child := held.directories[index].Meta
		if child.Device != meta.Device || Same(child, meta) {
			return fail(Fail(Refused))
		}
		if name == "computer" {
			held.computer = index
		} else if name == "chat" {
			held.chat = index
		} else {
			held.task = index
		}
	}
	if Same(held.directories[held.computer].Meta, held.directories[held.chat].Meta) ||
		Same(held.directories[held.task].Meta, held.directories[held.computer].Meta) ||
		Same(held.directories[held.task].Meta, held.directories[held.chat].Meta) {
		return fail(Fail(Refused))
	}
	if err := held.check(); err != nil {
		return fail(err)
	}
	return qualified, nil
}

func (s *owner) appendDirectory(parent int, name string, private bool) error {
	p := s.directories[parent]
	named, err := s.os.StatEntry(p.FD, name)
	if err != nil {
		return err
	}
	if !DirectoryValid(named, s.uid, private) {
		return Fail(Refused)
	}
	fd, err := s.os.OpenDirectory(p.FD, name)
	if err != nil {
		return err
	}
	if fd < 0 {
		return Fail(Refused)
	}
	index := len(s.directories)
	s.directories = append(s.directories, Directory{
		FD:      fd,
		Parent:  parent,
		Name:    name,
		Path:    filepath.Join(p.Path, name),
		Private: private,
	})
	opened, err := s.os.Stat(fd)
	if err != nil {
		return err
	}
	if opened != named || !DirectoryValid(opened, s.uid, private) {
		return Fail(Refused)
	}
	s.directories[index].Meta = opened
	return nil
}

// check refuses a closed or failed qualification, then looks at the chain and
// remembers a failure for every later caller.
func (s *owner) check() error {
	if err := s.standing(); err != nil {
		return err
	}
	if err := s.look(); err != nil {
		s.failure = classify(err)
		return s.failure
	}
	return nil
}

// standing refuses a qualification that has already failed or is closed.
func (s *owner) standing() error {
	if s.failure != nil {
		return s.failure
	}
	if s.closed {
		return Fail(Unavailable)
	}
	return nil
}

// look compares the retained chain with what is there now and remembers nothing.
func (s *owner) look() error {
	for _, d := range s.directories {
		current, err := s.os.Stat(d.FD)
		if err != nil {
			return err
		}
		if current != d.Meta || !DirectoryValid(current, s.uid, d.Private) {
			return Fail(Refused)
		}
		physical, err := s.os.PhysicalPath(d.FD)
		if err != nil {
			return err
		}
		if physical != d.Path {
			return Fail(Refused)
		}
		var named Metadata
		if d.Parent < 0 {
			named, err = s.os.StatRoot()
		} else {
			parent := s.directories[d.Parent]
			named, err = s.os.StatEntry(parent.FD, d.Name)
			if err == nil {
				up, upErr := s.os.StatEntry(d.FD, "..")
				if upErr != nil {
					return upErr
				}
				if !Same(up, parent.Meta) {
					return Fail(Refused)
				}
			}
		}
		if err != nil {
			return err
		}
		if named != d.Meta {
			return Fail(Refused)
		}
	}
	return nil
}

func (s *owner) root(index int) Root {
	d := s.directories[index]
	return Root{
		Path:      d.Path,
		ProfileID: s.binding.ProfileID,
		Device:    d.Meta.Device,
		Inode:     d.Meta.Inode,
		OwnerUID:  d.Meta.UID,
		Mode:      d.Meta.Mode & 07777,
	}
}

// Roots rechecks exact named-entry/descriptor/parent/physical-path continuity.
// Metadata alone must not be treated as an approval or as proof of module opens.
func (q *Qualified) Roots() (computer Root, chat Root, err error) {
	if q == nil || q.owner == nil {
		return computer, chat, Fail(Unavailable)
	}
	s := q.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return computer, chat, err
	}
	return s.root(s.computer), s.root(s.chat), nil
}

// TaskRoot exposes the distinct fixed Task child without changing Roots callers.
// It shares their retained descriptor owner and sticky continuity check. This
// metadata opens no journal and creates no Task admission or recovery authority.
func (q *Qualified) TaskRoot() (root Root, err error) {
	if q == nil || q.owner == nil {
		return root, Fail(Unavailable)
	}
	s := q.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return root, err
	}
	return s.root(s.task), nil
}

// Open looks at the retained chain as Roots does and returns a new descriptor of
// the one directory of it whose path is exactly path. It refuses a qualification
// that is closed or has failed, but a failure of its own is not remembered: what
// Open finds does not end the use of the profile by the other callers. The
// caller closes the descriptor; it does not depend on the life of the
// qualification.
func (q *Qualified) Open(path string) (*os.File, error) {
	if q == nil || q.owner == nil {
		return nil, Fail(Unavailable)
	}
	s := q.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.standing(); err != nil {
		return nil, err
	}
	if err := s.look(); err != nil {
		return nil, classify(err)
	}
	for _, d := range s.directories {
		if d.Path != path {
			continue
		}
		fd, err := s.os.OpenDirectory(d.FD, ".")
		if err != nil {
			return nil, classify(err)
		}
		if fd < 0 {
			return nil, Fail(Refused)
		}
		opened, err := s.os.Stat(fd)
		if err == nil && !Same(opened, d.Meta) {
			err = Fail(Refused)
		}
		if err != nil {
			if s.os.Close(fd) != nil {
				return nil, Fail(CleanupUnknown)
			}
			return nil, classify(err)
		}
		return os.NewFile(uintptr(fd), path), nil
	}
	return nil, Fail(Refused)
}

// Close consumes only descriptors opened by this qualification, in reverse
// order. A close error is retained and never retried against a possibly reused fd.
func (q *Qualified) Close() error {
	if q == nil || q.owner == nil {
		return nil
	}
	s := q.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.closeErr
	}
	s.closed = true
	for i := len(s.directories) - 1; i >= 0; i-- {
		fd := s.directories[i].FD
		s.directories[i].FD = -1
		if fd >= 0 && s.os.Close(fd) != nil {
			s.closeErr = Fail(CleanupUnknown)
		}
	}
	return s.closeErr
}
