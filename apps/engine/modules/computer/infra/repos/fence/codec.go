package fence

import (
	"encoding/json"
	"errors"
	"os"
	"strconv"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/durable"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/limit"
)

// reach bounds a record read through Load, which the TypeScript read whole.
const reach = 1 << 20

// decode accepts exactly the five fields of a record and nothing else. Field
// names are matched by their spelling: encoding/json would accept other cases.
func decode(raw []byte) (fence.Record, bool) {
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 5 {
		return fence.Record{}, false
	}
	var record fence.Record
	var id, task, at bool
	record.ID, id = fields["operationId"].(string)
	record.Task, task = fields["taskId"].(string)
	record.RaisedAt, at = fields["raisedAt"].(string)
	schema, _ := fields["schema"].(float64)
	kind, _ := fields["kind"].(string)
	return record, id && task && at && schema == 1 && kind == fence.Kind && record.Valid()
}

func encode(record fence.Record) ([]byte, error) {
	return ipc.Stringify(struct {
		Schema      int    `json:"schema"`
		Kind        string `json:"kind"`
		OperationID string `json:"operationId"`
		TaskID      string `json:"taskId"`
		RaisedAt    string `json:"raisedAt"`
	}{1, fence.Kind, record.ID, record.Task, record.RaisedAt})
}

// contents reads an open descriptor, which it closes.
func contents(fd int, name string, bound int64) ([]byte, error) {
	file := os.NewFile(uintptr(fd), name)
	info, err := descriptor.Stat(fd)
	var raw []byte
	if err == nil && uint32(info.Mode)&unix.S_IFMT != unix.S_IFREG {
		err = domain.ErrFenceRecord
	}
	if err == nil {
		raw, err = limit.Read(file, bound)
	}
	return raw, errors.Join(err, file.Close())
}

func (r *Repo) InspectEntry(name string) *repoport.InspectEntryResult {
	var record fence.Record
	entry := fence.Unreadable
	err := r.in(func(dir int) error {
		info, err := stat(dir, name)
		if err != nil {
			return err
		}
		if uint32(info.Mode)&unix.S_IFMT != unix.S_IFREG || info.Size > fence.Limit {
			return domain.ErrFenceRecord
		}
		fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		raw, err := contents(fd, name, fence.Limit)
		if err != nil {
			return err
		}
		if read, ok := decode(raw); ok {
			record, entry = read, fence.Raised
		}
		return nil
	})
	switch {
	case errors.Is(err, unix.ENOENT):
		return &repoport.InspectEntryResult{
			Record: fence.Record{},
			Entry:  fence.Gone,
		}
	case err != nil:
		return &repoport.InspectEntryResult{
			Record: fence.Record{},
			Entry:  fence.Unreadable,
		}
	}
	return &repoport.InspectEntryResult{
		Record: record,
		Entry:  entry,
	}
}

func (r *Repo) LoadRecord(name string) *fence.Record {
	var record fence.Record
	var ok bool

	err := r.in(func(dir int) error {
		fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		raw, err := contents(fd, name, reach)
		if err != nil {
			return err
		}
		record, ok = decode(raw)
		return nil
	})
	if !ok || err != nil {
		return nil
	}
	return &record
}

// create makes a new private file and writes it durably. made is true once the
// name exists.
func (r *Repo) create(dir int, name string, raw []byte) (made bool, err error) {
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return false, err
	}
	file := os.NewFile(uintptr(fd), name)
	return true, durable.Write(file, raw, func() error { return r.sync(fd) })
}

// WriteRecord publishes a record by rename, so a reader never sees half of it. A
// temporary that a crash leaves fences nothing and goes at the next fence
// reconciliation.
func (r *Repo) WriteRecord(record fence.Record) error {
	raw, err := encode(record)
	if err != nil {
		return err
	}
	target := fence.Name(record.ID)
	temporary := target + "." + strconv.Itoa(os.Getpid()) + ".tmp"
	return r.change(func(dir int) (bool, error) {
		if _, err := r.create(dir, temporary, raw); err != nil {
			return false, err
		}
		if err := unix.Renameat(dir, temporary, dir, target); err != nil {
			_ = unix.Unlinkat(dir, temporary, 0)
			return false, fence.Doubtful(err)
		}
		return true, fence.Doubtful(r.sync(dir))
	})
}
