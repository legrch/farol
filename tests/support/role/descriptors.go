//go:build unix

package role

import (
	"reflect"
	"syscall"
	"testing"
)

// Descriptor is the file that a descriptor refers to.
type Descriptor struct {
	Device uint64
	Inode  uint64
	Mode   uint32
}

// Descriptors are the open descriptors of the test process, by number.
func Descriptors() map[int]Descriptor {
	open := map[int]Descriptor{}
	var stat syscall.Stat_t
	for number := range 1024 {
		if syscall.Fstat(number, &stat) == nil {
			open[number] = Descriptor{uint64(stat.Dev), stat.Ino, uint32(stat.Mode)}
		}
	}
	return open
}

// Opened are the numbers that hold a file now which before did not list there.
// A count would also move when the collector closes a file of an earlier test.
func Opened(before map[int]Descriptor) (numbers []int) {
	for number, file := range Descriptors() {
		if before[number] != file {
			numbers = append(numbers, number)
		}
	}
	return numbers
}

// SameDescriptors requires after to be before without the released numbers: a
// command left none open, closed none that it did not open and left no number
// to another file.
func SameDescriptors(t *testing.T, before, after map[int]Descriptor, released ...int) {
	t.Helper()
	want := map[int]Descriptor{}
	for number, file := range before {
		want[number] = file
	}
	for _, number := range released {
		if _, open := want[number]; !open {
			t.Fatalf("descriptor %d was not open before the command", number)
		}
		delete(want, number)
	}
	if !reflect.DeepEqual(want, after) {
		t.Fatalf("descriptors %+v, want %+v", after, want)
	}
}
