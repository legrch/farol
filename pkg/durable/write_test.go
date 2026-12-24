package durable

import (
	"errors"
	"io"
	"slices"
	"testing"
)

type recorded struct {
	steps        []string
	data         []byte
	short        int
	write, close error
}

func (r *recorded) Write(data []byte) (int, error) {
	r.steps = append(r.steps, "write")
	if r.write != nil {
		return 0, r.write
	}
	r.data = append(r.data, data[:len(data)-r.short]...)
	return len(data) - r.short, nil
}

func (r *recorded) Close() error {
	r.steps = append(r.steps, "close")
	return r.close
}

// The file is closed after every outcome, synced only when it was written
// whole, and no failure hides another.
func TestWrite(t *testing.T) {
	broken, unsynced, unclosed := errors.New("write"), errors.New("sync"), errors.New("close")
	for _, c := range []struct {
		name   string
		file   recorded
		synced error
		steps  []string
		want   []error
	}{
		{"whole", recorded{}, nil, []string{"write", "sync", "close"}, nil},
		{"write fails", recorded{write: broken}, nil, []string{"write", "close"}, []error{broken}},
		{"short write", recorded{short: 1}, nil, []string{"write", "close"}, []error{io.ErrShortWrite}},
		{"sync fails", recorded{}, unsynced, []string{"write", "sync", "close"}, []error{unsynced}},
		{"close fails", recorded{close: unclosed}, nil, []string{"write", "sync", "close"}, []error{unclosed}},
		{"write and close fail", recorded{write: broken, close: unclosed}, nil, []string{"write", "close"}, []error{broken, unclosed}},
		{"sync and close fail", recorded{close: unclosed}, unsynced, []string{"write", "sync", "close"}, []error{unsynced, unclosed}},
	} {
		t.Run(c.name, func(t *testing.T) {
			file := c.file
			err := Write(&file, []byte("content"), func() error {
				file.steps = append(file.steps, "sync")
				return c.synced
			})
			if !slices.Equal(file.steps, c.steps) {
				t.Fatal(file.steps)
			}
			if len(c.want) == 0 && (err != nil || string(file.data) != "content") {
				t.Fatal(err, string(file.data))
			}
			for _, want := range c.want {
				if !errors.Is(err, want) {
					t.Fatal(err)
				}
			}
		})
	}
}
