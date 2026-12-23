package fence

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"

	domain "github.com/legrch/farol/modules/computer/domain/fence"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/limit"
)

// reach bounds a record read through Load, which the TypeScript read whole.
const reach = 1 << 20

func evaluate(path string) (string, error) { return filepath.EvalSymlinks(path) }

// decode accepts exactly the five fields of a record and nothing else. Field
// names are matched by their spelling: encoding/json would accept other cases.
func decode(raw []byte) (domain.Record, bool) {
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 5 {
		return domain.Record{}, false
	}
	var record domain.Record
	var id, task, at bool
	record.ID, id = fields["operationId"].(string)
	record.Task, task = fields["taskId"].(string)
	record.RaisedAt, at = fields["raisedAt"].(string)
	schema, _ := fields["schema"].(float64)
	kind, _ := fields["kind"].(string)
	return record, id && task && at && schema == 1 && kind == domain.Kind && record.Valid()
}

func encode(record domain.Record) ([]byte, error) {
	return ipc.Stringify(struct {
		Schema      int    `json:"schema"`
		Kind        string `json:"kind"`
		OperationID string `json:"operationId"`
		TaskID      string `json:"taskId"`
		RaisedAt    string `json:"raisedAt"`
	}{1, domain.Kind, record.ID, record.Task, record.RaisedAt})
}

// contents reads an open descriptor, which it closes.
func contents(fd int, name string, bound int64) ([]byte, error) {
	file := os.NewFile(uintptr(fd), name)
	info, err := descriptor.Stat(fd)
	var raw []byte
	if err == nil && uint32(info.Mode)&unix.S_IFMT != unix.S_IFREG {
		err = domain.ErrRecord
	}
	if err == nil {
		raw, err = limit.Read(file, bound)
	}
	return raw, errors.Join(err, file.Close())
}

func (r *Repo) Inspect(name string) (record domain.Record, entry domain.Entry) {
	entry = domain.Unreadable
	err := r.in(func(dir int) error {
		info, err := stat(dir, name)
		if err != nil {
			return err
		}
		if uint32(info.Mode)&unix.S_IFMT != unix.S_IFREG || info.Size > domain.Limit {
			return domain.ErrRecord
		}
		fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		raw, err := contents(fd, name, domain.Limit)
		if err != nil {
			return err
		}
		if read, ok := decode(raw); ok {
			record, entry = read, domain.Raised
		}
		return nil
	})
	switch {
	case errors.Is(err, unix.ENOENT):
		return domain.Record{}, domain.Gone
	case err != nil:
		return domain.Record{}, domain.Unreadable
	}
	return record, entry
}

func (r *Repo) Load(name string) (record domain.Record, ok bool) {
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
	return record, ok && err == nil
}

// create makes a new private file and writes it durably. made is true once the
// name exists.
func (r *Repo) create(dir int, name string, raw []byte) (made bool, err error) {
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return false, err
	}
	file := os.NewFile(uintptr(fd), name)
	n, err := file.Write(raw)
	if err == nil && n != len(raw) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = r.sync(fd)
	}
	return true, errors.Join(err, file.Close())
}

// Write publishes a record by rename, so a reader never sees half of it. A
// temporary that a crash leaves fences nothing and goes at the next start.
func (r *Repo) Write(record domain.Record) error {
	raw, err := encode(record)
	if err != nil {
		return err
	}
	target := domain.Name(record.ID)
	temporary := target + "." + strconv.Itoa(os.Getpid()) + ".tmp"
	return r.in(func(dir int) error {
		if _, err := r.create(dir, temporary, raw); err != nil {
			return err
		}
		if err := unix.Renameat(dir, temporary, dir, target); err != nil {
			_ = unix.Unlinkat(dir, temporary, 0)
			return domain.Doubtful(err)
		}
		return domain.Doubtful(r.sync(dir))
	})
}

// Reserve writes the marker under its own name: a half-written one fences as a
// whole one does.
func (r *Repo) Reserve(name, operation string) error {
	raw, err := ipc.Stringify(struct {
		Schema      int    `json:"schema"`
		OperationID string `json:"operationId"`
	}{1, operation})
	if err != nil {
		return err
	}
	return r.in(func(dir int) error {
		made, err := r.create(dir, name, raw)
		if err == nil {
			err = r.sync(dir)
		}
		if made {
			return domain.Doubtful(err)
		}
		return err
	})
}
