package session

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/legrch/farol/modules/chat/domain/session"
	"github.com/legrch/farol/pkg/descriptor"
)

const (
	leaseAttempts = 8

	leaseMismatch  = Code("CONTEXT_ADMISSION_LEASE_MISMATCH")
	leaseMissing   = Code("CONTEXT_ADMISSION_LEASE_MISSING")
	leaseRequired  = Code("CONTEXT_ADMISSION_LEASE_REQUIRED")
	leaseUnsafe    = Code(leaseCode + "_UNSAFE")
	leaseCorrupt   = Code(leaseCode + "_CORRUPT")
	ownerAmbiguous = Code("CONTEXT_ADMISSION_OWNER_AMBIGUOUS")
	contention     = Code("CONTEXT_ADMISSION_CONTENTION")
)

func (s *Store) readLease(path string) (Lease, []byte, bool, error) {
	stored, found, err := s.read(path, s.limits.LeaseClass())
	if err != nil || !found {
		return Lease{}, nil, false, err
	}
	lease, err := DecodeLease(stored.Value)
	if err != nil {
		return Lease{}, nil, false, refused(err)
	}
	return lease, stored.Data, true, nil
}

// held reads the lease of a session without requiring one.
func (s *Store) held(binding session.Binding) (Lease, bool, error) {
	path, err := s.layout.Lease(BindingKey(binding))
	if err != nil {
		return Lease{}, false, refused(err)
	}
	lease, _, found, err := s.readLease(path)
	return lease, found, err
}

// assert refuses a write that the lease of its session does not admit: none is
// needed while there is none.
func (s *Store) assert(binding session.Binding, grant *session.Grant) error {
	if grant != nil && grant.SessionKey != BindingKey(binding) {
		return refused(leaseMismatch)
	}
	lease, found, err := s.held(binding)
	switch {
	case err != nil:
		return err
	case !found && grant != nil:
		return refused(leaseMissing)
	case !found:
		return nil
	case grant == nil:
		return refused(leaseRequired)
	case lease.Token != grant.Token:
		return refused(leaseMismatch)
	}
	return nil
}

// acquire takes the admission lease of a session, or nil when this process
// holds it already. A lease of another process stands until the kernel says
// that process does not exist; one of an earlier run of this process number is
// stale.
func (s *Store) acquire(binding session.Binding) (*session.Grant, error) {
	key := BindingKey(binding)
	path, err := s.layout.Lease(key)
	if err != nil {
		return nil, refused(err)
	}
	for attempt := range leaseAttempts {
		token, err := descriptor.Name("", identifierBytes, "")
		if err != nil {
			return nil, refused(err)
		}
		data, err := EncodeLease(Lease{s.processID, s.instance, token})
		if err != nil {
			return nil, refused(err)
		}
		created, err := s.create(path, s.limits.LeaseClass(), data, nil)
		if err != nil {
			return nil, err
		}
		if created {
			return &session.Grant{SessionKey: key, Token: token}, nil
		}
		holder, seen, found, err := s.readLease(path)
		if err != nil {
			// A lease another writer is still creating may read so for a moment.
			if attempt < leaseAttempts-1 && (errors.Is(err, leaseUnsafe) || errors.Is(err, leaseCorrupt)) {
				time.Sleep(time.Millisecond)
				continue
			}
			return nil, err
		}
		if !found {
			continue
		}
		if holder.ProcessID == s.processID && holder.ProcessInstanceID == s.instance {
			return nil, nil
		}
		if holder.ProcessID != s.processID && s.alive(holder.ProcessID) {
			return nil, refused(ownerAmbiguous)
		}
		if s.staleRead != nil {
			s.staleRead()
		}
		if err := s.repair(path, seen); err != nil {
			return nil, err
		}
	}
	return nil, refused(contention)
}

// repair removes the lease at path if it is still the one found stale. Only
// this process is held off meanwhile, as in the TypeScript store.
func (s *Store) repair(path string, seen []byte) error {
	defer locked(path)()
	_, current, found, err := s.readLease(path)
	if err != nil || !found || string(current) != string(seen) {
		return err
	}
	directory := filepath.Dir(path)
	stale, err := descriptor.Name(filepath.Join(directory, ".admission.lock.stale-"), 8, "")
	if err != nil {
		return refused(err)
	}
	if err := os.Rename(path, stale); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return refused(err)
	}
	if err := s.disk.sync(directory); err != nil {
		return unproven(err)
	}
	if err := os.Remove(stale); err != nil {
		return unproven(err)
	}
	return unproven(s.disk.sync(directory))
}
