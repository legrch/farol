package session

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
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

// unsettled holds, by lease path, the token of a lease this process may still
// hold although no caller has it: its creation answered unproven, or its
// release failed. The next call of the process takes it back.
var unsettled sync.Map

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
// holds it already or another is at work on a lease for too long. A lease of
// another process stands until the kernel says that process does not exist; one
// of an earlier run of this process number is stale.
//
// It runs, as release does, under the kernel lock of the state root: a removal
// is by name, so without it a slow reclaimer in another process could remove
// the lease of its successor. The TypeScript store does not take this lock.
func (s *Store) acquire(ctx context.Context, binding session.Binding) (*session.Grant, error) {
	key := BindingKey(binding)
	path, err := s.layout.Lease(key)
	if err != nil {
		return nil, refused(err)
	}
	unlock, err := s.disk.Hold(ctx, s.layout.Root, s.patience)
	if err != nil || unlock == nil {
		return nil, refused(err)
	}
	defer unlock()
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
			if unknown(err) {
				unsettled.Store(path, token)
			}
			return nil, err
		}
		if created {
			unsettled.Delete(path)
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
			if left, _ := unsettled.Load(path); left != holder.Token {
				return nil, nil
			}
			if err := s.settled(path); err != nil {
				return nil, err
			}
			unsettled.Delete(path)
			return &session.Grant{SessionKey: key, Token: holder.Token}, nil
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

// repair removes the lease at path if it is still the one found stale, which
// it reads once more: a writer that takes no lock may have replaced it.
func (s *Store) repair(path string, seen []byte) error {
	_, current, found, err := s.readLease(path)
	if err != nil || !found || string(current) != string(seen) {
		return err
	}
	if s.reread != nil {
		s.reread()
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
